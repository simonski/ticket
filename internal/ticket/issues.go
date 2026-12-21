package ticket

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

const platform = "/rest/api/3"

var projectKey = regexp.MustCompile(`^[A-Z][A-Z0-9]{0,14}$`)
var issueTypes = []string{"Task", "Bug", "Story", "Epic", "Subtask"}
var priorities = []string{"Highest", "High", "Medium", "Low", "Lowest"}
var statusNames = []string{"", "To Do", "In Progress", "Done"}
var statusCategories = []string{"", "new", "indeterminate", "done"}

type project struct {
	ID                     int64
	Key, Name, Description string
	Private                bool
	Role                   string
}

func (s *Server) issueRoutes() {
	for route, next := range map[string]endpoint{
		"GET /project": s.projects, "GET /project/search": s.projects, "POST /project": s.createProject, "GET /project/{project}": s.getProject,
		"GET /project/{project}/statuses": s.projectStatuses,
		"GET /issuetype":                  s.getTypes, "GET /priority": s.getPriorities, "GET /status": s.getStatuses, "GET /field": s.getFields,
		"GET /issue/createmeta/{project}/issuetypes":        s.createTypes,
		"GET /issue/createmeta/{project}/issuetypes/{type}": s.createFields,
		"POST /issue": s.createIssue, "GET /issue/{issue}": s.getIssue, "PUT /issue/{issue}": s.editIssue, "DELETE /issue/{issue}": s.deleteIssue,
		"GET /issue/{issue}/editmeta": s.editMeta, "PUT /issue/{issue}/assignee": s.assignIssue,
		"GET /issue/{issue}/transitions": s.getTransitions, "POST /issue/{issue}/transitions": s.transition,
		"GET /issue/{issue}/comment": s.comments, "POST /issue/{issue}/comment": s.addComment,
		"GET /issue/{issue}/changelog": s.changelog, "GET /attachment/content/{attachment}": s.downloadAttachment,
		"GET /search/jql": s.search, "POST /search/jql": s.search,
		"GET /search": s.search, "POST /search": s.search,
	} {
		method, path, _ := strings.Cut(route, " ")
		s.handle(method+" "+platform+path, next)
	}
	s.handle("GET /ticket/projects/overview", s.projectOverview)
	s.handle("PUT /ticket/project/{project}/members/{account}", s.setMember)
}

func scanProject(row interface{ Scan(...any) error }) (project, error) {
	var p project
	err := row.Scan(&p.ID, &p.Key, &p.Name, &p.Description, &p.Private, &p.Role)
	return p, err
}

const projectSelect = `SELECT p.id,p.key,p.name,p.description,p.private,CASE WHEN ? THEN 'admin' ELSE COALESCE(m.role,'viewer') END
FROM projects p LEFT JOIN members m ON m.project=p.id AND m.account=? WHERE (? OR p.private=0 OR m.account IS NOT NULL)`

func findProject(ctx context.Context, db queryer, a actor, ref string) (project, error) {
	return scanProject(db.QueryRowContext(ctx, projectSelect+" AND (p.key=? OR p.id=?)", a.Admin, a.ID, a.Admin, strings.ToUpper(ref), matchID(ref)))
}

func findIssueProject(ctx context.Context, db queryer, a actor, ref string) (project, error) {
	return scanProject(db.QueryRowContext(ctx, projectSelect+" AND p.id=(SELECT project FROM issues WHERE key=? OR id=?)", a.Admin, a.ID, a.Admin, strings.ToUpper(ref), matchID(ref)))
}

