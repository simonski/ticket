package ticket

import (
	"bytes"
	"context"
	"database/sql"
	"net/http"
	"regexp"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
)

const ProjectDocumentLimit = 1 << 20

const activeIssue = "NOT EXISTS(SELECT 1 FROM issue_monitoring_archive archive WHERE archive.issue=i.id)"

var documentMarkdown = goldmark.New(goldmark.WithExtensions(extension.GFM))

func (s *Server) activityRoutes() {
	s.handle("GET /ticket/project/{project}/activity-settings", s.projectActivitySettings)
	s.handle("PUT /ticket/project/{project}/activity-settings", s.updateProjectActivity)
	s.handle("GET /ticket/project/{project}/documents/{name}", s.getProjectDocument)
	s.handle("PUT /ticket/project/{project}/documents/{name}", s.putProjectDocument)
}

func (s *Server) projectActivitySettings(w http.ResponseWriter, r *http.Request, a actor) error {
	ctx := r.Context()
	p, err := findProject(ctx, s.db, a, r.PathValue("project"))
	if err != nil {
		return err
	}
	items, err := list(ctx, s.db, func(row *sql.Rows) (object, error) {
		var key, summary string
		scanErr := row.Scan(&key, &summary)
		return object{"key": key, "summary": summary}, scanErr
	}, `SELECT i.key,i.summary FROM issue_monitoring_archive a JOIN issues i ON i.id=a.issue
		WHERE i.project=? ORDER BY i.id`, p.ID)
	if err != nil {
		return err
	}
	writeJSON(w, 200, object{"archivedIssues": items})
	return nil
}

type activitySettingsInput struct {
	Archived *bool
	Color    *string
	Issue    string
	Status   string
}

func (s *Server) updateProjectActivity(w http.ResponseWriter, r *http.Request, a actor) error {
	var input activitySettingsInput
	if err := readJSON(w, r, &input); err != nil {
		return err
	}
	if input.Archived == nil && input.Color == nil || input.Issue != "" && input.Status != "" {
		return bad("Provide an archive action or project color")
	}
	ctx := r.Context()
	err := transaction(ctx, s.db, func(tx *sql.Tx) error {
		p, err := findProject(ctx, tx, a, r.PathValue("project"))
		if err != nil {
			return err
		}
		if input.Issue != "" || input.Status != "" {
			if checkErr := mayWrite(p); checkErr != nil {
				return checkErr
			}
			if input.Archived == nil || input.Color != nil {
				return bad("Issue activity settings require an archive action")
			}
			return setIssueActivityArchive(ctx, tx, p, input)
		}
		if checkErr := mayManage(p); checkErr != nil {
			return checkErr
		}
		if input.Color != nil {
			switch *input.Color {
			case "", "amber", "blue", "green", "rose", "violet":
			default:
				return bad("Invalid project color")
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO project_monitoring(project,archived,color) VALUES(?,COALESCE(?,0),COALESCE(?,''))
			ON CONFLICT(project) DO UPDATE SET archived=COALESCE(?,archived),color=COALESCE(?,color)`,
			p.ID, input.Archived, input.Color, input.Archived, input.Color)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, 204, nil)
	return nil
}

func setIssueActivityArchive(ctx context.Context, tx *sql.Tx, p project, input activitySettingsInput) error {
	if input.Issue != "" {
		i, err := lookupIssue(ctx, tx, p, strings.ToUpper(input.Issue))
		if err != nil {
			return err
		}
		if *input.Archived {
			_, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO issue_monitoring_archive(issue) VALUES(?)", i.ID)
		} else {
			_, err = tx.ExecContext(ctx, "DELETE FROM issue_monitoring_archive WHERE issue=?", i.ID)
		}
		return err
	}
	if !*input.Archived {
		return bad("Restore archived issues individually")
	}
	switch input.Status {
	case "todo", "doing", "blocked", "done", "rejected":
	default:
		return bad("Invalid status for activity archive")
	}
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO issue_monitoring_archive(issue)
		SELECT id FROM issues WHERE project=? AND
		COALESCE(json_extract(extra,'$.workReport.status'), CASE status WHEN 1 THEN 'todo' WHEN 2 THEN 'doing' WHEN 3 THEN 'done' END)=?`, p.ID, input.Status)
	return err
}

var markdownFilename = regexp.MustCompile(`^[A-Z0-9][A-Z0-9_.-]{0,119}\.MD$`)

func projectDocumentName(name string) (string, error) {
	full := strings.ToUpper(strings.TrimSpace(name))
	if full == "SPEC.MD" {
		full = "SPECIFICATION.MD"
	}
	if !markdownFilename.MatchString(full) {
		return "", bad("Choose a Markdown filename")
	}
	return full, nil
}

func (s *Server) getProjectDocument(w http.ResponseWriter, r *http.Request, a actor) error {
	ctx := r.Context()
	p, err := findProject(ctx, s.db, a, r.PathValue("project"))
	if err != nil {
		return err
	}
	name, err := projectDocumentName(r.PathValue("name"))
	if err != nil {
		return err
	}
	var body, updated string
	err = s.db.QueryRowContext(ctx, "SELECT body,updated FROM project_documents WHERE project=? AND name=?", p.ID, name).Scan(&body, &updated)
	if err != nil {
		return err
	}
	var rendered bytes.Buffer
	if renderErr := documentMarkdown.Convert([]byte(body), &rendered); renderErr != nil {
		return renderErr
	}
	writeJSON(w, 200, object{"name": name, "body": body, "html": rendered.String(), "updated": updated})
	return nil
}

func (s *Server) putProjectDocument(w http.ResponseWriter, r *http.Request, a actor) error {
	name, err := projectDocumentName(r.PathValue("name"))
	if err != nil {
		return err
	}
	var input struct{ Body string }
	if readErr := readJSON(w, r, &input); readErr != nil {
		return readErr
	}
	if strings.TrimSpace(input.Body) == "" || len(input.Body) > ProjectDocumentLimit {
		return bad("Provide a nonempty document up to 1 MiB")
	}
	ctx := r.Context()
	err = transaction(ctx, s.db, func(tx *sql.Tx) error {
		p, lookupErr := findProject(ctx, tx, a, r.PathValue("project"))
		if lookupErr != nil {
			return lookupErr
		}
		if checkErr := mayWrite(p); checkErr != nil {
			return checkErr
		}
		_, saveErr := tx.ExecContext(ctx, `INSERT INTO project_documents(project,name,body,updated) VALUES(?,?,?,?)
			ON CONFLICT(project,name) DO UPDATE SET body=excluded.body,updated=excluded.updated`, p.ID, name, input.Body, now())
		return saveErr
	})
	if err != nil {
		return err
	}
	writeJSON(w, 204, nil)
	return nil
}
