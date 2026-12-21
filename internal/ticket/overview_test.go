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
