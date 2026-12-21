package ticket

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fixture struct {
	t      *testing.T
	s      *Server
	db     *sql.DB
	tokens map[string]string
}

func testServer(t *testing.T) *fixture {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s, err := New(db, Config{BaseURL: "https://tk.example.test"})
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{t: t, s: s, db: db, tokens: map[string]string{}}
}
func (f *fixture) user(alias string) string {
	f.t.Helper()
	ctx := context.Background()
	var account string
	err := transaction(ctx, f.db, func(tx *sql.Tx) error {
		var registerErr error
		account, registerErr = registerIdentity(ctx, tx, "google:"+alias, alias+"@example.test", alias)
		if registerErr != nil || alias != "admin" {
			return registerErr
		}
		_, updateErr := tx.ExecContext(ctx, "UPDATE accounts SET admin=1,state='active' WHERE id=?", account)
		return updateErr
	})
	if err != nil {
		f.t.Fatal(err)
	}
	token, err := f.s.addCredential(ctx, account, "api", "test", time.Hour)
	if err != nil {
		f.t.Fatal(err)
	}
	f.tokens[alias] = token
	return account
}
func (f *fixture) req(alias, method, path string, body any, status int) map[string]any {
	f.t.Helper()
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	r := httptest.NewRequest(method, path, bytes.NewReader(raw))
	if alias != "" {
		r.Header.Set("Authorization", "Bearer "+f.tokens[alias])
	}
	w := httptest.NewRecorder()
	f.s.ServeHTTP(w, r)
	if w.Code != status {
		f.t.Fatalf("%s %s: wanted %d, got %d: %s", method, path, status, w.Code, w.Body.String())
	}
	var data map[string]any
	if w.Body.Len() > 0 && w.Body.Bytes()[0] == '{' {
		if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
			f.t.Fatal(err)
		}
	}
	return data
}
func first(t *testing.T, value any) map[string]any {
	t.Helper()
	values, ok := value.([]any)
	if !ok || len(values) == 0 {
		t.Fatalf("missing values: %#v", value)
	}
	return values[0].(map[string]any)
}

func TestIssueClientAndProjectIsolation(t *testing.T) {
	f := testServer(t)
	f.user("admin")
	f.req("admin", "PUT", "/ticket/admin/registration", object{"mode": "manual"}, 204)
	member := f.user("member")
	f.user("visitor")
	f.req("member", "GET", platform+"/myself", nil, 403)
	f.req("admin", "PUT", "/ticket/admin/accounts/"+member, object{"state": "active"}, 204)
	f.req("member", "GET", platform+"/myself", nil, 200)
	f.req("admin", "POST", platform+"/project", object{"key": "ABC", "name": "Alpha"}, 201)
	f.req("admin", "PUT", "/ticket/project/ABC/members/"+member, object{"role": "member"}, 204)
	meta := f.req("member", "GET", platform+"/issue/createmeta/ABC/issuetypes", nil, 200)
	kind := first(t, meta["issueTypes"])["id"].(string)
	created := f.req("member", "POST", platform+"/issue", object{"fields": object{
		"project": object{"key": "ABC"}, "summary": "Fix the navigation", "issuetype": object{"id": kind}, "description": "First line\nSecond line",
	}}, 201)
	key := created["key"].(string)
	if key != "ABC-1" {
		t.Fatalf("issue key %q", key)
	}
	f.req("member", "PUT", platform+"/issue/"+key, object{"fields": object{"priority": object{"name": "High"}, "assignee": object{"accountId": member}}}, 204)
	f.req("member", "POST", platform+"/issue/"+key+"/comment", object{"body": "Fixed in review"}, 201)
	steps := f.req("member", "GET", platform+"/issue/"+key+"/transitions", nil, 200)
	step := first(t, steps["transitions"])["id"]
	f.req("member", "POST", platform+"/issue/"+key+"/transitions", object{"transition": object{"id": step}}, 204)
	byID := f.req("member", "GET", platform+"/issue/"+created["id"].(string)+"?fields=summary,description,status", nil, 200)
	fields := byID["fields"].(map[string]any)
	if len(fields) != 3 || fields["description"].(map[string]any)["type"] != "doc" {
		t.Fatalf("wrong projection: %#v", fields)
	}
	found := f.req("member", "POST", platform+"/search/jql", object{"jql": `project = ABC AND (priority IN (High, Highest) OR status = Done) AND assignee = currentUser() ORDER BY rank`}, 200)
	if first(t, found["issues"])["key"] != key {
		t.Fatal(found)
	}
	f.req("member", "POST", platform+"/search/jql", object{"jql": "project = ABC OR nonsense = 4"}, 400)
	foundText := f.req("member", "POST", platform+"/search/jql", object{"jql": `description ~ "First line"`}, 200)
	if first(t, foundText["issues"])["key"] != key {
		t.Fatal("ADF text was not searched")
	}
	markup := f.req("member", "POST", platform+"/search/jql", object{"jql": `description ~ "paragraph"`}, 200)
	if len(markup["issues"].([]any)) != 0 {
		t.Fatal("ADF markup was searched as user content")
	}
	changes := f.req("member", "GET", platform+"/issue/"+key+"/changelog", nil, 200)
	if changes["total"] != float64(2) {
		t.Fatalf("changelog: %#v", changes)
	}
	visitor := f.req("admin", "GET", "/ticket/admin/registration", nil, 200)
	for _, entry := range visitor["accounts"].([]any) {
		a := entry.(map[string]any)
		if a["displayName"] == "visitor" {
			f.req("admin", "PUT", "/ticket/admin/accounts/"+a["accountId"].(string), object{"state": "active"}, 204)
		}
	}
	f.req("visitor", "GET", platform+"/issue/"+key, nil, 404)
	f.req("visitor", "GET", platform+"/issue/"+key+"/comment", nil, 404)
	denied := f.req("visitor", "GET", platform+"/search/jql?jql=project%3DABC", nil, 200)
	if len(denied["issues"].([]any)) != 0 {
		t.Fatal("search leaked a private issue")
	}
}