func mayWrite(p project) error {
	if p.Role != "member" && p.Role != "admin" {
		return failure{403, "Project membership with write access is required"}
	}
	return nil
}
func mayManage(p project) error {
	if p.Role != "admin" {
		return failure{403, "Project administrator access is required"}
	}
	return nil
}
func (s *Server) projectJSON(p project) object {
	return object{"id": id(p.ID), "key": p.Key, "name": p.Name, "description": p.Description, "self": s.config.BaseURL + platform + "/project/" + id(p.ID), "projectTypeKey": "software", "simplified": true, "private": p.Private, "role": p.Role}
}
func (s *Server) projects(w http.ResponseWriter, r *http.Request, a actor) error {
	start, limit, err := page(r, 100)
	if err != nil {
		return err
	}
	q := strings.ToLower(r.URL.Query().Get("query"))
	entries, err := list(r.Context(), s.db, func(row *sql.Rows) (object, error) {
		p, scanErr := scanProject(row)
		return s.projectJSON(p), scanErr
	}, projectSelect+" AND (instr(lower(p.name),?)>0 OR instr(lower(p.key),?)>0) ORDER BY p.key", a.Admin, a.ID, a.Admin, q, q)
	if err != nil {
		return err
	}
	items, end := slice(entries, start, limit)
	if r.URL.Path == platform+"/project" {
		writeJSON(w, 200, items)
		return nil
	}
	writeJSON(w, 200, object{"startAt": start, "maxResults": limit, "total": len(entries), "isLast": end == len(entries), "values": items})
	return nil
}
func (s *Server) getProject(w http.ResponseWriter, r *http.Request, a actor) error {
	p, err := findProject(r.Context(), s.db, a, r.PathValue("project"))
	if err != nil {
		return err
	}
	writeJSON(w, 200, s.projectJSON(p))
	return nil
}

func insertProject(ctx context.Context, tx *sql.Tx, key, name, description string, private bool, owner string) (int64, error) {
	var projectID int64
	err := tx.QueryRowContext(ctx, "INSERT INTO projects(key,name,description,private) VALUES(?,?,?,?) RETURNING id", key, name, description, private).Scan(&projectID)
	if err != nil {
		return 0, err
	}
	if owner != "" {
		if _, err = tx.ExecContext(ctx, "INSERT INTO members(project,account,role) VALUES(?,?,'admin')", projectID, owner); err != nil {
			return 0, err
		}
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO boards(project,name,kind) VALUES(?,?,'kanban'),(?,?,'scrum')", projectID, name+" Kanban", projectID, name+" Scrum")
	return projectID, err
}
func (s *Server) createProject(w http.ResponseWriter, r *http.Request, a actor) error {
	if err := adminOnly(a); err != nil {
		return err
	}
	var body struct {
		Key, Name, Description string
		Private                *bool
	}
	if err := readJSON(w, r, &body); err != nil {
		return err
	}
	body.Key = strings.ToUpper(strings.TrimSpace(body.Key))
	body.Name = strings.TrimSpace(body.Name)
	if !projectKey.MatchString(body.Key) || body.Name == "" || len(body.Name) > 160 {
		return bad("Provide a valid project key and name")
	}
	private := body.Private == nil || *body.Private
	ctx := r.Context()
	var projectID int64
	err := transaction(ctx, s.db, func(tx *sql.Tx) error {
		var exists bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM projects WHERE key=?)", body.Key).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return failure{409, "Project key is already in use"}
		}
		var err error
		projectID, err = insertProject(ctx, tx, body.Key, body.Name, body.Description, private, a.ID)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, 201, s.projectJSON(project{projectID, body.Key, body.Name, body.Description, private, "admin"}))
	return nil
}

func (s *Server) setMember(w http.ResponseWriter, r *http.Request, a actor) error {
	ctx := r.Context()
	p, err := findProject(ctx, s.db, a, r.PathValue("project"))
	if err != nil {
		return err
	}
	if checkErr := mayManage(p); checkErr != nil {
		return checkErr
	}
	var body struct{ Role string }
	if readErr := readJSON(w, r, &body); readErr != nil {
		return readErr
	}
	target := r.PathValue("account")
	switch body.Role {
	case "none":
		if _, err = s.db.ExecContext(ctx, "DELETE FROM members WHERE project=? AND account=?", p.ID, target); err != nil {
			return err
		}
	case "viewer", "member", "admin":
		result, err := s.db.ExecContext(ctx, `INSERT INTO members(project,account,role) SELECT ?,id,? FROM accounts WHERE id=? AND state='active'
			ON CONFLICT(project,account) DO UPDATE SET role=excluded.role`, p.ID, body.Role, target)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return missing()
		}
	default:
		return bad("Use viewer, member, admin or none")
	}
	writeJSON(w, 204, nil)
	return nil
}

