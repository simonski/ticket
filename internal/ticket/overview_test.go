package ticket

import "testing"

func TestProjectOverviewVisibilityCountsAndActivity(t *testing.T) {
	f := testServer(t)
	f.user("admin")
	f.req("admin", "PUT", "/ticket/admin/registration", object{"mode": "automatic"}, 204)
	member := f.user("member")
	const overview = "/ticket/projects/overview"
	f.req("", "GET", overview, nil, 401)
	for _, key := range []string{"VISIBLE", "PRIVATE", "EMPTY", "IMPORT"} {
		f.req("admin", "POST", platform+"/project", object{"key": key, "name": key, "private": key == "PRIVATE" || key == "EMPTY"}, 201)
	}
	_, err := f.db.Exec(`INSERT INTO issues(key,project,summary,status,rank,created,updated,extra)
		SELECT key||'-1',id,key||' summary',2,1,'2000-01-01T01:00:00Z','2000-01-02T01:00:00Z','{}'
		FROM projects WHERE key='VISIBLE';
		INSERT INTO issues(key,project,summary,status,rank,created,updated,extra)
		SELECT key||'-1',id,key||' summary',3,1,'2000-02-01T01:00:00.000+0200','2000-02-01T01:00:00.000+0200','{}'
		FROM projects WHERE key='PRIVATE';
		INSERT INTO issues(key,project,summary,status,rank,created,updated,extra)
		SELECT key||'-1',id,key||' summary',1,1,'2000-03-01T01:00:00Z','2000-03-01T01:00:00Z','{"backlogSource":{}}'
		FROM projects WHERE key='IMPORT'`)
	if err != nil {
		t.Fatal(err)
	}
	keys := func(alias string, expected ...string) []any {
		t.Helper()
		rows := f.req(alias, "GET", overview, nil, 200)["values"].([]any)
		if len(rows) != len(expected) {
			t.Fatalf("%s sees %d projects, want %d", alias, len(rows), len(expected))
		}
		for n, value := range rows {
			if got := value.(map[string]any)["project"].(map[string]any)["key"]; got != expected[n] {
				t.Fatalf("%s sees project %v at index %d, want %s", alias, got, n, expected[n])
			}
		}
		return rows
	}
	rows := keys("admin", "PRIVATE", "VISIBLE", "EMPTY", "IMPORT")
	if date := rows[0].(map[string]any)["latestActivity"].(map[string]any)["updated"]; date != "2000-01-31T23:00:00.000Z" {
		t.Fatalf("Cloud activity timestamp = %v", date)
	}
	rows = keys("member", "VISIBLE", "IMPORT")
	visible := rows[0].(map[string]any)
	if visible["todo"] != float64(0) || visible["inProgress"] != float64(1) || visible["done"] != float64(0) ||
		visible["latestActivity"].(map[string]any)["key"] != "VISIBLE-1" {
		t.Fatal(visible)
	}
	imported := rows[1].(map[string]any)
	if imported["todo"] != float64(1) || imported["latestActivity"] != nil {
		t.Fatal(imported)
	}
	f.req("admin", "PUT", "/ticket/project/PRIVATE/members/"+member, object{"role": "viewer"}, 204)
	keys("member", "PRIVATE", "VISIBLE", "IMPORT")
	f.req("admin", "POST", platform+"/issue/IMPORT-1/comment", object{"body": "Work resumed"}, 201)
	keys("member", "IMPORT", "PRIVATE", "VISIBLE")
}

