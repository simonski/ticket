package ticket

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"strings"
)

type BacklogExport struct {
	Source    string            `json:"source"`
	Projects  []BacklogProject  `json:"projects"`
	Documents []BacklogDocument `json:"documents,omitempty"`
}

type BacklogProject struct {
	ID           int64         `json:"id"`
	Name         string        `json:"name"`
	Repository   string        `json:"repository,omitempty"`
	Archived     bool          `json:"archived"`
	LifetimeDone *int          `json:"done,omitempty"`
	Tickets      []BacklogTask `json:"tickets"`
}

type BacklogTask struct {
	ID          string `json:"id"`
	ProjectID   int64  `json:"project_id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Status      string `json:"status"`
	Progress    *int   `json:"progress"`
	Blocker     string `json:"blocker"`
	Omitted     bool   `json:"omitted"`
	Archived    bool   `json:"archived,omitempty"`
}

type BacklogComparison struct {
	ImportReport
	ProjectsCompared []BacklogProjectComparison
}

type BacklogProjectComparison struct {
	BacklogID       int64
	TicketKey       string
	Name            string
	Archived        bool
	TailnetVisible  int
	ArchivedTickets int
	LifetimeDone    *int `json:",omitempty"`
	Backlog         map[string]int
	TicketMapped    map[string]int
	TicketVerified  map[string]int `json:",omitempty"`
}

func backlogOrigin(source string) (string, error) {
	u, err := url.Parse(source)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Path != "" && u.Path != "/") ||
		(u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"))) {
		return "", errors.New("the Backlog URL must be an HTTPS origin or loopback HTTP origin")
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

// ExportBacklog uses only the Backlog CLI's read operations.
func ExportBacklog(ctx context.Context, source string) (BacklogExport, error) {
	return exportBacklog(source, func(origin string, args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "backlog", args...) // #nosec G204 -- Fixed Backlog read commands, with numeric project IDs.
		cmd.Env = append(cmd.Environ(), "BACKLOG_URL="+origin)
		out, err := cmd.Output()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(string(exit.Stderr)))
		}
		return out, err
	})
}

func exportBacklog(source string, run func(string, ...string) ([]byte, error)) (BacklogExport, error) {
	origin, err := backlogOrigin(source)
	if err != nil {
		return BacklogExport{}, err
	}
	result := BacklogExport{Source: origin}
	data, err := run(origin, "project", "ls", "-json")
	if err != nil {
		return result, fmt.Errorf("list Backlog projects: %w", err)
	}
	if err := json.Unmarshal(data, &result.Projects); err != nil {
		return result, fmt.Errorf("decode Backlog projects: %w", err)
	}
	for i := range result.Projects {
		p := &result.Projects[i]
		if p.ID < 1 {
			return result, fmt.Errorf("invalid Backlog project ID %d", p.ID)
		}
		data, readErr := run(origin, "ls", "-project", id(p.ID), "-json")
		if readErr != nil {
			return result, fmt.Errorf("list Backlog project %d: %w", p.ID, readErr)
		}
		if decodeErr := json.Unmarshal(data, &p.Tickets); decodeErr != nil {
			return result, fmt.Errorf("decode Backlog project %d tickets: %w", p.ID, decodeErr)
		}
		if p.Tickets == nil {
			p.Tickets = []BacklogTask{}
		}
	}
	return result, nil
}

// ImportBacklog copies a read-only Backlog export into private Ticket projects.
func ImportBacklog(ctx context.Context, db *sql.DB, export BacklogExport, preview bool) (BacklogComparison, error) {
	origin, err := backlogOrigin(export.Source)
	if err != nil {
		return BacklogComparison{}, err
	}
	if len(export.Projects) == 0 {
		return BacklogComparison{}, errors.New("Backlog export contains no projects")
	}
	bundle := importBundle{source: "backlog:" + origin, warnings: []string{
		"Blocked work maps to In Progress and rejected work maps to Done. Original status, progress, blockers and task IDs are shown in issue details.",
		"The Backlog CLI export does not include project documents, timing history, users, comments, attachments or sprints.",
		"Imported projects are private. Archived projects are marked in their description.",
		"Archived tickets are searchable in Ticket and excluded from planning boards.",
	}}
	comparison := BacklogComparison{ProjectsCompared: make([]BacklogProjectComparison, 0, len(export.Projects))}
	for _, project := range export.Projects {
		p, convertErr := addBacklogProject(&bundle, project)
		if convertErr != nil {
			return comparison, convertErr
		}
		comparison.ProjectsCompared = append(comparison.ProjectsCompared, p)
	}
	comparison.ImportReport, err = storeImport(ctx, db, bundle, preview)
	if err != nil || preview {
		return comparison, err
	}
	for i := range comparison.ProjectsCompared {
		p := &comparison.ProjectsCompared[i]
		counts, countErr := backlogCounts(ctx, db, p.TicketKey, origin, p.BacklogID)
		if countErr != nil {
			return comparison, countErr
		}
		p.TicketVerified = counts
	}
	return comparison, nil
}

func addBacklogProject(bundle *importBundle, project BacklogProject) (BacklogProjectComparison, error) {
	p := BacklogProjectComparison{
		BacklogID: project.ID, TicketKey: "BL" + id(project.ID), Name: project.Name, Archived: project.Archived, LifetimeDone: project.LifetimeDone,
		Backlog:      map[string]int{"todo": 0, "doing": 0, "blocked": 0, "done": 0, "rejected": 0},
		TicketMapped: statusCounts(),
	}
	if project.ID <= 0 || !projectKey.MatchString(p.TicketKey) || strings.TrimSpace(project.Name) == "" || project.Tickets == nil {
		return p, fmt.Errorf("invalid or incomplete Backlog project %d", project.ID)
	}
	sourceID := id(project.ID)
	origin := strings.TrimPrefix(bundle.source, "backlog:")
	projectURL := origin + "/projects/" + sourceID
	description := "Backlog project " + projectURL
	if project.Repository != "" {
		description += "\nRepository: " + project.Repository
	}
	if project.Archived {
		description += "\nArchived in Backlog."
	}
	bundle.projects = append(bundle.projects, importProject{source: sourceID, key: p.TicketKey, name: p.Name, description: description, private: true})
	for i, task := range project.Tickets {
		if strings.TrimSpace(task.ID) == "" || strings.TrimSpace(task.Title) == "" || task.ProjectID != project.ID {
			return p, fmt.Errorf("invalid task %d in Backlog project %d", i+1, project.ID)
		}
		original := task.Status
		if task.Omitted {
			original = "rejected"
		}
		var status int
		switch original {
		case "todo":
			status = 1
		case "doing", "blocked":
			status = 2
		case "done", "rejected":
			status = 3
		default:
			return p, fmt.Errorf("unexpected Backlog status %q in project %d", original, project.ID)
		}
		p.Backlog[original]++
		p.TicketMapped[statusNames[status]]++
		labels := []string{"backlog-" + original}
		if task.Archived {
			p.ArchivedTickets++
			labels = append(labels, "backlog-archived")
		} else {
			p.TailnetVisible++
		}
		details := object{
			"site": origin, "projectId": project.ID, "projectUrl": projectURL, "taskId": task.ID,
			"status": original, "progress": task.Progress, "blocker": task.Blocker, "archived": task.Archived,
		}
		extra := object{"backlogSource": details, "labels": labels}
		timestamp := now()
		bundle.issues = append(bundle.issues, importIssue{
			source: sourceID + "/" + task.ID, key: p.TicketKey + "-" + id(int64(i+1)), project: sourceID,
			summary: task.Title, description: asADF(task.Description), kind: "Task",
			status: status, priority: "Medium", created: timestamp, updated: timestamp, extra: jsonText(extra),
		})
	}
	return p, nil
}

func statusCounts() map[string]int {
	return map[string]int{statusNames[1]: 0, statusNames[2]: 0, statusNames[3]: 0}
}

func backlogCounts(ctx context.Context, db *sql.DB, project, origin string, projectID int64) (map[string]int, error) {
	rows, err := db.QueryContext(ctx, `SELECT i.status,COUNT(*) FROM issues i JOIN projects p ON p.id=i.project
		WHERE p.key=? AND json_extract(i.extra,'$.backlogSource.site')=?
		AND json_extract(i.extra,'$.backlogSource.projectId')=? GROUP BY i.status`, project, origin, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := statusCounts()
	for rows.Next() {
		var status, count int
		if scanErr := rows.Scan(&status, &count); scanErr != nil {
			return nil, scanErr
		}
		counts[statusNames[status]] = count
	}
	return counts, rows.Err()
}
