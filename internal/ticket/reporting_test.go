package ticket

import (
	"path/filepath"
	"testing"
)

func TestReportedTasksAreStableAndSnapshotsAreAdditive(t *testing.T) {
	f := testServer(t)
	f.user("admin")
	f.req("admin", "POST", platform+"/project", object{"key": "TOOLS", "name": "Tools"}, 201)
	const path = "/ticket/project/TOOLS/tasks"
	f.req("admin", "PUT", "/ticket/project/TOOLS/repository", object{"remote": "https://github.com/Test/Tools.git"}, 204)
	projects := f.req("admin", "GET", "/ticket/projects/by-repository?remote=git%40github.com%3Atest%2Ftools", nil, 200)
	if len(projects["values"].([]any)) != 1 {
		t.Fatal(projects)
	}
	submit := []object{
		{"id": "test", "title": "Testing", "status": "doing", "progress": 20},
		{"id": "docs", "title": "Write docs"},
	}
	for range 2 {
		report := f.req("admin", "PUT", path, submit, 200)
		if got := report["values"].([]any)[0].(map[string]any)["key"]; got != "TOOLS-1" {
			t.Fatal(got)
		}
	}
	f.req("admin", "PUT", path, []object{{"id": "test", "status": "blocked", "blocker": "Waiting"}}, 200)
	data := f.req("admin", "GET", path+"?id=test", nil, 200)
	fields := data["fields"].(map[string]any)
	if got := fields["workReport"].(map[string]any); got["progress"] != float64(20) || got["blocker"] != "Waiting" {
		t.Fatal(got)
	}
	f.req("admin", "GET", path+"?id=docs", nil, 200)
	f.req("admin", "PUT", path, []object{{"id": "rollback", "title": "Roll back"}, {"id": "invalid"}}, 400)
	f.req("admin", "GET", path+"?id=rollback", nil, 404)
	f.req("admin", "PUT", path, []object{{"id": "next", "title": "Next"}}, 200)
	if got := f.req("admin", "GET", path+"?id=next", nil, 200)["key"]; got != "TOOLS-3" {
		t.Fatal(got)
	}
}

func TestBacklogReconciliationPreservesKeysAndTicketEdits(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "ticket.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	project := BacklogProject{ID: 8, Name: "Ticket", Repository: "https://github.com/example/ticket.git", Tickets: []BacklogTask{
		{ID: "old-task", ProjectID: 8, Title: "Original", Status: "todo"},
	}}
	export := BacklogExport{Source: "http://127.0.0.1:15000", Projects: []BacklogProject{project}}
	if _, err := ImportBacklog(t.Context(), db, export, false); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE issues SET summary='Changed in Ticket',updated='edited' WHERE key='BL8-1'"); err != nil {
		t.Fatal(err)
	}
	export.Projects[0].Tickets = append(project.Tickets, BacklogTask{ID: "new-task", ProjectID: 8, Title: "New", Status: "blocked", Archived: true})
	export.Documents = []BacklogDocument{{ProjectID: 8, Name: "README.md", Markdown: "# Ticket"}}
	for _, dryRun := range []bool{true, false, false} {
		report, err := ReconcileBacklog(t.Context(), db, export, dryRun)
		if err != nil || report.Tasks != 2 || report.Preserved != 1 || report.Documents != 1 {
			t.Fatalf("%+v: %v", report, err)
		}
		var tasks int
		if err := db.QueryRow("SELECT count(*) FROM reported_tasks").Scan(&tasks); err != nil ||
			(dryRun && tasks != 0) || (!dryRun && tasks != 2) {
			t.Fatalf("dryRun=%t tasks=%d: %v", dryRun, tasks, err)
		}
	}
	var key, summary string
	if err := db.QueryRow("SELECT i.key,i.summary FROM reported_tasks t JOIN issues i ON i.id=t.issue WHERE t.task='old-task'").Scan(&key, &summary); err != nil ||
		key != "BL8-1" || summary != "Changed in Ticket" {
		t.Fatalf("%s %s %v", key, summary, err)
	}
}
