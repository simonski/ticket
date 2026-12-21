package ticket

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

func (s *Server) reportingRoutes() {
	s.handle("GET /ticket/projects/by-repository", s.projectsByRepository)
	s.handle("PUT /ticket/project/{project}/repository", s.linkProjectRepository)
	s.handle("GET /ticket/project/{project}/tasks", s.getReportedTask)
	s.handle("PUT /ticket/project/{project}/tasks", s.reportTasks)
}

// Normalize common Git remote forms to a host and repository path. A remote
// is an identifier here. Ticket never connects to it.
func RepositoryIdentity(value string) (string, error) {
	value = strings.TrimSpace(value)
	if !strings.Contains(value, "://") {
		host, path, ok := strings.Cut(value, ":")
		if !ok || strings.Contains(host, "/") {
			return "", bad("Use an HTTPS or SSH Git remote")
		}
		value = "ssh://" + host + "/" + strings.TrimLeft(path, "/")
	}
	u, err := url.Parse(value)
	if err != nil || u.Hostname() == "" || u.RawQuery != "" || u.Fragment != "" ||
		(u.Scheme != "https" && u.Scheme != "ssh" && u.Scheme != "http" && u.Scheme != "git") {
		return "", bad("Invalid Git remote")
	}
	host := strings.ToLower(u.Hostname())
	if port := u.Port(); port != "" && !(u.Scheme == "ssh" && port == "22" || u.Scheme == "https" && port == "443") {
		host += ":" + port
	}
	path := strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git")
	if host == "github.com" || host == "gitlab.com" || host == "bitbucket.org" {
		path = strings.ToLower(path)
	}
	if path == "" {
		return "", bad("Git remote must name a repository")
	}
	return host + "/" + path, nil
}

func (s *Server) projectsByRepository(w http.ResponseWriter, r *http.Request, a actor) error {
	remote, err := RepositoryIdentity(r.URL.Query().Get("remote"))
	if err != nil {
		return err
	}
	values, err := list(r.Context(), s.db, func(row *sql.Rows) (object, error) {
		p, scanErr := scanProject(row)
		return s.projectJSON(p), scanErr
	}, projectSelect+" AND EXISTS(SELECT 1 FROM project_repositories pr WHERE pr.project=p.id AND pr.remote=?) ORDER BY p.key", a.Admin, a.ID, a.Admin, remote)
	if err != nil {
		return err
	}
	writeJSON(w, 200, object{"values": values})
	return nil
}

func (s *Server) linkProjectRepository(w http.ResponseWriter, r *http.Request, a actor) error {
	var body struct{ Remote string }
	if err := readJSON(w, r, &body); err != nil {
		return err
	}
	remote, err := RepositoryIdentity(body.Remote)
	if err != nil {
		return err
	}
	ctx := r.Context()
	err = transaction(ctx, s.db, func(tx *sql.Tx) error {
		p, lookupErr := findProject(ctx, tx, a, r.PathValue("project"))
		if lookupErr != nil {
			return lookupErr
		}
		if checkErr := mayManage(p); checkErr != nil {
			return checkErr
		}
		_, saveErr := tx.ExecContext(ctx, "INSERT INTO project_repositories(project,remote) VALUES(?,?) ON CONFLICT DO NOTHING", p.ID, remote)
		return saveErr
	})
	if err != nil {
		return err
	}
	writeJSON(w, 204, nil)
	return nil
}

func reportIssue(ctx context.Context, db queryer, p project, task string) (issue, error) {
	return scanIssue(db.QueryRowContext(ctx, "SELECT "+issueColumns+issueFrom+
		" JOIN reported_tasks t ON t.issue=i.id AND t.project=i.project WHERE t.project=? AND t.task=?", p.ID, task))
}

func (s *Server) getReportedTask(w http.ResponseWriter, r *http.Request, a actor) error {
	ctx := r.Context()
	p, err := findProject(ctx, s.db, a, r.PathValue("project"))
	if err != nil {
		return err
	}
	task := r.URL.Query().Get("id")
	i, err := reportIssue(ctx, s.db, p, task)
	if err != nil {
		return err
	}
	item := s.issueJSON(i, nil)
	item["taskId"] = task
	writeJSON(w, 200, item)
	return nil
}

type taskReport struct {
	ID          string  `json:"id"`
	Title       *string `json:"title,omitempty"`
	Description *string `json:"description,omitempty"`
	Status      *string `json:"status,omitempty"`
	Progress    *int    `json:"progress,omitempty"`
	Blocker     *string `json:"blocker,omitempty"`
}

func upsertReportedTask(ctx context.Context, tx *sql.Tx, p project, author string, task taskReport) (issue, error) {
	fields, report := object{}, object{}
	if task.Title != nil {
		fields["summary"] = *task.Title
	}
	if task.Description != nil {
		fields["description"] = *task.Description
	}
	if task.Status != nil {
		report["status"] = *task.Status
	}
	if task.Progress != nil {
		report["progress"] = *task.Progress
	}
	if task.Blocker != nil {
		report["blocker"] = *task.Blocker
	}
	if len(report) != 0 {
		fields["workReport"] = report
	}
	input := issueInput{Fields: fields}
	i, err := reportIssue(ctx, tx, p, task.ID)
	if err == nil {
		updateErr := updateIssue(ctx, tx, p, &i, input, author)
		return i, updateErr
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return i, err
	}
	i = issue{ProjectID: p.ID, Project: p.Key, Description: "null", Kind: "Task", Status: 1, Priority: "Medium", Extra: "{}"}
	if _, fieldErr := applyFields(ctx, tx, p, &i, input); fieldErr != nil {
		return i, fieldErr
	}
	if i.Summary == "" {
		return i, bad("Provide a title for new task " + task.ID)
	}
	if insertErr := insertIssue(ctx, tx, p, &i, author); insertErr != nil {
		return i, insertErr
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO reported_tasks(project,task,issue) VALUES(?,?,?)", p.ID, task.ID, i.ID)
	return i, err
}

func (s *Server) reportTasks(w http.ResponseWriter, r *http.Request, a actor) error {
	var tasks []taskReport
	if err := readJSON(w, r, &tasks); err != nil {
		return err
	}
	if tasks == nil || len(tasks) > 500 {
		return bad("Provide an array of up to 500 task reports")
	}
	seen := make(map[string]bool, len(tasks))
	for _, task := range tasks {
		if task.ID == "" || len(task.ID) > 160 || strings.TrimSpace(task.ID) != task.ID || seen[task.ID] {
			return bad("Provide unique task IDs of 1 to 160 characters without leading or trailing spaces")
		}
		seen[task.ID] = true
	}
	ctx := r.Context()
	receipts := make([]object, 0, len(tasks))
	err := transaction(ctx, s.db, func(tx *sql.Tx) error {
		p, lookupErr := findProject(ctx, tx, a, r.PathValue("project"))
		if lookupErr != nil {
			return lookupErr
		}
		if checkErr := mayWrite(p); checkErr != nil {
			return checkErr
		}
		for _, task := range tasks {
			i, taskErr := upsertReportedTask(ctx, tx, p, a.ID, task)
			if taskErr != nil {
				return taskErr
			}
			receipts = append(receipts, object{"taskId": task.ID, "key": i.Key})
		}
		return nil
	})
	if err != nil {
		return err
	}
	writeJSON(w, 200, object{"values": receipts})
	return nil
}
