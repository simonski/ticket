package ticket

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

type recordedRoutes struct {
	patterns map[string]bool
	*http.ServeMux
}

func (m *recordedRoutes) HandleFunc(pattern string, fn func(http.ResponseWriter, *http.Request)) {
	m.Handle(pattern, http.HandlerFunc(fn))
}

func (m *recordedRoutes) Handle(pattern string, handler http.Handler) {
	m.patterns[pattern] = true
	m.ServeMux.Handle(pattern, handler)
}

type contractOperation struct {
	ID         string        `json:"operationId"`
	Request    *contractBody `json:"requestBody"`
	Responses  map[string]contractBody
	Parameters []struct {
		Name, In string
		Required bool
		Schema   map[string]any
	}
}

type contractBody struct {
	Required bool
	Content  map[string]struct{ Schema map[string]any }
	Headers  map[string]struct{ Required bool }
}

type apiContract struct {
	t          *testing.T
	operations map[string]contractOperation
	compiler   *jsonschema.Compiler
}

const contractURL = "https://ticket.test/openapi.json"

func loadAPIContract(t *testing.T) apiContract {
	t.Helper()
	data, err := embedded.ReadFile("openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		OpenAPI string
		Paths   map[string]map[string]contractOperation
	}
	if err := json.Unmarshal(data, &spec); err != nil {
		t.Fatal(err)
	}
	if spec.OpenAPI != "3.1.0" || len(spec.Paths) == 0 {
		t.Fatal("missing OpenAPI 3.1 routes")
	}
	var document any
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	compiler := jsonschema.NewCompiler()
	compiler.AssertFormat()
	if err := compiler.AddResource(contractURL, document); err != nil {
		t.Fatal(err)
	}
	operations := map[string]contractOperation{}
	ids := map[string]bool{}
	for path, methods := range spec.Paths {
		for method, op := range methods {
			pattern := strings.ToUpper(method) + " " + path
			if op.ID == "" || ids[op.ID] || len(op.Responses) == 0 {
				t.Fatalf("invalid operation %s", pattern)
			}
			operations[pattern] = op
			ids[op.ID] = true
		}
	}
	return apiContract{t, operations, compiler}
}

func (c apiContract) schema(pattern, suffix string, data []byte) {
	c.t.Helper()
	method, path, _ := strings.Cut(pattern, " ")
	fragment := "/paths/" + strings.ReplaceAll(strings.ReplaceAll(path, "~", "~0"), "/", "~1") + "/" + strings.ToLower(method) + suffix
	schema, err := c.compiler.Compile(contractURL + "#" + fragment)
	if err != nil {
		c.t.Fatalf("%s: %v", fragment, err)
	}
	var value any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		c.t.Fatalf("%s: invalid JSON: %v", fragment, err)
	}
	if err := schema.Validate(value); err != nil {
		c.t.Fatalf("%s: %v", fragment, err)
	}
}

func (c apiContract) check(pattern string, r *http.Request, w *httptest.ResponseRecorder, body []byte) {
	c.t.Helper()
	op, ok := c.operations[pattern]
	if !ok {
		c.t.Fatalf("contract is missing %q", pattern)
	}
	// Validate inputs for supported cases. Error fixtures deliberately violate the contract.
	if w.Code < 400 {
		for index, p := range op.Parameters {
			var values []string
			switch p.In {
			case "path":
				values = []string{r.PathValue(p.Name)}
			case "query":
				values = r.URL.Query()[p.Name]
			case "header":
				values = r.Header.Values(p.Name)
			}
			if p.Required && (len(values) == 0 || values[0] == "") {
				c.t.Fatalf("%s: missing %s %s", pattern, p.In, p.Name)
			}
			if len(values) == 0 {
				continue
			}
			var value any = values[0]
			switch p.Schema["type"] {
			case "integer":
				n, err := strconv.Atoi(values[0])
				if err != nil {
					c.t.Fatalf("%s: %s: %v", pattern, p.Name, err)
				}
				value = n
			case "boolean":
				value = values[0] == "true"
			}
			data, err := json.Marshal(value)
			if err != nil {
				c.t.Fatal(err)
			}
			c.schema(pattern, "/parameters/"+strconv.Itoa(index)+"/schema", data)
		}
		if len(body) > 0 {
			if op.Request == nil {
				c.t.Fatalf("%s: request body is undocumented", pattern)
			}
			c.schema(pattern, "/requestBody/content/application~1json/schema", body)
		} else if op.Request != nil && op.Request.Required {
			c.t.Fatalf("%s: required body missing", pattern)
		}
	}
	status := strconv.Itoa(w.Code)
	res, ok := op.Responses[status]
	if !ok && w.Code >= 400 {
		status = "default"
		res, ok = op.Responses[status]
	}
	if !ok {
		c.t.Fatalf("%s: undocumented response %d", pattern, w.Code)
	}
	for name, h := range res.Headers {
		if h.Required && w.Header().Get(name) == "" {
			c.t.Fatalf("%s: required response header %s missing", pattern, name)
		}
	}
	if len(res.Content) == 0 {
		if w.Body.Len() != 0 {
			c.t.Fatalf("%s: undocumented response body", pattern)
		}
		return
	}
	kind, _, err := mime.ParseMediaType(w.Header().Get("Content-Type"))
	if err != nil {
		c.t.Fatalf("%s: invalid Content-Type: %v", pattern, err)
	}
	if _, ok := res.Content[kind]; !ok {
		c.t.Fatalf("%s: undocumented media type %s", pattern, kind)
	}
	if kind == "application/json" {
		c.schema(pattern, "/responses/"+status+"/content/application~1json/schema", w.Body.Bytes())
	}
}

