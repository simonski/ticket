package ticket

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"
)

const agile = "/rest/agile/1.0"

func (s *Server) planningRoutes() {
	for route, next := range map[string]endpoint{
		"GET /board": s.boards, "POST /board": s.createBoard, "GET /board/{board}": s.getBoard,
		"GET /board/{board}/configuration": s.boardConfig, "GET /board/{board}/issue": s.boardIssues, "GET /board/{board}/backlog": s.backlog,
		"GET /board/{board}/sprint": s.sprints, "POST /sprint": s.createSprint, "GET /sprint/{sprint}": s.getSprint,
		"POST /sprint/{sprint}": s.editSprint, "PUT /sprint/{sprint}": s.editSprint,
		"GET /sprint/{sprint}/issue": s.sprintIssues, "POST /sprint/{sprint}/issue": s.moveSprint,
		"POST /backlog/issue": s.moveBacklog, "PUT /issue/rank": s.rankIssues,
	} {
		method, path, _ := strings.Cut(route, " ")
		s.handle(method+" "+agile+path, next)
	}
	for route, next := range map[string]endpoint{
		"GET /filter/search": s.filters, "POST /filter": s.createFilter, "GET /filter/{filter}": s.getFilter,
		"PUT /filter/{filter}": s.editFilter, "DELETE /filter/{filter}": s.deleteFilter,
		"GET /dashboard": s.dashboards, "POST /dashboard": s.createDashboard, "GET /dashboard/{dashboard}": s.getDashboard,
		"PUT /dashboard/{dashboard}": s.editDashboard, "DELETE /dashboard/{dashboard}": s.deleteDashboard,
	} {
		method, path, _ := strings.Cut(route, " ")
		s.handle(method+" "+platform+path, next)
	}
	s.handle("GET /ticket/dashboard/{dashboard}/data", s.dashboardData)
}

type board struct {
	ID, Project     int64
	Name, Kind, Key string
}

const boardSelect = `SELECT b.id,b.project,b.name,b.kind,p.key FROM boards b JOIN projects p ON p.id=b.project
LEFT JOIN members m ON m.project=p.id AND m.account=? WHERE (? OR p.private=0 OR m.account IS NOT NULL)`