func TestBoardsSprintsDashboardsAndPagination(t *testing.T) {
	f := testServer(t)
	f.user("admin")
	f.req("admin", "POST", platform+"/project", object{"key": "PL", "name": "Planning"}, 201)
	var keys []string
	for _, summary := range []string{"First", "Second", "Third"} {
		i := f.req("admin", "POST", platform+"/issue", object{"fields": object{"project": object{"key": "PL"}, "summary": summary}}, 201)
		keys = append(keys, i["key"].(string))
	}
	f.req("admin", "PUT", agile+"/issue/rank", object{"issues": []string{keys[2]}, "rankBeforeIssue": keys[0]}, 204)
	kanban := first(t, f.req("admin", "GET", agile+"/board?type=kanban", nil, 200)["values"])
	items := f.req("admin", "GET", agile+"/board/"+id(int64(kanban["id"].(float64)))+"/issue", nil, 200)
	if first(t, items["issues"])["key"] != keys[2] {
		t.Fatal("rank not applied")
	}
	page := f.req("admin", "POST", platform+"/search/jql", object{"jql": "project = PL ORDER BY Rank", "maxResults": 1}, 200)
	next := f.req("admin", "POST", platform+"/search/jql", object{"jql": "project = PL ORDER BY Rank", "maxResults": 1, "nextPageToken": page["nextPageToken"]}, 200)
	if first(t, next["issues"])["key"] != keys[0] {
		t.Fatal("next page lost rank order")
	}
	board := first(t, f.req("admin", "GET", agile+"/board?type=scrum", nil, 200)["values"])
	sprint := f.req("admin", "POST", agile+"/sprint", object{"name": "Sprint 1", "originBoardId": board["id"]}, 201)
	path := agile + "/sprint/" + id(int64(sprint["id"].(float64)))
	f.req("admin", "POST", path+"/issue", object{"issues": keys[:2]}, 204)
	f.req("admin", "POST", path, object{"state": "active"}, 200)
	f.req("admin", "POST", platform+"/issue/"+keys[0]+"/transitions", object{"transition": object{"id": "3"}}, 204)
	f.req("admin", "POST", path, object{"state": "closed"}, 200)
	history := f.req("admin", "GET", path+"/issue", nil, 200)
	if len(history["issues"].([]any)) != 2 {
		t.Fatal("closed sprint lost history")
	}
	boardPath := agile + "/board/" + id(int64(board["id"].(float64)))
	backlog := f.req("admin", "GET", boardPath+"/backlog", nil, 200)
	if len(backlog["issues"].([]any)) != 2 {
		t.Fatal("unfinished issue was not returned to the backlog")
	}
	filter := f.req("admin", "POST", platform+"/filter", object{"name": "Planning", "jql": "project = PL", "shared": true}, 201)
	dash := f.req("admin", "POST", platform+"/dashboard", object{"name": "Trends", "filterId": filter["id"], "shared": true}, 201)
	dashPath := "/ticket/dashboard/" + dash["id"].(string) + "/data"
	data := f.req("admin", "GET", dashPath, nil, 200)
	if data["byStatus"].(map[string]any)["Done"] != float64(1) {
		t.Fatal(data)
	}
	f.req("admin", "PUT", "/ticket/admin/registration", object{"mode": "automatic"}, 204)
	f.user("other")
	shared := f.req("other", "GET", dashPath, nil, 200)
	if len(shared["issues"].([]any)) != 0 || len(shared["byStatus"].(map[string]any)) != 0 {
		t.Fatal("dashboard leaked data")
	}
	filterPath := platform + "/filter/" + filter["id"].(string)
	f.req("admin", "PUT", filterPath, object{"shared": false}, 409)
	f.req("admin", "DELETE", filterPath, nil, 409)
	f.req("other", "PUT", platform+"/dashboard/"+dash["id"].(string), object{"name": "Unauthorized"}, 404)
	f.req("admin", "PUT", platform+"/dashboard/"+dash["id"].(string), object{"name": "Planning dashboard"}, 200)
	f.req("admin", "DELETE", platform+"/dashboard/"+dash["id"].(string), nil, 204)
	f.req("admin", "DELETE", filterPath, nil, 204)
}