type issue struct {
	ID, ProjectID, Parent, Sprint, Rank                                                                                                    int64
	Key, Project, Summary, Description, Kind, Priority, Assignee, AssigneeName, Reporter, ReporterName, ParentKey, Created, Updated, Extra string
	Status                                                                                                                                 int
}

const issueColumns = `i.id,i.key,i.project,p.key,i.summary,i.description,i.kind,i.status,i.priority,
 COALESCE(i.assignee,''),COALESCE(aa.name,''),COALESCE(i.reporter,''),COALESCE(ar.name,''),
 COALESCE(i.parent,0),COALESCE(par.key,''),COALESCE(i.sprint,0),i.rank,i.created,i.updated,i.extra`
const issueFrom = ` FROM issues i JOIN projects p ON p.id=i.project
 LEFT JOIN accounts aa ON aa.id=i.assignee LEFT JOIN accounts ar ON ar.id=i.reporter LEFT JOIN issues par ON par.id=i.parent`

func scanIssue(row interface{ Scan(...any) error }) (issue, error) {
	var i issue
	err := row.Scan(&i.ID, &i.Key, &i.ProjectID, &i.Project, &i.Summary, &i.Description, &i.Kind, &i.Status, &i.Priority, &i.Assignee, &i.AssigneeName, &i.Reporter, &i.ReporterName, &i.Parent, &i.ParentKey, &i.Sprint, &i.Rank, &i.Created, &i.Updated, &i.Extra)
	return i, err
}
func lookupIssue(ctx context.Context, db queryer, p project, ref string) (issue, error) {
	return scanIssue(db.QueryRowContext(ctx, "SELECT "+issueColumns+issueFrom+" WHERE i.project=? AND (i.key=? OR i.id=?)", p.ID, strings.ToUpper(ref), matchID(ref)))
}

func nameID(names []string, name string) string {
	for i, v := range names {
		if strings.EqualFold(v, name) {
			return id(int64(i + 1))
		}
	}
	return name
}

func statusJSON(status int) object {
	return object{"id": id(int64(status)), "name": statusNames[status], "statusCategory": object{"id": status + 1, "key": statusCategories[status], "name": statusNames[status]}}
}
func typeJSON(name string) object {
	return object{"id": nameID(issueTypes, name), "name": name, "subtask": strings.EqualFold(name, "Subtask")}
}
func priorityJSON(name string) object { return object{"id": nameID(priorities, name), "name": name} }
func actorJSON(account, name string) any {
	if account == "" {
		return nil
	}
	return object{"accountId": account, "displayName": name}
}
func (s *Server) issueJSON(i issue, fields []string) object {
	f := object{}
	_ = json.Unmarshal([]byte(i.Extra), &f)
	f["summary"], f["description"], f["status"], f["issuetype"], f["priority"] = i.Summary, rawJSON(i.Description), statusJSON(i.Status), typeJSON(i.Kind), priorityJSON(i.Priority)
	f["project"] = object{"id": id(i.ProjectID), "key": i.Project}
	f["assignee"], f["reporter"] = actorJSON(i.Assignee, i.AssigneeName), actorJSON(i.Reporter, i.ReporterName)
	f["parent"], f["sprint"], f["resolution"] = nil, nil, nil
	if i.Parent != 0 {
		f["parent"] = object{"id": id(i.Parent), "key": i.ParentKey}
	}
	if i.Sprint != 0 {
		f["sprint"] = object{"id": i.Sprint}
	}
	if i.Status == 3 {
		f["resolution"] = object{"id": "1", "name": "Done"}
	}
	f["created"], f["updated"], f["rank"] = i.Created, i.Updated, i.Rank
	if len(fields) > 0 {
		selected := object{}
		for _, key := range fields {
			if key == "*all" || key == "*navigable" {
				selected = f
				break
			}
			if v, ok := f[key]; ok {
				selected[key] = v
			}
		}
		f = selected
	}
	return object{"id": id(i.ID), "key": i.Key, "self": s.config.BaseURL + platform + "/issue/" + id(i.ID), "fields": f}
}
func fieldQuery(r *http.Request) []string {
	raw := r.URL.Query().Get("fields")
	if raw == "" {
		return nil
	}
	return strings.Split(raw, ",")
}
func reference(value any) string {
	switch raw := value.(type) {
	case string:
		return raw
	case json.Number:
		return raw.String()
	case map[string]any:
		for _, key := range []string{"accountId", "id", "key", "name"} {
			if v := reference(raw[key]); v != "" {
				return v
			}
		}
	}
	return ""
}