func scanBoard(row interface{ Scan(...any) error }) (board, error) {
	var b board
	err := row.Scan(&b.ID, &b.Project, &b.Name, &b.Kind, &b.Key)
	return b, err
}
func findBoard(ctx context.Context, db queryer, a actor, ref string) (board, error) {
	return scanBoard(db.QueryRowContext(ctx, boardSelect+" AND b.id=?", a.ID, a.Admin, matchID(ref)))
}
func (s *Server) boardJSON(b board) object {
	return object{"id": b.ID, "name": b.Name, "type": b.Kind, "location": object{"projectId": b.Project, "projectKey": b.Key}, "self": s.config.BaseURL + agile + "/board/" + id(b.ID)}
}
func (s *Server) boards(w http.ResponseWriter, r *http.Request, a actor) error {
	start, limit, err := page(r, 100)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	ref, kind, name := strings.ToUpper(q.Get("projectKeyOrId")), q.Get("type"), strings.ToLower(q.Get("name"))
	data, err := list(r.Context(), s.db, func(row *sql.Rows) (object, error) { b, scanErr := scanBoard(row); return s.boardJSON(b), scanErr },
		boardSelect+" AND (?='' OR p.key=? OR p.id=?) AND (?='' OR b.kind=?) AND instr(lower(b.name),?)>0 ORDER BY b.id",
		a.ID, a.Admin, ref, ref, matchID(ref), kind, kind, name)
	if err != nil {
		return err
	}
	values, end := slice(data, start, limit)
	writeJSON(w, 200, object{"values": values, "maxResults": limit, "startAt": start, "total": len(data), "isLast": end == len(data)})
	return nil
}
func (s *Server) createBoard(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Name, Type     string
		ProjectKeyOrID string `json:"projectKeyOrId"`
		Location       struct {
			ProjectKeyOrID string `json:"projectKeyOrId"`
		}
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	ref := in.ProjectKeyOrID
	if ref == "" {
		ref = in.Location.ProjectKeyOrID
	}
	in.Name = strings.TrimSpace(in.Name)
	if (in.Type != "scrum" && in.Type != "kanban") || in.Name == "" || len(in.Name) > 160 {
		return bad("A board name and type scrum or kanban are required")
	}
	p, err := findProject(r.Context(), s.db, a, ref)
	if err != nil {
		return err
	}
	if checkErr := mayManage(p); checkErr != nil {
		return checkErr
	}
	b := board{Project: p.ID, Name: in.Name, Kind: in.Type, Key: p.Key}
	err = s.db.QueryRowContext(r.Context(), "INSERT INTO boards(project,name,kind) VALUES(?,?,?) RETURNING id", p.ID, b.Name, b.Kind).Scan(&b.ID)
	if err != nil {
		return err
	}
	writeJSON(w, 201, s.boardJSON(b))
	return nil
}
func (s *Server) getBoard(w http.ResponseWriter, r *http.Request, a actor) error {
	b, err := findBoard(r.Context(), s.db, a, r.PathValue("board"))
	if err != nil {
		return err
	}
	writeJSON(w, 200, s.boardJSON(b))
	return nil
}
func (s *Server) boardConfig(w http.ResponseWriter, r *http.Request, a actor) error {
	b, err := findBoard(r.Context(), s.db, a, r.PathValue("board"))
	if err != nil {
		return err
	}
	value := s.boardJSON(b)
	cols := []object{}
	for i := 1; i <= 3; i++ {
		cols = append(cols, object{"name": statusNames[i], "statuses": []object{statusJSON(i)}})
	}
	value["columnConfig"] = object{"columns": cols}
	writeJSON(w, 200, value)
	return nil
}

const activeImportedIssues = " AND COALESCE(json_extract(i.extra,'$.backlogSource.archived'),0)=0"

func (s *Server) boardIssues(w http.ResponseWriter, r *http.Request, a actor) error {
	b, err := findBoard(r.Context(), s.db, a, r.PathValue("board"))
	if err != nil {
		return err
	}
	return s.planningIssues(w, r, a, " AND i.project=?"+activeImportedIssues, []any{b.Project})
}
func (s *Server) backlog(w http.ResponseWriter, r *http.Request, a actor) error {
	b, err := findBoard(r.Context(), s.db, a, r.PathValue("board"))
	if err != nil {
		return err
	}
	return s.planningIssues(w, r, a, " AND i.project=? AND i.sprint IS NULL AND i.status<>3"+activeImportedIssues, []any{b.Project})
}
func (s *Server) planningIssues(w http.ResponseWriter, r *http.Request, a actor, where string, args []any) error {
	start, limit, err := page(r, 100)
	if err != nil {
		return err
	}
	q, err := parseJQL(r.URL.Query().Get("jql"), a.ID)
	if err != nil {
		return err
	}
	includeTotal := r.URL.Query().Get("includeTotal") != "false"
	readLimit := limit
	if !includeTotal {
		readLimit++
	}
	data, err := s.queryIssues(r.Context(), a, q, where, args, start, readLimit)
	if err != nil {
		return err
	}
	out := []object{}
	fields := fieldQuery(r)
	for _, issue := range data[:min(len(data), limit)] {
		out = append(out, s.issueJSON(issue, fields))
	}
	if !includeTotal {
		writeJSON(w, 200, object{"issues": out, "startAt": start, "maxResults": limit, "isLast": len(data) <= limit})
		return nil
	}
	var total int
	params := append([]any{a.ID, a.Admin}, q.args...)
	params = append(params, args...)
	if queryErr := s.db.QueryRowContext(r.Context(), "SELECT COUNT(*)"+issueFrom+issueVisibility+" AND ("+q.where+")"+where, params...).Scan(&total); queryErr != nil { // #nosec G202 -- The parser emits fixed SQL expressions and binds every value as an argument.
		return queryErr
	}
	writeJSON(w, 200, object{"issues": out, "startAt": start, "maxResults": limit, "total": total, "isLast": start+len(out) >= total})
	return nil
}