func TestBoardCompactPagesAndRankInterval(t *testing.T) {
	f := testServer(t)
	f.user("admin")
	f.req("admin", "POST", platform+"/project", object{"key": "RANK", "name": "Ranking"}, 201)
	for range 6 {
		f.req("admin", "POST", platform+"/issue", object{"fields": object{"project": object{"key": "RANK"}, "summary": "A card", "description": "Longer details"}}, 201)
	}
	if _, err := f.db.Exec("UPDATE issues SET rank=rank*10"); err != nil {
		t.Fatal(err)
	}
	f.req("admin", "POST", platform+"/issue/RANK-6/transitions", object{"transition": object{"id": "2"}}, 204)
	board := first(t, f.req("admin", "GET", agile+"/board?type=kanban", nil, 200)["values"])
	path := agile + "/board/" + id(int64(board["id"].(float64))) + "/issue"
	params := "?maxResults=3&includeTotal=false&jql=status%3D1&fields=summary,status,assignee"
	firstPage := f.req("admin", "GET", path+params, nil, 200)
	items := firstPage["issues"].([]any)
	if len(items) != 3 || firstPage["isLast"] != false || firstPage["total"] != nil || len(first(t, items)["fields"].(map[string]any)) != 3 {
		t.Fatal(firstPage)
	}
	secondPage := f.req("admin", "GET", path+params+"&startAt=3", nil, 200)
	if len(secondPage["issues"].([]any)) != 2 || secondPage["isLast"] != true {
		t.Fatal(secondPage)
	}
	f.req("admin", "PUT", agile+"/issue/rank", object{"issues": []string{"RANK-5", "RANK-2"}, "rankAfterIssue": "RANK-3"}, 204)
	result := f.req("admin", "GET", path, nil, 200)
	var keys []string
	for _, row := range result["issues"].([]any) {
		keys = append(keys, row.(map[string]any)["key"].(string))
	}
	if got := strings.Join(keys, ","); got != "RANK-1,RANK-3,RANK-5,RANK-2,RANK-4,RANK-6" || result["total"] != float64(6) {
		t.Fatal(keys, result["total"])
	}
	var firstRank, lastRank int
	if err := f.db.QueryRow("SELECT MIN(rank),MAX(rank) FROM issues").Scan(&firstRank, &lastRank); err != nil || firstRank != 10 || lastRank != 60 {
		t.Fatal(firstRank, lastRank, err)
	}
	f.req("admin", "PUT", agile+"/issue/rank", object{"issues": []string{"RANK-1", "RANK-3"}}, 204)
	result = f.req("admin", "GET", path+"?startAt=4", nil, 200)
	keys = keys[:0]
	for _, row := range result["issues"].([]any) {
		keys = append(keys, row.(map[string]any)["key"].(string))
	}
	if got := strings.Join(keys, ","); got != "RANK-1,RANK-3" {
		t.Fatal(keys)
	}
}