func TestActivityChartAndArchive(t *testing.T) {
	f := testServer(t)
	f.user("admin")
	f.req("admin", "PUT", "/ticket/admin/registration", object{"mode": "automatic"}, 204)
	viewer := f.user("viewer")
	f.req("admin", "POST", platform+"/project", object{"key": "REPORT", "name": "Report"}, 201)
	f.req("admin", "POST", platform+"/project", object{"key": "HIDDEN", "name": "Hidden"}, 201)
	f.req("admin", "PUT", "/ticket/project/REPORT/members/"+viewer, object{"role": "viewer"}, 204)
	for _, key := range []string{"REPORT", "HIDDEN"} {
		f.req("admin", "POST", platform+"/issue", object{"fields": object{"project": object{"key": key}, "summary": key + " work"}}, 201)
	}
	const settings = "/ticket/project/REPORT/activity-settings"
	const overview = "/ticket/projects/overview"
	const issue = platform + "/issue/REPORT-1"
	f.req("viewer", "PUT", settings, object{"archived": true}, 403)
	f.req("viewer", "PUT", issue, object{"fields": object{"workReport": object{"status": "blocked"}}}, 403)
	f.req("admin", "PUT", issue, object{"fields": object{"workReport": object{"progress": 101}}}, 400)
	f.req("admin", "PUT", issue, object{"fields": object{"workReport": object{"status": "blocked", "progress": 25, "blocker": "Waiting"}}}, 204)
	fields := f.req("viewer", "GET", issue, nil, 200)["fields"].(map[string]any)
	if fields["workReport"].(map[string]any)["progress"] != float64(25) || fields["status"].(map[string]any)["name"] != "In Progress" {
		t.Fatal(fields)
	}
	f.req("viewer", "GET", overview+"?chart=unknown", nil, 400)
	for _, mode := range []string{"activity", "burndown"} {
		data := f.req("viewer", "GET", overview+"?chart="+mode+"&range=3h", nil, 200)
		values := data["chart"].(map[string]any)["values"].(map[string]any)
		buckets := values["REPORT"].([]any)
		if len(values) != 1 || len(buckets) != 12 || buckets[len(buckets)-1].([]any)[1] != float64(1) {
			t.Fatal(mode, values)
		}
	}
	f.req("admin", "PUT", settings, object{"status": "blocked", "archived": true}, 204)
	entry := f.req("viewer", "GET", overview, nil, 200)["values"].([]any)[0].(map[string]any)
	if entry["inProgress"] != float64(0) || entry["latestActivity"] != nil {
		t.Fatal(entry)
	}
	if issues := f.req("viewer", "GET", settings, nil, 200)["archivedIssues"].([]any); len(issues) != 1 {
		t.Fatal(issues)
	}
	f.req("admin", "PUT", settings, object{"issue": "HIDDEN-1", "archived": true}, 404)
	f.req("admin", "PUT", settings, object{"issue": "REPORT-1", "archived": false}, 204)
	f.req("admin", "POST", issue+"/transitions", object{"transition": object{"id": "3"}}, 204)
	fields = f.req("viewer", "GET", issue, nil, 200)["fields"].(map[string]any)
	if report := fields["workReport"].(map[string]any); report["status"] != nil || report["blocker"] != nil || report["progress"] != float64(25) {
		t.Fatal(report)
	}
	f.req("admin", "PUT", settings, object{"archived": true, "color": "violet"}, 204)
	data := f.req("viewer", "GET", overview+"?chart=activity", nil, 200)
	if len(data["values"].([]any)) != 0 || len(data["chart"].(map[string]any)["values"].(map[string]any)) != 0 {
		t.Fatal(data)
	}
	entry = f.req("viewer", "GET", overview+"?archived=true", nil, 200)["values"].([]any)[0].(map[string]any)
	if entry["color"] != "violet" || entry["done"] != float64(1) {
		t.Fatal(entry)
	}
}

func TestProjectDocumentsFollowProjectAccess(t *testing.T) {
	f := testServer(t)
	f.user("admin")
	f.req("admin", "PUT", "/ticket/admin/registration", object{"mode": "automatic"}, 204)
	viewer := f.user("viewer")
	f.req("admin", "POST", platform+"/project", object{"key": "DOCS", "name": "Docs", "private": true}, 201)
	const path = "/ticket/project/DOCS/documents/"
	f.req("admin", "PUT", path+"SPEC.md", object{"body": "# Project spec"}, 204)
	f.req("viewer", "GET", path+"SPEC.md", nil, 404)
	f.req("admin", "PUT", "/ticket/project/DOCS/members/"+viewer, object{"role": "viewer"}, 204)
	doc := f.req("viewer", "GET", path+"specification.md", nil, 200)
	if doc["html"] != "<h1>Project spec</h1>\n" || doc["body"] != "# Project spec" {
		t.Fatal(doc)
	}
	f.req("viewer", "PUT", path+"SPEC.md", object{"body": "Updated"}, 403)
	f.req("viewer", "GET", path+"README.md", nil, 404)
}