type sprint struct {
	ID, Board, Project                         int64
	Name, Goal, State, Starts, Ends, Completed string
}

const sprintSelect = `SELECT s.id,s.board,b.project,s.name,s.goal,s.state,s.starts,s.ends,s.completed FROM sprints s
JOIN boards b ON b.id=s.board JOIN projects p ON p.id=b.project LEFT JOIN members m ON m.project=p.id AND m.account=?
WHERE (? OR p.private=0 OR m.account IS NOT NULL)`

func scanSprint(row interface{ Scan(...any) error }) (sprint, error) {
	var g sprint
	err := row.Scan(&g.ID, &g.Board, &g.Project, &g.Name, &g.Goal, &g.State, &g.Starts, &g.Ends, &g.Completed)
	return g, err
}
func findSprint(ctx context.Context, db queryer, a actor, ref string) (sprint, error) {
	return scanSprint(db.QueryRowContext(ctx, sprintSelect+" AND s.id=?", a.ID, a.Admin, matchID(ref)))
}
func (s *Server) sprintJSON(g sprint) object {
	out := object{"id": g.ID, "originBoardId": g.Board, "name": g.Name, "goal": g.Goal, "state": g.State, "self": s.config.BaseURL + agile + "/sprint/" + id(g.ID)}
	if g.Starts != "" {
		out["startDate"] = g.Starts
	}
	if g.Ends != "" {
		out["endDate"] = g.Ends
	}
	if g.Completed != "" {
		out["completeDate"] = g.Completed
	}
	return out
}
func (s *Server) sprints(w http.ResponseWriter, r *http.Request, a actor) error {
	b, err := findBoard(r.Context(), s.db, a, r.PathValue("board"))
	if err != nil {
		return err
	}
	start, limit, err := page(r, 100)
	if err != nil {
		return err
	}
	state := r.URL.Query().Get("state")
	data, err := list(r.Context(), s.db, func(row *sql.Rows) (object, error) { g, scanErr := scanSprint(row); return s.sprintJSON(g), scanErr },
		sprintSelect+" AND s.board=? AND (?='' OR instr(','||?||',',','||s.state||',')>0) ORDER BY s.id", a.ID, a.Admin, b.ID, state, state)
	if err != nil {
		return err
	}
	values, end := slice(data, start, limit)
	writeJSON(w, 200, object{"values": values, "startAt": start, "maxResults": limit, "total": len(data), "isLast": end == len(data)})
	return nil
}
func (s *Server) getSprint(w http.ResponseWriter, r *http.Request, a actor) error {
	g, err := findSprint(r.Context(), s.db, a, r.PathValue("sprint"))
	if err != nil {
		return err
	}
	writeJSON(w, 200, s.sprintJSON(g))
	return nil
}

type sprintInput struct {
	Name, Goal, State, StartDate, EndDate *string
	OriginBoardID                         int64 `json:"originBoardId"`
	MoveToSprintID                        int64 `json:"moveToSprintId"`
}