func TestSearchTextUpgradeAndRefresh(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v1.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := embedded.ReadFile("schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(string(legacy)+`
		PRAGMA application_id=1414214146; PRAGMA user_version=1;
		INSERT INTO projects(id,key,name) VALUES(1,'OLD','Old');
		INSERT INTO issues(key,project,summary,description,rank,created,updated) VALUES('OLD-1',1,'An issue',?,1,'','');`, asADF("Original text")); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	upgraded, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer upgraded.Close()
	var description string
	if err := upgraded.QueryRow("SELECT description_text FROM issues WHERE key='OLD-1'").Scan(&description); err != nil || description != "Original text" {
		t.Fatal(description, err)
	}
	if _, err := upgraded.Exec("UPDATE issues SET description=? WHERE key='OLD-1'", asADF("Edited text")); err != nil {
		t.Fatal(err)
	}
	if err := upgraded.QueryRow("SELECT description_text FROM issues WHERE key='OLD-1'").Scan(&description); err != nil || description != "Edited text" {
		t.Fatal(description, err)
	}
}

func TestUsernameSettingsUpgradePreservesRegistration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v3.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"schema.sql", "search_text.sql", "auth_settings.sql"} {
		schema, err := embedded.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(schema)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`
		PRAGMA application_id=1414214146; PRAGMA user_version=3;
		INSERT INTO settings(key,value) VALUES('registration','manual');
		UPDATE local_admin_password SET hash='test-admin-hash' WHERE id=1;`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	upgraded, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer upgraded.Close()
	mode, usernames, err := registrationPolicy(t.Context(), upgraded)
	if err != nil || mode != "manual" || usernames {
		t.Fatalf("unexpected upgraded settings: %q, %t, %v", mode, usernames, err)
	}
	hash, err := localAdminHash(t.Context(), upgraded)
	if err != nil || hash != "test-admin-hash" {
		t.Fatal("administrator password was not preserved", err)
	}
}

func TestRegistrationModesAndCredentials(t *testing.T) {
	f := testServer(t)
	f.user("admin")
	f.req("admin", "PUT", "/ticket/admin/registration", object{"mode": "manual"}, 204)
	pending := f.user("pending")
	f.req("pending", "GET", platform+"/myself", nil, 403)
	f.req("admin", "PUT", "/ticket/admin/registration", object{"mode": "disabled"}, 204)
	disabled := f.user("disabled")
	f.req("disabled", "GET", platform+"/myself", nil, 403)
	var state string
	if err := f.db.QueryRow("SELECT state FROM accounts WHERE id=?", disabled).Scan(&state); err != nil || state != "unregistered" {
		t.Fatalf("disabled registration = %q, %v", state, err)
	}
	f.req("admin", "PUT", "/ticket/admin/accounts/"+pending, object{"state": "active"}, 204)
	f.req("pending", "GET", platform+"/myself", nil, 200)
	f.req("admin", "PUT", "/ticket/admin/accounts/"+pending, object{"state": "suspended"}, 204)
	f.req("admin", "PUT", "/ticket/admin/registration", object{"mode": "automatic"}, 204)
	if f.user("pending") != pending {
		t.Fatal("identity changed across sign-ins")
	}
	f.req("pending", "GET", platform+"/myself", nil, 403)
	f.user("automatic")
	f.req("automatic", "GET", platform+"/myself", nil, 200)
	f.req("automatic", "POST", "/ticket/tokens", object{"name": "blocked"}, 403)
	r := httptest.NewRequest("GET", platform+"/myself", nil)
	r.SetBasicAuth("automatic@example.test", f.tokens["automatic"])
	w := httptest.NewRecorder()
	f.s.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	session, err := f.s.addCredential(context.Background(), disabled, "session", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	r = httptest.NewRequest("GET", "/auth/status", nil)
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: session})
	w = httptest.NewRecorder()
	f.s.ServeHTTP(w, r)
	if !strings.Contains(w.Body.String(), "unregistered") {
		t.Fatal(w.Body.String())
	}
	r = httptest.NewRequest("POST", "/auth/logout", nil)
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: session})
	w = httptest.NewRecorder()
	f.s.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
	r.Header.Set("Origin", "https://tk.example.test")
	w = httptest.NewRecorder()
	f.s.ServeHTTP(w, r)
	if w.Code != 204 {
		t.Fatal(w.Code)
	}
}

func TestTicketMigrationAndRollback(t *testing.T) {
	f := testServer(t)
	f.user("admin")
	path := filepath.Join(t.TempDir(), "ticket.db")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	queries := []string{
		`CREATE TABLE users(user_id,username,password_hash,role,display_name,email)`,
		`CREATE TABLE projects(project_id,prefix,title,visibility)`,
		`CREATE TABLE project_members(project_id,user_id,role)`,
		`CREATE TABLE tickets(ticket_id,project_id,parent_id,type,title,created_by,draft DEFAULT 0,assignee DEFAULT '',complete DEFAULT 0)`,
		`CREATE TABLE comments(id INTEGER PRIMARY KEY,item_id,user_id,comment,created_at DEFAULT CURRENT_TIMESTAMP)`,
		`CREATE TABLE dependencies(project_id,ticket_id,depends_on,created_by)`,
		`CREATE TABLE ticket_history(id INTEGER PRIMARY KEY,project_id,ticket_id,event_type,payload,created_by,created_at DEFAULT CURRENT_TIMESTAMP)`,
		`INSERT INTO users(user_id,username,password_hash,role,display_name,email) VALUES ('legacy','legacy','x','admin','Legacy User','legacy@example.test')`,
		`INSERT INTO projects(project_id,prefix,title,visibility) VALUES (100,'OLD','Old project','private')`,
		`INSERT INTO project_members(project_id,user_id,role) VALUES (100,'legacy','owner')`,
		`INSERT INTO tickets(ticket_id,project_id,type,title,created_by,draft,assignee) VALUES('OLD-2',100,'story','Headline','legacy',0,'legacy')`,
		`INSERT INTO tickets(ticket_id,project_id,parent_id,type,title,created_by,complete) VALUES('OLD-9',100,'OLD-2','bug','Follow-up','legacy',1)`,
		`INSERT INTO comments(item_id,user_id,comment) VALUES('OLD-9','legacy','Migration comment')`,
		`INSERT INTO dependencies(project_id,ticket_id,depends_on,created_by) VALUES(100,'OLD-9','OLD-2','legacy')`,
		`INSERT INTO ticket_history(project_id,ticket_id,event_type,payload,created_by) VALUES(100,'OLD-9','updated','{}','legacy')`,
	}
	for _, query := range queries {
		if _, err = legacy.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	if err = legacy.Close(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	report, err := ImportTicket(ctx, f.db, path, true)
	if err != nil || report.Issues != 2 || report.Comments != 1 || !report.DryRun {
		t.Fatalf("%+v %v", report, err)
	}
	f.req("admin", "GET", platform+"/project/OLD", nil, 404)
	report, err = ImportTicket(ctx, f.db, path, false)
	if err != nil || report.Issues != 2 || report.Links != 1 || report.History != 1 || report.Memberships != 1 {
		t.Fatalf("%+v %v", report, err)
	}
	second, err := ImportTicket(ctx, f.db, path, false)
	if err != nil || !second.AlreadyImported {
		t.Fatalf("%+v %v", second, err)
	}
	i := f.req("admin", "GET", platform+"/issue/OLD-9", nil, 200)
	if i["fields"].(map[string]any)["parent"].(map[string]any)["key"] != "OLD-2" {
		t.Fatal(i)
	}
	created := f.req("admin", "POST", platform+"/issue", object{"fields": object{"project": object{"key": "OLD"}, "summary": "Next"}}, 201)
	if created["key"] != "OLD-10" {
		t.Fatal(created)
	}
	f.req("admin", "PUT", "/ticket/admin/registration", object{"mode": "automatic"}, 204)
	account := f.user("linked")
	legacyIdentity := first(t, f.req("admin", "GET", "/ticket/admin/imported-accounts", nil, 200)["values"])["accountId"].(string)
	f.req("linked", "GET", platform+"/issue/OLD-9", nil, 404)
	f.req("admin", "PUT", "/ticket/admin/imported-accounts/"+legacyIdentity, object{"accountId": account, "restoreMemberships": true}, 204)
	f.req("linked", "GET", platform+"/issue/OLD-9", nil, 200)
	comment := first(t, f.req("linked", "GET", platform+"/issue/OLD-9/comment", nil, 200)["comments"])
	if comment["author"].(map[string]any)["accountId"] != account {
		t.Fatal("legacy authorship was not linked")
	}
}

func TestImportOlderTicketSnapshot(t *testing.T) {
	f := testServer(t)
	f.user("admin")
	path := filepath.Join(t.TempDir(), "older-ticket.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE users(user_id TEXT,username TEXT);
		CREATE TABLE projects(project_id INTEGER,prefix TEXT,title TEXT,ticket_sequence INTEGER);
		CREATE TABLE tasks(task_id TEXT,project_id INTEGER,type TEXT,title TEXT,description TEXT);
		INSERT INTO users VALUES('old','older');
		INSERT INTO projects VALUES(1,'O','Older project',15);
		INSERT INTO tasks VALUES('O-T-6',1,'task','Older task','Description');`)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil {
		t.Fatal("server opened a source Ticket database as Ticket")
	}
	if _, err := ImportTicket(context.Background(), f.db, path, false); err != nil {
		t.Fatal(err)
	}
	f.req("admin", "GET", platform+"/issue/O-T-6", nil, 200)
	created := f.req("admin", "POST", platform+"/issue", object{"fields": object{"project": object{"key": "O"}, "summary": "Next"}}, 201)
	if created["key"] != "O-16" {
		t.Fatal(created)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestCloudImportThroughAPI(t *testing.T) {
	f := testServer(t)
	f.user("admin")
	mock := map[string]string{
		"/rest/api/3/project/CLOUD":         `{"id":"100","key":"CLOUD","name":"Cloud source"}`,
		"/rest/api/3/search/jql":            `{"isLast":true,"issues":[{"id":"10001","key":"CLOUD-1","fields":{"summary":"Imported issue","issuetype":{"name":"Story"},"status":{"name":"Done","statusCategory":{"key":"done"}},"reporter":{"accountId":"source","displayName":"Source Reporter"},"customfield_10001":5,"attachment":[{"id":"1","filename":"readme.txt","mimeType":"text/plain","size":4}]}},{"id":"10002","key":"CLOUD-2","fields":{"summary":"Restricted","security":{"id":"500"}}}]}`,
		"/rest/api/3/issue/10001/comment":   `{"total":2,"comments":[{"author":{"accountId":"source","displayName":"Source Reporter"},"body":{"type":"doc","version":1,"content":[]},"created":"2026-12-20T00:00:00Z"},{"visibility":{"type":"role"},"body":{"type":"doc","version":1,"content":[]}}]}`,
		"/rest/api/3/issue/10001/changelog": `{"total":1,"values":[{"author":{"accountId":"source","displayName":"Source Reporter"},"items":[{"field":"status","toString":"Done"}]}]}`,
		"/rest/api/3/attachment/content/1":  "file",
	}
	j := cloudImporter{
		client: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			body, ok := mock[r.URL.Path]
			if !ok {
				t.Fatalf("unexpected upstream %s", r.URL)
			}
			if email, token, ok := r.BasicAuth(); !ok || email != "test@example.test" || token != "token" {
				t.Fatal("missing upstream auth")
			}
			if strings.Contains(r.URL.Path, "attachment") && r.URL.Query().Get("redirect") != "false" {
				t.Fatal("attachment request can redirect")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
		})},
		source:   CloudSource{Site: "https://example.atlassian.net", Project: "CLOUD", Email: "test@example.test", Token: "token"},
		accounts: map[string]bool{}, stagingDir: t.TempDir(), bundle: importBundle{source: "https://example.atlassian.net/CLOUD"},
	}
	if err := j.download(context.Background()); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(j.stagingDir)
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	if _, _, err := j.stageAttachment(context.Background(), "1", 2); err == nil {
		t.Fatal("oversized attachment was staged")
	}
	if remaining, err := os.ReadDir(j.stagingDir); err != nil || len(remaining) != 1 {
		t.Fatal(remaining, err)
	}
	report, err := storeImport(context.Background(), f.db, j.bundle, false)
	if err != nil || report.Issues != 1 || report.Attachments != 1 || report.Comments != 1 || report.History != 1 || len(report.Warnings) != 2 {
		t.Fatalf("%+v %v", report, err)
	}
	i := f.req("admin", "GET", platform+"/issue/CLOUD-1", nil, 200)
	fields := i["fields"].(map[string]any)
	if fields["customfield_10001"] != float64(5) {
		t.Fatal(i)
	}
	source, ok := fields["ticketSource"].(map[string]any)
	if !ok || source["sourceIssueId"] != "10001" {
		t.Fatalf("cloud source metadata: %#v", fields["ticketSource"])
	}
	r := httptest.NewRequest("GET", platform+"/attachment/content/1", nil)
	r.Header.Set("Authorization", "Bearer "+f.tokens["admin"])
	w := httptest.NewRecorder()
	f.s.ServeHTTP(w, r)
	if w.Code != 200 || w.Body.String() != "file" {
		t.Fatal(w.Code, w.Body.String())
	}
	previous, err := ImportSource(context.Background(), f.db, SourceImport{URL: j.source.Site + "/browse/" + j.source.Project}, true)
	if err != nil || !previous.AlreadyImported || !previous.DryRun || previous.Attachments != report.Attachments {
		t.Fatalf("repeat import should return the saved report without cloud credentials: %+v %v", previous, err)
	}
}