func selectName(value any, names []string) (string, error) {
	raw := reference(value)
	for i, name := range names {
		if strings.EqualFold(raw, name) || raw == id(int64(i+1)) {
			return name, nil
		}
	}
	return "", bad("Unsupported value " + raw)
}

func adf(value any) (string, error) {
	switch raw := value.(type) {
	case nil:
		return "null", nil
	case string:
		children := []object{}
		for _, line := range strings.Split(raw, "\n") {
			p := object{"type": "paragraph"}
			if line != "" {
				p["content"] = []object{{"type": "text", "text": line}}
			}
			children = append(children, p)
		}
		return jsonText(object{"type": "doc", "version": 1, "content": children}), nil
	case map[string]any:
		_, content := raw["content"].([]any)
		if raw["type"] == "doc" && reference(raw["version"]) == "1" && content {
			return jsonText(raw), nil
		}
	}
	return "", bad("Use an ADF document or plain text")
}

type issueInput struct {
	Fields     object
	Update     map[string][]object
	Transition object
}

func applyFields(ctx context.Context, tx *sql.Tx, p project, i *issue, input issueInput) ([]object, error) {
	fields := input.Fields
	if fields == nil {
		fields = object{}
	}
	for field, ops := range input.Update {
		for _, op := range ops {
			if value, ok := op["set"]; ok && len(op) == 1 {
				fields[field] = value
				continue
			}
			return nil, bad("Only set operations are supported in update")
		}
	}
	changes := []object{}
	extra := object{}
	_ = json.Unmarshal([]byte(i.Extra), &extra)
	report, reporting := fields["workReport"]
	for field, value := range fields {
		var from, to any
		switch field {
		case "summary":
			v, ok := value.(string)
			v = strings.TrimSpace(v)
			if !ok || v == "" || len(v) > 500 {
				return nil, bad("Summary must contain 1 to 500 characters")
			}
			from, to = i.Summary, v
			i.Summary = v
		case "description":
			v, err := adf(value)
			if err != nil {
				return nil, err
			}
			from, to = i.Description, v
			i.Description = v
		case "issuetype":
			v, err := selectName(value, issueTypes)
			if err != nil {
				return nil, err
			}
			from, to = i.Kind, v
			i.Kind = v
		case "priority":
			v, err := selectName(value, priorities)
			if err != nil {
				return nil, err
			}
			from, to = i.Priority, v
			i.Priority = v
		case "assignee":
			v := reference(value)
			if value != nil && v == "" {
				return nil, bad("Assignee requires an accountId")
			}
			if v != "" && v != "-1" {
				var allowed bool
				err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM accounts a WHERE a.id=? AND a.state='active'
					AND (a.admin OR EXISTS(SELECT 1 FROM members m WHERE m.project=? AND m.account=a.id AND m.role IN ('member','admin'))))`, v, p.ID).Scan(&allowed)
				if err != nil {
					return nil, err
				}
				if !allowed {
					return nil, bad("Assignee must have project write access")
				}
			}
			if v == "-1" {
				v = ""
			}
			from, to = i.Assignee, v
			i.Assignee = v
		case "parent":
			var parent int64
			if value != nil {
				ref := reference(value)
				err := tx.QueryRowContext(ctx, "SELECT id FROM issues WHERE project=? AND (id=? OR key=?)", p.ID, matchID(ref), strings.ToUpper(ref)).Scan(&parent)
				if errors.Is(err, sql.ErrNoRows) {
					return nil, bad("Parent must be in the same project")
				}
				if err != nil {
					return nil, err
				}
				var cycle bool
				if queryErr := tx.QueryRowContext(ctx, `WITH RECURSIVE chain(id,parent) AS (SELECT id,parent FROM issues WHERE id=?
					UNION SELECT i.id,i.parent FROM issues i JOIN chain c ON c.parent=i.id) SELECT EXISTS(SELECT 1 FROM chain WHERE id=?)`, parent, i.ID).Scan(&cycle); queryErr != nil {
					return nil, queryErr
				}
				if cycle {
					return nil, bad("Parent would make an issue hierarchy cycle")
				}
			}
			from, to = i.Parent, parent
			i.Parent = parent
		case "project":
			if ref := reference(value); ref != p.Key && ref != id(p.ID) {
				return nil, bad("Moving issues between projects is unsupported")
			}
			continue
		case "labels", "fixVersions", "components", "storyPoints", "timetracking":
			from, to = extra[field], value
			extra[field] = value
		case "workReport":
			continue
		default:
			if !strings.HasPrefix(field, "customfield_") {
				return nil, bad("Unsupported issue field " + field)
			}
			from, to = extra[field], value
			extra[field] = value
		}
		if jsonText(from) != jsonText(to) {
			changes = append(changes, object{"field": field, "fromString": fmt.Sprint(from), "toString": fmt.Sprint(to)})
		}
	}
	if i.Kind == "Subtask" && i.Parent == 0 {
		return nil, bad("Subtasks require a parent")
	}
	if reporting {
		if input.Transition != nil {
			return nil, bad("Choose a work report or a workflow transition")
		}
		before, _ := extra["workReport"].(map[string]any)
		after, target, err := applyWorkReport(report, before, i.Status)
		if err != nil {
			return nil, err
		}
		if jsonText(before) != jsonText(after) {
			changes = append(changes, object{"field": "workReport", "fromString": jsonText(before), "toString": jsonText(after)})
			extra["workReport"] = after
		}
		input.Transition = object{"id": id(int64(target))}
	}
	if input.Transition != nil {
		target := number(reference(input.Transition))
		if target < 1 || target > 3 {
			return nil, bad("Invalid transition ID")
		}
		if int(target) != i.Status {
			changes = append(changes, object{"field": "status", "from": id(int64(i.Status)), "to": id(target), "fromString": statusNames[i.Status], "toString": statusNames[target]})
			i.Status = int(target)
			if before, ok := extra["workReport"].(map[string]any); ok && !reporting {
				after := object{}
				if progress, present := before["progress"]; present {
					after["progress"] = progress
				}
				extra["workReport"] = after
				if jsonText(before) != jsonText(after) {
					changes = append(changes, object{"field": "workReport", "fromString": jsonText(before), "toString": jsonText(after)})
				}
			}
		}
	}
	i.Extra = jsonText(extra)
	return changes, nil
}

func history(ctx context.Context, tx *sql.Tx, issueID int64, author string, changes []object) error {
	if len(changes) == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO history(issue,author,created,items) VALUES(?,NULLIF(?,''),?,?)", issueID, author, now(), jsonText(changes))
	return err
}

func (s *Server) createIssue(w http.ResponseWriter, r *http.Request, a actor) error {
	var input issueInput
	if err := readJSON(w, r, &input); err != nil {
		return err
	}
	ctx := r.Context()
	p, err := findProject(ctx, s.db, a, reference(input.Fields["project"]))
	if err != nil {
		return err
	}
	if checkErr := mayWrite(p); checkErr != nil {
		return checkErr
	}
	i := issue{ProjectID: p.ID, Project: p.Key, Description: "null", Kind: "Task", Status: 1, Priority: "Medium", Extra: "{}"}
	err = transaction(ctx, s.db, func(tx *sql.Tx) error {
		projectInTx, lookupErr := findProject(ctx, tx, a, p.Key)
		if lookupErr != nil {
			return lookupErr
		}
		if checkErr := mayWrite(projectInTx); checkErr != nil {
			return checkErr
		}
		if _, fieldErr := applyFields(ctx, tx, projectInTx, &i, input); fieldErr != nil {
			return fieldErr
		}
		if i.Summary == "" {
			return bad("Summary is required")
		}
		return insertIssue(ctx, tx, projectInTx, &i, a.ID)
	})
	if err != nil {
		return err
	}
	writeJSON(w, 201, object{"id": id(i.ID), "key": i.Key, "self": s.config.BaseURL + platform + "/issue/" + id(i.ID)})
	return nil
}
func insertIssue(ctx context.Context, tx *sql.Tx, p project, i *issue, reporter string) error {
	var sequence int64
	if queryErr := tx.QueryRowContext(ctx, "UPDATE projects SET sequence=sequence+1 WHERE id=? RETURNING sequence", p.ID).Scan(&sequence); queryErr != nil {
		return queryErr
	}
	i.Key = p.Key + "-" + id(sequence)
	timestamp := now()
	return tx.QueryRowContext(ctx, `INSERT INTO issues(key,project,summary,description,kind,status,priority,assignee,reporter,parent,rank,created,updated,extra)
		VALUES(?,?,?,?,?,?,?,NULLIF(?,''),NULLIF(?,''),NULLIF(?,0),COALESCE((SELECT MAX(rank)+1 FROM issues WHERE project=?),1),?,?,?) RETURNING id`,
		i.Key, p.ID, i.Summary, i.Description, i.Kind, i.Status, i.Priority, i.Assignee, reporter, i.Parent, p.ID, timestamp, timestamp, i.Extra).Scan(&i.ID)
}

func (s *Server) getIssue(w http.ResponseWriter, r *http.Request, a actor) error {
	ctx, ref := r.Context(), r.PathValue("issue")
	p, err := findIssueProject(ctx, s.db, a, ref)
	if err != nil {
		return err
	}
	i, err := lookupIssue(ctx, s.db, p, ref)
	if err != nil {
		return err
	}
	result := s.issueJSON(i, fieldQuery(r))
	f := result["fields"].(object)
	requested := fieldQuery(r)
	wants := func(field string) bool {
		if len(requested) == 0 {
			return true
		}
		for _, v := range requested {
			if v == field || v == "*all" || v == "*navigable" {
				return true
			}
		}
		return false
	}
	if wants("activityArchived") {
		var archived bool
		if err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM issue_monitoring_archive WHERE issue=?)", i.ID).Scan(&archived); err != nil {
			return err
		}
		f["activityArchived"] = archived
	}
	if wants("attachment") {
		data, err := list(ctx, s.db, func(row *sql.Rows) (object, error) {
			var n, size int64
			var name, mime string
			err := row.Scan(&n, &name, &mime, &size)
			return object{"id": id(n), "filename": name, "mimeType": mime, "size": size, "content": s.config.BaseURL + platform + "/attachment/content/" + id(n)}, err
		}, "SELECT id,filename,mime,length(data) FROM attachments WHERE issue=? ORDER BY id", i.ID)
		if err != nil {
			return err
		}
		f["attachment"] = data
	}
	if wants("issuelinks") {
		data, err := list(ctx, s.db, func(row *sql.Rows) (object, error) {
			var target int64
			var key, kind string
			err := row.Scan(&target, &key, &kind)
			return object{"type": object{"name": kind}, "outwardIssue": object{"id": id(target), "key": key}}, err
		}, `SELECT target.id,target.key,l.kind FROM links l JOIN issues target ON target.id=l.target JOIN projects p ON p.id=target.project
		LEFT JOIN members m ON m.project=p.id AND m.account=? WHERE l.issue=? AND (? OR p.private=0 OR m.account IS NOT NULL)`, a.ID, i.ID, a.Admin)
		if err != nil {
			return err
		}
		f["issuelinks"] = data
	}
	for _, expand := range strings.Split(r.URL.Query().Get("expand"), ",") {
		if expand == "changelog" {
			data, err := s.historyRows(ctx, i.ID, 0, 100)
			if err != nil {
				return err
			}
			result["changelog"] = object{"histories": data}
		}
	}
	writeJSON(w, 200, result)
	return nil
}

func (s *Server) mutateIssue(r *http.Request, a actor, input issueInput) error {
	ctx, ref := r.Context(), r.PathValue("issue")
	return transaction(ctx, s.db, func(tx *sql.Tx) error {
		p, err := findIssueProject(ctx, tx, a, ref)
		if err != nil {
			return err
		}
		if checkErr := mayWrite(p); checkErr != nil {
			return checkErr
		}
		i, err := lookupIssue(ctx, tx, p, ref)
		if err != nil {
			return err
		}
		return updateIssue(ctx, tx, p, &i, input, a.ID)
	})
}
func updateIssue(ctx context.Context, tx *sql.Tx, p project, i *issue, input issueInput, author string) error {
	changes, err := applyFields(ctx, tx, p, i, input)
	if err != nil {
		return err
	}
	if len(changes) == 0 {
		return nil
	}
	_, err = tx.ExecContext(ctx, `UPDATE issues SET summary=?,description=?,kind=?,status=?,priority=?,assignee=NULLIF(?,''),parent=NULLIF(?,0),extra=?,updated=? WHERE id=?`,
		i.Summary, i.Description, i.Kind, i.Status, i.Priority, i.Assignee, i.Parent, i.Extra, now(), i.ID)
	if err != nil {
		return err
	}
	return history(ctx, tx, i.ID, author, changes)
}

func (s *Server) editIssue(w http.ResponseWriter, r *http.Request, a actor) error {
	var body issueInput
	if err := readJSON(w, r, &body); err != nil {
		return err
	}
	if err := s.mutateIssue(r, a, body); err != nil {
		return err
	}
	writeJSON(w, 204, nil)
	return nil
}
func (s *Server) assignIssue(w http.ResponseWriter, r *http.Request, a actor) error {
	var body object
	if err := readJSON(w, r, &body); err != nil {
		return err
	}
	v, ok := body["accountId"]
	if !ok {
		return bad("accountId is required")
	}
	if err := s.mutateIssue(r, a, issueInput{Fields: object{"assignee": v}}); err != nil {
		return err
	}
	writeJSON(w, 204, nil)
	return nil
}
func (s *Server) deleteIssue(w http.ResponseWriter, r *http.Request, a actor) error {
	ctx, ref := r.Context(), r.PathValue("issue")
	err := transaction(ctx, s.db, func(tx *sql.Tx) error {
		p, err := findIssueProject(ctx, tx, a, ref)
		if err != nil {
			return err
		}
		if checkErr := mayWrite(p); checkErr != nil {
			return checkErr
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM issues WHERE project=? AND (key=? OR id=?)", p.ID, strings.ToUpper(ref), matchID(ref))
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, 204, nil)
	return nil
}
func (s *Server) getTransitions(w http.ResponseWriter, r *http.Request, a actor) error {
	p, err := findIssueProject(r.Context(), s.db, a, r.PathValue("issue"))
	if err != nil {
		return err
	}
	data := []object{}
	if mayWrite(p) == nil {
		i, err := lookupIssue(r.Context(), s.db, p, r.PathValue("issue"))
		if err != nil {
			return err
		}
		for index, name := range statusNames {
			if index != 0 && index != i.Status {
				data = append(data, object{"id": id(int64(index)), "name": name, "to": statusJSON(index)})
			}
		}
	}
	writeJSON(w, 200, object{"transitions": data})
	return nil
}
func (s *Server) transition(w http.ResponseWriter, r *http.Request, a actor) error {
	var body issueInput
	if err := readJSON(w, r, &body); err != nil {
		return err
	}
	if body.Transition == nil {
		return bad("transition.id is required")
	}
	if err := s.mutateIssue(r, a, body); err != nil {
		return err
	}
	writeJSON(w, 204, nil)
	return nil
}

func (s *Server) comments(w http.ResponseWriter, r *http.Request, a actor) error {
	ctx, ref := r.Context(), r.PathValue("issue")
	p, err := findIssueProject(ctx, s.db, a, ref)
	if err != nil {
		return err
	}
	i, err := lookupIssue(ctx, s.db, p, ref)
	if err != nil {
		return err
	}
	start, limit, err := page(r, 100)
	if err != nil {
		return err
	}
	items, err := list(ctx, s.db, func(row *sql.Rows) (object, error) {
		var n int64
		var who, name, body, created string
		scanErr := row.Scan(&n, &who, &name, &body, &created)
		return object{"id": id(n), "author": actorJSON(who, name), "body": rawJSON(body), "created": created, "updated": created}, scanErr
	}, `SELECT c.id,COALESCE(a.id,''),COALESCE(a.name,''),c.body,c.created FROM comments c LEFT JOIN accounts a ON a.id=c.author WHERE c.issue=? ORDER BY c.id LIMIT ? OFFSET ?`, i.ID, limit, start)
	if err != nil {
		return err
	}
	var total int
	if queryErr := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM comments WHERE issue=?", i.ID).Scan(&total); queryErr != nil {
		return queryErr
	}
	writeJSON(w, 200, object{"comments": items, "startAt": start, "maxResults": limit, "total": total})
	return nil
}
func (s *Server) addComment(w http.ResponseWriter, r *http.Request, a actor) error {
	var body struct {
		Body       any
		Visibility any
	}
	if err := readJSON(w, r, &body); err != nil {
		return err
	}
	if body.Visibility != nil {
		return bad("Comment visibility overrides are unsupported")
	}
	content, err := adf(body.Body)
	if err != nil {
		return err
	}
	if content == "null" {
		return bad("Comment body is required")
	}
	ctx, ref := r.Context(), r.PathValue("issue")
	created := now()
	var n int64
	err = transaction(ctx, s.db, func(tx *sql.Tx) error {
		p, lookupErr := findIssueProject(ctx, tx, a, ref)
		if lookupErr != nil {
			return lookupErr
		}
		if checkErr := mayWrite(p); checkErr != nil {
			return checkErr
		}
		i, issueErr := lookupIssue(ctx, tx, p, ref)
		if issueErr != nil {
			return issueErr
		}
		if queryErr := tx.QueryRowContext(ctx, "INSERT INTO comments(issue,author,body,created) VALUES(?,?,?,?) RETURNING id", i.ID, a.ID, content, created).Scan(&n); queryErr != nil {
			return queryErr
		}
		_, updateErr := tx.ExecContext(ctx, "UPDATE issues SET updated=? WHERE id=?", created, i.ID)
		return updateErr
	})
	if err != nil {
		return err
	}
	writeJSON(w, 201, object{"id": id(n), "author": actorJSON(a.ID, a.Name), "body": rawJSON(content), "created": created, "updated": created})
	return nil
}

func (s *Server) historyRows(ctx context.Context, issueID int64, start, limit int) ([]object, error) {
	return list(ctx, s.db, func(row *sql.Rows) (object, error) {
		var n int64
		var author, name, created, items string
		err := row.Scan(&n, &author, &name, &created, &items)
		return object{"id": id(n), "author": actorJSON(author, name), "created": created, "items": rawJSON(items)}, err
	}, `SELECT h.id,COALESCE(a.id,''),COALESCE(a.name,''),h.created,h.items FROM history h LEFT JOIN accounts a ON a.id=h.author WHERE h.issue=? ORDER BY h.id LIMIT ? OFFSET ?`, issueID, limit, start)
}
func (s *Server) changelog(w http.ResponseWriter, r *http.Request, a actor) error {
	ctx, ref := r.Context(), r.PathValue("issue")
	p, err := findIssueProject(ctx, s.db, a, ref)
	if err != nil {
		return err
	}
	i, err := lookupIssue(ctx, s.db, p, ref)
	if err != nil {
		return err
	}
	start, limit, err := page(r, 100)
	if err != nil {
		return err
	}
	items, err := s.historyRows(ctx, i.ID, start, limit)
	if err != nil {
		return err
	}
	var total int
	if queryErr := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM history WHERE issue=?", i.ID).Scan(&total); queryErr != nil {
		return queryErr
	}
	writeJSON(w, 200, object{"values": items, "startAt": start, "maxResults": limit, "total": total, "isLast": start+len(items) >= total})
	return nil
}

func (s *Server) downloadAttachment(w http.ResponseWriter, r *http.Request, a actor) error {
	var name string
	var data []byte
	err := s.db.QueryRowContext(r.Context(), `SELECT att.filename,att.data FROM attachments att JOIN issues i ON i.id=att.issue JOIN projects p ON p.id=i.project
		LEFT JOIN members m ON m.project=p.id AND m.account=? WHERE att.id=? AND (? OR p.private=0 OR m.account IS NOT NULL)`, a.ID, matchID(r.PathValue("attachment")), a.Admin).Scan(&name, &data)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename*=UTF-8''%s", encodeFilename(name)))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.WriteHeader(200)
	_, _ = w.Write(data)
	return nil
}