func TestOpenAPIRouteInventory(t *testing.T) {
	c := loadAPIContract(t)
	mux := &recordedRoutes{patterns: map[string]bool{}, ServeMux: http.NewServeMux()}
	server := &Server{mux: mux}
	server.routes()
	for pattern := range c.operations {
		if !mux.patterns[pattern] {
			t.Errorf("API operation has no registered handler: %s", pattern)
		}
	}
	for pattern := range mux.patterns {
		if pattern == "GET /{$}" || pattern == "GET /assets/" {
			continue // Static browser application.
		}
		if _, ok := c.operations[pattern]; !ok {
			t.Errorf("registered API operation is undocumented: %s", pattern)
		}
	}
}

func TestOpenAPIHTTPContract(t *testing.T) {
	c := loadAPIContract(t)
	f := testServer(t)
	admin := f.user("admin")
	f.req("admin", "PUT", "/ticket/admin/registration", object{"mode": "automatic", "usernameEnabled": true}, 204)
	member := f.user("member")
	if err := SetAdminPassword(t.Context(), f.db, "fixture-admin-password"); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	var browser *http.Cookie
	call := func(who, method, path string, body any, expected int) *httptest.ResponseRecorder {
		t.Helper()
		var data []byte
		if body != nil {
			data, _ = json.Marshal(body)
		}
		req := httptest.NewRequest(method, path, bytes.NewReader(data))
		req.Header.Set("Origin", f.s.config.BaseURL)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if who == "browser" && browser != nil {
			req.AddCookie(browser)
		} else if who != "" {
			req.Header.Set("Authorization", "Bearer "+f.tokens[who])
		}
		w := httptest.NewRecorder()
		f.s.ServeHTTP(w, req)
		if w.Code != expected {
			t.Fatalf("%s %s: expected %d, got %d: %s", method, path, expected, w.Code, w.Body.String())
		}
		c.check(req.Pattern, req, w, data)
		if w.Code < 400 {
			seen[req.Pattern] = true
		}
		return w
	}
	get := func(path string) { call("admin", "GET", path, nil, 200) }
	put := func(path string, body object) { call("admin", "PUT", path, body, 204) }
	post := func(path string, body any) object {
		var result object
		if err := json.Unmarshal(call("admin", "POST", path, body, 201).Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	call("", "GET", "/healthz", nil, 200)
	call("", "GET", "/openapi.json", nil, 200)
	call("", "GET", "/auth/status", nil, 200)
	call("", "POST", "/auth/register", object{"username": "contract-user", "password": "fixture-user-password"}, 201)
	w := call("", "POST", "/auth/password", object{"username": "admin", "password": "fixture-admin-password"}, 204)
	browser = w.Result().Cookies()[0]
	call("browser", "POST", "/ticket/tokens", object{"name": "contract-token"}, 201)
	get("/ticket/tokens")
	call("browser", "POST", "/auth/password/change", object{"currentPassword": "fixture-admin-password", "newPassword": "different-fixture-password"}, 204)
	call("browser", "POST", "/auth/logout", nil, 204)
	call("admin", "DELETE", "/ticket/tokens/contract-token", nil, 204)
	get("/ticket/admin/google")
	put("/ticket/admin/google", object{"enabled": false})
	get("/ticket/admin/registration")
	put("/ticket/admin/registration", object{"mode": "manual"})
	put("/ticket/admin/accounts/"+member, object{"state": "active"})
	get(platform + "/myself")
	get(platform + "/user/search?query=adm&maxResults=10")
	if _, err := f.db.Exec("INSERT INTO accounts(id,email,name,state) VALUES('import-contract','fixture@example.test','Imported fixture','imported')"); err != nil {
		t.Fatal(err)
	}
	get("/ticket/admin/imported-accounts?startAt=0&maxResults=1")
	put("/ticket/admin/imported-accounts/import-contract", object{"accountId": admin, "restoreMemberships": true})

	post(platform+"/project", object{"key": "API", "name": "Contract"})
	get(platform + "/project?query=contract")
	get(platform + "/project/search?startAt=0&maxResults=1")
	get(platform + "/project/API")
	put("/ticket/project/API/members/"+member, object{"role": "member"})
	for _, path := range []string{"/project/API/statuses", "/issuetype", "/priority", "/status", "/field", "/issue/createmeta/API/issuetypes", "/issue/createmeta/API/issuetypes/1"} {
		get(platform + path)
	}
	issue := post(platform+"/issue", object{"fields": object{"project": object{"key": "API"}, "summary": "Contract issue", "description": "Description"}, "update": object{"labels": []object{{"set": []string{"test"}}}}})
	key := issue["key"].(string)
	root := platform + "/issue/" + key
	get(root + "/editmeta")
	put(root+"/assignee", object{"accountId": member})
	put(root, object{"fields": object{"priority": object{"name": "High"}, "workReport": object{"status": "blocked", "progress": 40, "blocker": "Waiting"}}})
	get(root + "/transitions")
	call("admin", "POST", root+"/transitions", object{"transition": object{"id": "3"}}, 204)
	post(root+"/comment", object{"body": "Test comment"})
	get(root + "/comment?startAt=0&maxResults=20")
	get(root + "/changelog")
	if _, err := f.db.Exec("INSERT INTO attachments(id,issue,filename,mime,data) VALUES(42,?,'test.txt','text/plain',X'41')", issue["id"]); err != nil {
		t.Fatal(err)
	}
	get(platform + "/attachment/content/42")
	get(root + "?expand=changelog")
	get(root + "?fields=summary,assignee")
	get(platform + "/search?jql=project%3DAPI")
	get(platform + "/search/jql?jql=project%3DAPI")
	call("admin", "POST", platform+"/search", object{"jql": "project = API", "fields": []string{"summary"}}, 200)
	call("admin", "POST", platform+"/search/jql", object{"jql": "project = API", "maxResults": 1}, 200)

	created := post(agile+"/board", object{"name": "Alternate", "type": "scrum", "location": object{"projectKeyOrId": "API"}})
	board := agile + "/board/" + strconv.FormatInt(int64(created["id"].(float64)), 10)
	get(agile + "/board?projectKeyOrId=API&type=scrum&name=alternate")
	get(board)
	get(board + "/configuration")
	get(board + "/issue?includeTotal=false")
	get(board + "/backlog?includeTotal=true")
	sprint := post(agile+"/sprint", object{"name": "Sprint", "goal": "Ship", "originBoardId": created["id"]})
	sprintPath := agile + "/sprint/" + strconv.FormatInt(int64(sprint["id"].(float64)), 10)
	get(board + "/sprint?state=future,active")
	get(sprintPath)
	call("admin", "POST", sprintPath, object{"goal": "New goal"}, 200)
	call("admin", "PUT", sprintPath, object{"state": "active"}, 200)
	call("admin", "POST", sprintPath+"/issue", object{"issues": []string{key}}, 204)
	get(sprintPath + "/issue")
	call("admin", "POST", agile+"/backlog/issue", object{"issues": []string{key}}, 204)
	put(agile+"/issue/rank", object{"issues": []string{key}})
	filter := post(platform+"/filter", object{"name": "Contract filter", "jql": "project = API", "shared": true})
	filterPath := platform + "/filter/" + filter["id"].(string)
	get(platform + "/filter/search")
	get(filterPath)
	call("admin", "PUT", filterPath, object{"name": "Renamed filter"}, 200)
	dashboard := post(platform+"/dashboard", object{"name": "Dashboard", "filterId": filter["id"], "shared": true})
	dashKey := dashboard["id"].(string)
	dashPath := platform + "/dashboard/" + dashKey
	get(platform + "/dashboard")
	get(dashPath)
	call("admin", "PUT", dashPath, object{"name": "Renamed dashboard"}, 200)
	get("/ticket/dashboard/" + dashKey + "/data")
	call("admin", "DELETE", dashPath, nil, 204)
	call("admin", "DELETE", filterPath, nil, 204)

	put("/ticket/project/API/activity-settings", object{"color": "green", "archived": false})
	put("/ticket/project/API/activity-settings", object{"issue": key, "archived": true})
	get("/ticket/project/API/activity-settings")
	put("/ticket/project/API/documents/README.md", object{"body": "# Contract"})
	get("/ticket/project/API/documents/README.md")
	put("/ticket/project/API/repository", object{"remote": "git@github.com:example/api.git"})
	get("/ticket/projects/by-repository?remote=https%3A%2F%2Fgithub.com%2Fexample%2Fapi.git")
	tasks := "/ticket/project/API/tasks"
	call("admin", "PUT", tasks, []object{{"id": "contract-task", "title": "Task"}}, 200)
	get(tasks + "?id=contract-task")
	get("/ticket/projects/overview?chart=activity&range=3h")
	get("/ticket/projects/overview?chart=burndown")
	get("/ticket/projects/overview?archived=true")
	call("admin", "DELETE", root, nil, 204)
	call("", "GET", platform+"/myself", nil, 401)
	call("admin", "GET", root, nil, 404)
	call("admin", "POST", platform+"/issue", json.RawMessage("null"), 400)
	call("admin", "PUT", "/ticket/admin/google", json.RawMessage("null"), 400)
	call("admin", "PUT", tasks, json.RawMessage("null"), 400)
	for pattern := range c.operations {
		if pattern == "GET /auth/google" || pattern == "GET /auth/google/callback" {
			continue // Successful OAuth redirects are exercised with the provider fixture.
		}
		if !seen[pattern] {
			t.Errorf("no successful contract request for %s", pattern)
		}
	}
}

func TestOpenAPICredentialLifecycle(t *testing.T) {
	c := loadAPIContract(t)
	f := testServer(t)
	admin := f.user("admin")
	f.user("member")
	credential := func(kind, name string, ttl time.Duration) string {
		t.Helper()
		value, err := f.s.addCredential(t.Context(), admin, kind, name, ttl)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	const myself = "/rest/api/3/myself"
	const tokens = "/ticket/tokens"
	const revoked = tokens + "/release-test"
	const logout = "/auth/logout"
	origin := f.s.config.BaseURL
	session := credential("session", "browser", time.Hour)
	apiToken := credential("api", "release-test", time.Hour)
	expiredSession := credential("session", "expired-browser", -time.Minute)
	expiredToken := credential("api", "expired-api", -time.Minute)
	tests := []struct {
		name, method, path, cookie, bearer, origin string
		status                                     int
	}{
		{"valid session", "GET", myself, session, "", "", 200},
		{"valid API token", "GET", myself, "", apiToken, "", 200},
		{"expired session", "GET", myself, expiredSession, "", "", 401},
		{"expired API token", "GET", myself, "", expiredToken, "", 401},
		{"member cannot read admin settings", "GET", "/ticket/admin/google", "", f.tokens["member"], "", 403},
		{"API token cannot issue credentials", "POST", tokens, "", apiToken, "", 403},
		{"browser write requires origin", "DELETE", revoked, session, "", "", 403},
		{"browser write requires matching scheme", "DELETE", revoked, session, "", "http://tk.example.test", 403},
		{"browser write requires matching host", "DELETE", revoked, session, "", "https://other.example.test", 403},
		{"same-origin revocation", "DELETE", revoked, session, "", origin, 204},
		{"revoked API token", "GET", myself, "", apiToken, "", 401},
		{"logout requires origin", "POST", logout, session, "", "", 403},
		{"same-origin logout", "POST", logout, session, "", origin, 204},
		{"logged-out session", "GET", myself, session, "", "", 401},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, tc.path, nil)
			if tc.cookie != "" {
				r.AddCookie(&http.Cookie{Name: sessionCookie, Value: tc.cookie})
			}
			if tc.bearer != "" {
				r.Header.Set("Authorization", "Bearer "+tc.bearer)
			}
			if tc.origin != "" {
				r.Header.Set("Origin", tc.origin)
			}
			w := httptest.NewRecorder()
			f.s.ServeHTTP(w, r)
			if w.Code != tc.status {
				t.Fatalf("%s %s returned %d, want %d: %s", tc.method, tc.path, w.Code, tc.status, w.Body.String())
			}
			c.check(r.Pattern, r, w, nil)
		})
	}
}

func TestOpenAPISchemasCompile(t *testing.T) {
	c := loadAPIContract(t)
	for pattern, operation := range c.operations {
		method, path, _ := strings.Cut(pattern, " ")
		fragment := fmt.Sprintf("/paths/%s/%s", strings.ReplaceAll(path, "/", "~1"), strings.ToLower(method))
		for kind := range operation.Responses {
			for media := range operation.Responses[kind].Content {
				location := fragment + "/responses/" + kind + "/content/" + strings.ReplaceAll(media, "/", "~1") + "/schema"
				if _, err := c.compiler.Compile(contractURL + "#" + location); err != nil {
					t.Error(err)
				}
			}
		}
		if operation.Request != nil {
			if _, err := c.compiler.Compile(contractURL + "#" + fragment + "/requestBody/content/application~1json/schema"); err != nil {
				t.Error(err)
			}
		}
	}
}