func TestOpenAPIListsImplementedOperations(t *testing.T) {
	f := testServer(t)
	body, err := embedded.ReadFile("openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		OpenAPI string
		Paths   map[string]map[string]struct {
			OperationID string
			Responses   map[string]any
		}
	}
	if err = json.Unmarshal(body, &spec); err != nil {
		t.Fatal(err)
	}
	if spec.OpenAPI != "3.1.0" || len(spec.Paths) < 35 {
		t.Fatal("incomplete OpenAPI")
	}
	ids := map[string]bool{}
	replacer := strings.NewReplacer("{issue}", "123", "{project}", "ABC", "{type}", "1", "{board}", "1", "{sprint}", "1", "{filter}", "1", "{dashboard}", "1", "{attachment}", "1", "{name}", "test", "{account}", "test")
	for route, methods := range spec.Paths {
		for method, operation := range methods {
			if operation.OperationID == "" || ids[operation.OperationID] || len(operation.Responses) == 0 {
				t.Fatalf("invalid %s %s", method, route)
			}
			ids[operation.OperationID] = true
			req := httptest.NewRequest(strings.ToUpper(method), replacer.Replace(route), nil)
			_, pattern := f.s.mux.Handler(req)
			if pattern != strings.ToUpper(method)+" "+route {
				t.Errorf("operation %s %s matches %q", method, route, pattern)
			}
		}
	}
}

