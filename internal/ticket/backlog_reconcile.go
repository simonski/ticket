package ticket

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

type BacklogDocument struct {
	ProjectID int64  `json:"project_id"`
	Name      string `json:"name"`
	Markdown  string `json:"markdown"`
}

type BacklogReconciliation struct {
	Projects, Tasks, Created, Preserved, Documents, ArchivedTasks, ArchivedProjects int
	DryRun                                                                          bool
}

var rollbackReconciliation = errors.New("reconciliation preview")

// ReconcileBacklog uses stable source identities to bring over a final snapshot.
// Ticket edits win conflicts and imported issue keys remain usable.
func ReconcileBacklog(ctx context.Context, db *sql.DB, export BacklogExport, preview bool) (BacklogReconciliation, error) {
	result := BacklogReconciliation{DryRun: preview}
	origin, err := backlogOrigin(export.Source)
	if err != nil {
		return result, err
	}
	if len(export.Projects) == 0 {
		return result, errors.New("Backlog export contains no projects")
	}
	bundle := importBundle{source: "backlog:" + origin}
	for _, source := range export.Projects {
		if _, convertErr := addBacklogProject(&bundle, source); convertErr != nil {
			return result, convertErr
		}
	}
	err = transaction(ctx, db, func(tx *sql.Tx) error {
		projects := make(map[int64]project, len(export.Projects))
		offset := 0
		for index, source := range export.Projects {
			p, reconcileErr := reconcileBacklogProject(ctx, tx, source, bundle.projects[index])
			if reconcileErr != nil {
				return reconcileErr
			}
			if projects[source.ID].ID != 0 {
				return fmt.Errorf("duplicate Backlog project %d", source.ID)
			}
			projects[source.ID] = p
			result.Projects++
			if source.Archived {
				result.ArchivedProjects++
			}
			for j, task := range source.Tickets {
				if reconcileErr := reconcileBacklogTask(ctx, tx, origin, source.ID, p, task, bundle.issues[offset+j], &result); reconcileErr != nil {
					return reconcileErr
				}
			}
			offset += len(source.Tickets)
		}
		for _, doc := range export.Documents {
			p := projects[doc.ProjectID]
			if p.ID == 0 {
				return fmt.Errorf("document %q refers to unknown Backlog project %d", doc.Name, doc.ProjectID)
			}
			name, nameErr := projectDocumentName(doc.Name)
			if nameErr != nil {
				return nameErr
			}
			if strings.TrimSpace(doc.Markdown) == "" || len(doc.Markdown) > ProjectDocumentLimit {
				return fmt.Errorf("invalid Backlog document %d/%s", doc.ProjectID, doc.Name)
			}
			if _, saveErr := tx.ExecContext(ctx, `INSERT INTO project_documents(project,name,body,updated) VALUES(?,?,?,?) ON CONFLICT DO NOTHING`,
				p.ID, name, doc.Markdown, now()); saveErr != nil {
				return saveErr
			}
			result.Documents++
		}
		if preview {
			return rollbackReconciliation
		}
		return nil
	})
	if errors.Is(err, rollbackReconciliation) {
		err = nil
	}
	return result, err
}