func applySprint(g *sprint, in sprintInput) error {
	for dst, src := range map[*string]*string{&g.Name: in.Name, &g.Goal: in.Goal, &g.Starts: in.StartDate, &g.Ends: in.EndDate} {
		if src != nil {
			*dst = strings.TrimSpace(*src)
		}
	}
	if g.Name == "" || len(g.Name) > 160 {
		return bad("Sprint name must contain 1 to 160 characters")
	}
	if len(g.Starts) > 80 || len(g.Ends) > 80 {
		return bad("Invalid sprint dates")
	}
	return nil
}
func (s *Server) createSprint(w http.ResponseWriter, r *http.Request, a actor) error {
	ctx := r.Context()
	var in sprintInput
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	b, err := findBoard(ctx, s.db, a, id(in.OriginBoardID))
	if err != nil {
		return err
	}
	if b.Kind != "scrum" {
		return bad("Sprints require a Scrum board")
	}
	p, err := findProject(ctx, s.db, a, b.Key)
	if err != nil {
		return err
	}
	if checkErr := mayWrite(p); checkErr != nil {
		return checkErr
	}
	g := sprint{Board: b.ID, Project: p.ID, State: "future"}
	if checkErr := applySprint(&g, in); checkErr != nil {
		return checkErr
	}
	err = s.db.QueryRowContext(ctx, "INSERT INTO sprints(board,name,goal,starts,ends) VALUES(?,?,?,?,?) RETURNING id", b.ID, g.Name, g.Goal, g.Starts, g.Ends).Scan(&g.ID)
	if err != nil {
		return err
	}
	writeJSON(w, 201, s.sprintJSON(g))
	return nil
}
func (s *Server) editSprint(w http.ResponseWriter, r *http.Request, a actor) error {
	ctx := r.Context()
	var in sprintInput
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	var g sprint
	err := transaction(ctx, s.db, func(tx *sql.Tx) error {
		var err error
		g, err = findSprint(ctx, tx, a, r.PathValue("sprint"))
		if err != nil {
			return err
		}
		p, err := findProject(ctx, tx, a, id(g.Project))
		if err != nil {
			return err
		}
		if checkErr := mayWrite(p); checkErr != nil {
			return checkErr
		}
		if g.State == "closed" {
			return failure{409, "Closed sprints cannot be changed"}
		}
		if checkErr := applySprint(&g, in); checkErr != nil {
			return checkErr
		}
		if in.State != nil && *in.State != g.State {
			switch {
			case g.State == "future" && *in.State == "active":
				var active bool
				if queryErr := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sprints WHERE board=? AND state='active')", g.Board).Scan(&active); queryErr != nil {
					return queryErr
				}
				if active {
					return failure{409, "This board already has an active sprint"}
				}
				if g.Starts == "" {
					g.Starts = now()
				}
			case g.State == "active" && *in.State == "closed":
				if in.MoveToSprintID != 0 {
					target, lookupErr := findSprint(ctx, tx, a, id(in.MoveToSprintID))
					if lookupErr != nil {
						return lookupErr
					}
					if target.Board != g.Board || target.State != "future" {
						return bad("Incomplete issues can move to a future sprint on this board")
					}
				}
				if _, err = tx.ExecContext(ctx, "INSERT INTO sprint_history(sprint,issue,status) SELECT ?,id,status FROM issues WHERE sprint=?", g.ID, g.ID); err != nil {
					return err
				}
				if _, err = tx.ExecContext(ctx, "UPDATE issues SET sprint=NULLIF(?,0),updated=? WHERE sprint=? AND status<>3", in.MoveToSprintID, now(), g.ID); err != nil {
					return err
				}
				g.Completed = now()
			default:
				return bad("Sprints progress from future to active to closed")
			}
			g.State = *in.State
		}
		_, err = tx.ExecContext(ctx, "UPDATE sprints SET name=?,goal=?,starts=?,ends=?,completed=?,state=? WHERE id=?", g.Name, g.Goal, g.Starts, g.Ends, g.Completed, g.State, g.ID)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, 200, s.sprintJSON(g))
	return nil
}
func (s *Server) sprintIssues(w http.ResponseWriter, r *http.Request, a actor) error {
	g, err := findSprint(r.Context(), s.db, a, r.PathValue("sprint"))
	if err != nil {
		return err
	}
	if g.State == "closed" {
		return s.planningIssues(w, r, a, " AND EXISTS(SELECT 1 FROM sprint_history h WHERE h.sprint=? AND h.issue=i.id)", []any{g.ID})
	}
	return s.planningIssues(w, r, a, " AND i.sprint=?", []any{g.ID})
}
func (s *Server) moveSprint(w http.ResponseWriter, r *http.Request, a actor) error {
	return s.setIssueSprint(w, r, a, r.PathValue("sprint"))
}
func (s *Server) moveBacklog(w http.ResponseWriter, r *http.Request, a actor) error {
	return s.setIssueSprint(w, r, a, "")
}
func (s *Server) setIssueSprint(w http.ResponseWriter, r *http.Request, a actor, ref string) error {
	ctx := r.Context()
	var in struct{ Issues []string }
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if len(in.Issues) == 0 || len(in.Issues) > 50 {
		return bad("Provide between 1 and 50 issue keys")
	}
	err := transaction(ctx, s.db, func(tx *sql.Tx) error {
		var g sprint
		if ref != "" {
			var err error
			g, err = findSprint(ctx, tx, a, ref)
			if err != nil {
				return err
			}
			if g.State == "closed" {
				return bad("Cannot add issues to a closed sprint")
			}
		}
		for _, key := range in.Issues {
			p, err := findIssueProject(ctx, tx, a, key)
			if err != nil {
				return err
			}
			if checkErr := mayWrite(p); checkErr != nil {
				return checkErr
			}
			if g.ID != 0 && g.Project != p.ID {
				return bad("Issue must be in the sprint project")
			}
			i, err := lookupIssue(ctx, tx, p, key)
			if err != nil {
				return err
			}
			if i.Sprint == g.ID {
				continue
			}
			if _, err = tx.ExecContext(ctx, "UPDATE issues SET sprint=NULLIF(?,0),updated=? WHERE id=?", g.ID, now(), i.ID); err != nil {
				return err
			}
			if checkErr := history(ctx, tx, i.ID, a.ID, []object{{"field": "Sprint", "from": i.Sprint, "to": g.ID}}); checkErr != nil {
				return checkErr
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	writeJSON(w, 204, nil)
	return nil
}
func (s *Server) rankIssues(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Issues                          []string
		RankBeforeIssue, RankAfterIssue string
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if len(in.Issues) == 0 || len(in.Issues) > 50 || in.RankBeforeIssue != "" && in.RankAfterIssue != "" {
		return bad("Supply up to 50 issues and at most one rank reference")
	}
	ctx := r.Context()
	err := transaction(ctx, s.db, func(tx *sql.Tx) error {
		p, err := findIssueProject(ctx, tx, a, in.Issues[0])
		if err != nil {
			return err
		}
		if checkErr := mayWrite(p); checkErr != nil {
			return checkErr
		}
		selected := []int64{}
		removed := map[int64]bool{}
		var first, last int64
		for _, ref := range in.Issues {
			i, lookupErr := lookupIssue(ctx, tx, p, ref)
			if lookupErr != nil {
				return lookupErr
			}
			if !removed[i.ID] {
				selected = append(selected, i.ID)
				removed[i.ID] = true
				if len(selected) == 1 {
					first, last = i.Rank, i.Rank
				}
				first, last = min(first, i.Rank), max(last, i.Rank)
			}
		}
		ref, side := in.RankBeforeIssue, -1
		if ref == "" {
			ref, side = in.RankAfterIssue, 1
		}
		var anchor int64
		if ref != "" {
			target, lookupErr := lookupIssue(ctx, tx, p, ref)
			if lookupErr != nil {
				return lookupErr
			}
			if removed[target.ID] {
				return bad("Cannot rank relative to an issue being moved")
			}
			anchor = target.Rank
		} else if queryErr := tx.QueryRowContext(ctx, "SELECT MAX(rank) FROM issues WHERE project=?", p.ID).Scan(&anchor); queryErr != nil {
			return queryErr
		}
		first, last = min(first, anchor), max(last, anchor)
		// Rank only the affected interval. Materialize its new order before applying any writes.
		_, err = tx.ExecContext(ctx, `WITH moved AS (SELECT value AS id, key AS position FROM json_each(?)),
			ranked AS MATERIALIZED (
				SELECT i.id, ? - 1 + row_number() OVER (ORDER BY
					CASE WHEN m.id IS NULL THEN i.rank ELSE ? END,
					CASE WHEN m.id IS NULL THEN 0 ELSE ? END, m.position, i.id) AS rank
				FROM issues i LEFT JOIN moved m ON m.id=i.id WHERE i.project=? AND i.rank BETWEEN ? AND ?
			)
			UPDATE issues SET rank=ranked.rank FROM ranked WHERE issues.id=ranked.id AND issues.rank<>ranked.rank`,
			jsonText(selected), first, anchor, side, p.ID, first, last)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, 204, nil)
	return nil
}

type saved struct {
	ID, Filter       int64
	Name, JQL, Owner string
	Shared           bool
}

func scanSaved(row interface{ Scan(...any) error }) (saved, error) {
	var f saved
	err := row.Scan(&f.ID, &f.Filter, &f.Name, &f.JQL, &f.Owner, &f.Shared)
	return f, err
}

const filtersSelect = "SELECT id,0,name,jql,owner,shared FROM filters WHERE (owner=? OR shared)"
const dashboardsSelect = `SELECT d.id,d.filter,d.name,f.jql,d.owner,d.shared FROM dashboards d JOIN filters f ON f.id=d.filter
WHERE (d.owner=? OR d.shared) AND (f.owner=? OR f.shared)`

func filterJSON(f saved) object {
	return object{"id": id(f.ID), "name": f.Name, "jql": f.JQL, "owner": object{"accountId": f.Owner}, "shared": f.Shared}
}
func dashboardJSON(d saved) object {
	return object{"id": id(d.ID), "name": d.Name, "filterId": id(d.Filter), "owner": object{"accountId": d.Owner}, "shared": d.Shared}
}
func (s *Server) savedList(w http.ResponseWriter, r *http.Request, query string, args []any, encode func(saved) object) error {
	start, limit, err := page(r, 100)
	if err != nil {
		return err
	}
	data, err := list(r.Context(), s.db, func(row *sql.Rows) (object, error) { f, scanErr := scanSaved(row); return encode(f), scanErr }, query+" ORDER BY 3,1", args...)
	if err != nil {
		return err
	}
	values, end := slice(data, start, limit)
	writeJSON(w, 200, object{"values": values, "dashboards": values, "startAt": start, "maxResults": limit, "total": len(data), "isLast": end == len(data)})
	return nil
}
func (s *Server) filters(w http.ResponseWriter, r *http.Request, a actor) error {
	return s.savedList(w, r, filtersSelect, []any{a.ID}, filterJSON)
}
func (s *Server) dashboards(w http.ResponseWriter, r *http.Request, a actor) error {
	return s.savedList(w, r, dashboardsSelect, []any{a.ID, a.ID}, dashboardJSON)
}
func (s *Server) getFilter(w http.ResponseWriter, r *http.Request, a actor) error {
	f, err := scanSaved(s.db.QueryRowContext(r.Context(), filtersSelect+" AND id=?", a.ID, matchID(r.PathValue("filter"))))
	if err != nil {
		return err
	}
	writeJSON(w, 200, filterJSON(f))
	return nil
}
func (s *Server) getDashboard(w http.ResponseWriter, r *http.Request, a actor) error {
	d, err := scanSaved(s.db.QueryRowContext(r.Context(), dashboardsSelect+" AND d.id=?", a.ID, a.ID, matchID(r.PathValue("dashboard"))))
	if err != nil {
		return err
	}
	writeJSON(w, 200, dashboardJSON(d))
	return nil
}
func (s *Server) createFilter(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Name, JQL string
		Shared    bool
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 160 {
		return bad("A filter name is required")
	}
	if _, err := parseJQL(in.JQL, a.ID); err != nil {
		return err
	}
	f := saved{Name: in.Name, JQL: in.JQL, Owner: a.ID, Shared: in.Shared}
	err := s.db.QueryRowContext(r.Context(), "INSERT INTO filters(owner,name,jql,shared) VALUES(?,?,?,?) RETURNING id", a.ID, f.Name, f.JQL, f.Shared).Scan(&f.ID)
	if err != nil {
		return err
	}
	writeJSON(w, 201, filterJSON(f))
	return nil
}
func (s *Server) createDashboard(w http.ResponseWriter, r *http.Request, a actor) error {
	var in struct {
		Name     string
		FilterID any `json:"filterId"`
		Shared   bool
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 160 {
		return bad("A dashboard name is required")
	}
	f, err := scanSaved(s.db.QueryRowContext(r.Context(), filtersSelect+" AND id=?", a.ID, matchID(reference(in.FilterID))))
	if errors.Is(err, sql.ErrNoRows) {
		return bad("Choose an accessible filter")
	}
	if err != nil {
		return err
	}
	if in.Shared && !f.Shared {
		return bad("A shared dashboard requires a shared filter")
	}
	d := saved{Name: in.Name, Filter: f.ID, Owner: a.ID, Shared: in.Shared}
	err = s.db.QueryRowContext(r.Context(), "INSERT INTO dashboards(owner,name,filter,shared) VALUES(?,?,?,?) RETURNING id", a.ID, d.Name, d.Filter, d.Shared).Scan(&d.ID)
	if err != nil {
		return err
	}
	writeJSON(w, 201, dashboardJSON(d))
	return nil
}

func (s *Server) editFilter(w http.ResponseWriter, r *http.Request, a actor) error {
	var input struct {
		Name, JQL *string
		Shared    *bool
	}
	if err := readJSON(w, r, &input); err != nil {
		return err
	}
	ctx := r.Context()
	var f saved
	err := transaction(ctx, s.db, func(tx *sql.Tx) error {
		var err error
		f, err = scanSaved(tx.QueryRowContext(ctx, filtersSelect+" AND id=? AND owner=?", a.ID, matchID(r.PathValue("filter")), a.ID))
		if err != nil {
			return err
		}
		if input.Name != nil {
			f.Name = strings.TrimSpace(*input.Name)
			if f.Name == "" || len(f.Name) > 160 {
				return bad("A filter name is required")
			}
		}
		if input.JQL != nil {
			if _, parseErr := parseJQL(*input.JQL, a.ID); parseErr != nil {
				return parseErr
			}
			f.JQL = *input.JQL
		}
		if input.Shared != nil {
			f.Shared = *input.Shared
		}
		if !f.Shared {
			var referenced bool
			if queryErr := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM dashboards WHERE filter=? AND (shared OR owner<>?))", f.ID, a.ID).Scan(&referenced); queryErr != nil {
				return queryErr
			}
			if referenced {
				return failure{409, "This filter powers a dashboard that requires sharing"}
			}
		}
		_, err = tx.ExecContext(ctx, "UPDATE filters SET name=?,jql=?,shared=? WHERE id=?", f.Name, f.JQL, f.Shared, f.ID)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, 200, filterJSON(f))
	return nil
}

func (s *Server) deleteFilter(w http.ResponseWriter, r *http.Request, a actor) error {
	ctx, filter := r.Context(), matchID(r.PathValue("filter"))
	err := transaction(ctx, s.db, func(tx *sql.Tx) error {
		var owned, used bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM filters WHERE id=? AND owner=?),
			EXISTS(SELECT 1 FROM dashboards WHERE filter=?)`, filter, a.ID, filter).Scan(&owned, &used); err != nil {
			return err
		}
		if !owned {
			return missing()
		}
		if used {
			return failure{409, "Remove this filter from its dashboards before deleting it"}
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM filters WHERE id=?", filter)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, 204, nil)
	return nil
}

func (s *Server) editDashboard(w http.ResponseWriter, r *http.Request, a actor) error {
	var input struct {
		Name     *string
		FilterID any `json:"filterId"`
		Shared   *bool
	}
	if err := readJSON(w, r, &input); err != nil {
		return err
	}
	ctx := r.Context()
	var d saved
	err := transaction(ctx, s.db, func(tx *sql.Tx) error {
		var err error
		d, err = scanSaved(tx.QueryRowContext(ctx, dashboardsSelect+" AND d.id=? AND d.owner=?", a.ID, a.ID, matchID(r.PathValue("dashboard")), a.ID))
		if err != nil {
			return err
		}
		if input.Name != nil {
			d.Name = strings.TrimSpace(*input.Name)
			if d.Name == "" || len(d.Name) > 160 {
				return bad("A dashboard name is required")
			}
		}
		if input.FilterID != nil {
			d.Filter = matchID(reference(input.FilterID))
		}
		if input.Shared != nil {
			d.Shared = *input.Shared
		}
		f, err := scanSaved(tx.QueryRowContext(ctx, filtersSelect+" AND id=?", a.ID, d.Filter))
		if errors.Is(err, sql.ErrNoRows) {
			return bad("Choose an accessible filter")
		}
		if err != nil {
			return err
		}
		if d.Shared && !f.Shared {
			return bad("A shared dashboard requires a shared filter")
		}
		_, err = tx.ExecContext(ctx, "UPDATE dashboards SET name=?,filter=?,shared=? WHERE id=?", d.Name, d.Filter, d.Shared, d.ID)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, 200, dashboardJSON(d))
	return nil
}

func (s *Server) deleteDashboard(w http.ResponseWriter, r *http.Request, a actor) error {
	result, err := s.db.ExecContext(r.Context(), "DELETE FROM dashboards WHERE id=? AND owner=?", matchID(r.PathValue("dashboard")), a.ID)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return missing()
	}
	writeJSON(w, 204, nil)
	return nil
}

func (s *Server) dashboardData(w http.ResponseWriter, r *http.Request, a actor) error {
	ctx := r.Context()
	d, err := scanSaved(s.db.QueryRowContext(ctx, dashboardsSelect+" AND d.id=?", a.ID, a.ID, matchID(r.PathValue("dashboard"))))
	if err != nil {
		return err
	}
	q, err := parseJQL(d.JQL, a.ID)
	if err != nil {
		return err
	}
	issues, err := s.queryIssues(ctx, a, q, "", nil, 0, 50)
	if err != nil {
		return err
	}
	items := []object{}
	for _, i := range issues {
		items = append(items, s.issueJSON(i, nil))
	}
	args := append([]any{a.ID, a.Admin}, q.args...)
	groups, err := list(ctx, s.db, func(row *sql.Rows) (object, error) {
		var status, count int
		var who, name string
		scanErr := row.Scan(&status, &who, &name, &count)
		return object{"status": statusNames[status], "accountId": who, "displayName": name, "count": count}, scanErr
	}, "SELECT i.status,COALESCE(aa.id,''),COALESCE(aa.name,'Unassigned'),COUNT(*)"+issueFrom+issueVisibility+" AND ("+q.where+") GROUP BY i.status,aa.id,aa.name ORDER BY i.status,aa.name", args...)
	if err != nil {
		return err
	}
	statusCounts := map[string]int{}
	people := map[string]object{}
	for _, g := range groups {
		count, who, name := g["count"].(int), g["accountId"].(string), g["displayName"].(string)
		statusCounts[g["status"].(string)] += count
		if people[who] == nil {
			people[who] = object{"accountId": who, "displayName": name, "count": 0}
		}
		people[who]["count"] = people[who]["count"].(int) + count
	}
	assignees := []object{}
	for _, value := range people {
		assignees = append(assignees, value)
	}
	slices.SortFunc(assignees, func(a, b object) int {
		if byName := strings.Compare(a["displayName"].(string), b["displayName"].(string)); byName != 0 {
			return byName
		}
		return strings.Compare(a["accountId"].(string), b["accountId"].(string))
	})
	writeJSON(w, 200, object{"dashboard": dashboardJSON(d), "issues": items, "byStatus": statusCounts, "byAssignee": assignees})
	return nil
}