func TestActivitySettingsUpgradePreservesExistingIssues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v4.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"schema.sql", "search_text.sql", "auth_settings.sql", "username_settings.sql"} {
		schema, readErr := embedded.ReadFile(name)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if _, execErr := db.Exec(string(schema)); execErr != nil {
			t.Fatal(execErr)
		}
	}
	if _, err := db.Exec(`
		PRAGMA application_id=1414214146; PRAGMA user_version=4;
		INSERT INTO projects(id,key,name) VALUES(1,'EXISTING','Existing project');
		INSERT INTO issues(key,project,summary,rank,created,updated) VALUES('EXISTING-1',1,'Existing issue',1,'','');`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	upgraded, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer upgraded.Close()
	var projects, issues, tables int
	err = upgraded.QueryRow(`SELECT (SELECT count(*) FROM projects WHERE key='EXISTING'),
		(SELECT count(*) FROM issues WHERE key='EXISTING-1'),
		(SELECT count(*) FROM sqlite_schema WHERE name IN ('project_monitoring','issue_monitoring_archive','project_documents'))`).
		Scan(&projects, &issues, &tables)
	if err != nil || projects != 1 || issues != 1 || tables != 3 {
		t.Fatalf("upgrade gave %d projects, %d issues, %d activity tables (%v)", projects, issues, tables, err)
	}
}