func reconcileBacklogProject(ctx context.Context, tx *sql.Tx, source BacklogProject, imported importProject) (project, error) {
	p := project{Key: imported.key, Private: true}
	var description string
	err := tx.QueryRowContext(ctx, "SELECT id,name,description,private FROM projects WHERE key=?", p.Key).Scan(&p.ID, &p.Name, &description, &p.Private)
	if errors.Is(err, sql.ErrNoRows) {
		p.ID, err = insertProject(ctx, tx, p.Key, imported.name, imported.description, true, "")
		p.Name = imported.name
	} else if err == nil && (!p.Private || strings.SplitN(description, "\n", 2)[0] != strings.SplitN(imported.description, "\n", 2)[0]) {
		return p, fmt.Errorf("project %s is not the matching private Backlog import", p.Key)
	}
	if err != nil {
		return p, err
	}
	if source.Repository != "" {
		remote, remoteErr := RepositoryIdentity(source.Repository)
		if remoteErr != nil {
			return p, fmt.Errorf("invalid repository for Backlog project %d: %w", source.ID, remoteErr)
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO project_repositories(project,remote) VALUES(?,?) ON CONFLICT DO NOTHING", p.ID, remote); err != nil {
			return p, err
		}
	}
	if source.Archived {
		_, err = tx.ExecContext(ctx, "INSERT INTO project_monitoring(project,archived) VALUES(?,1) ON CONFLICT(project) DO UPDATE SET archived=1", p.ID)
	}
	return p, err
}

func reconcileBacklogTask(ctx context.Context, tx *sql.Tx, origin string, sourceID int64, p project, task BacklogTask, imported importIssue, result *BacklogReconciliation) error {
	const find = ` WHERE i.project=? AND json_extract(i.extra,'$.backlogSource.site')=? AND
		json_extract(i.extra,'$.backlogSource.projectId')=? AND json_extract(i.extra,'$.backlogSource.taskId')=?`
	matches, err := list(ctx, tx, func(row *sql.Rows) (issue, error) { return scanIssue(row) },
		"SELECT "+issueColumns+issueFrom+find, p.ID, origin, sourceID, task.ID)
	if err != nil {
		return err
	}
	if len(matches) > 1 {
		return fmt.Errorf("duplicate Ticket issues for Backlog project %d task %q", sourceID, task.ID)
	}
	extra := object{}
	if decodeErr := json.Unmarshal([]byte(imported.extra), &extra); decodeErr != nil {
		return decodeErr
	}
	report := object{}
	if task.Progress != nil {
		report["progress"] = *task.Progress
	}
	if task.Omitted {
		report["status"] = "rejected"
	} else if task.Status == "blocked" {
		report["status"] = "blocked"
		if task.Blocker != "" {
			report["blocker"] = task.Blocker
		}
	}
	if len(report) > 0 {
		extra["workReport"] = report
	}
	i := issue{ProjectID: p.ID, Project: p.Key, Summary: imported.summary, Description: imported.description,
		Kind: imported.kind, Status: imported.status, Priority: imported.priority, Extra: jsonText(extra)}
	if len(matches) == 0 {
		if insertErr := insertIssue(ctx, tx, p, &i, ""); insertErr != nil {
			return insertErr
		}
		result.Created++
	} else {
		i.ID = matches[0].ID
		if matches[0].Created == matches[0].Updated {
			_, err = tx.ExecContext(ctx, `UPDATE issues SET summary=?,description=?,status=?,
				extra=json_set(extra,'$.backlogSource',json(?),'$.labels',json(?),'$.workReport',json(?)) WHERE id=?`,
				i.Summary, i.Description, i.Status, jsonText(extra["backlogSource"]), jsonText(extra["labels"]), jsonText(extra["workReport"]), i.ID)
			if err != nil {
				return err
			}
		} else {
			result.Preserved++
		}
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO reported_tasks(project,task,issue) VALUES(?,?,?) ON CONFLICT(project,task) DO NOTHING",
		p.ID, task.ID, i.ID); err != nil {
		return err
	}
	var linked int64
	if err := tx.QueryRowContext(ctx, "SELECT issue FROM reported_tasks WHERE project=? AND task=?", p.ID, task.ID).Scan(&linked); err != nil {
		return err
	}
	if linked != i.ID {
		return fmt.Errorf("stable task ID %q is already linked to another issue in %s", task.ID, p.Key)
	}
	if task.Archived {
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO issue_monitoring_archive(issue) VALUES(?)", i.ID); err != nil {
			return err
		}
		result.ArchivedTasks++
	}
	result.Tasks++
	return nil
}
