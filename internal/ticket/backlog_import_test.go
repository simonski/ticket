package ticket

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

func TestBacklogCLIExport(t *testing.T) {
	origin := "https://backlog.example.ts.net"
	var calls []string
	export, err := exportBacklog(origin+"/", func(source string, args ...string) ([]byte, error) {
		if source != origin {
			t.Fatal(source)
		}
		command := strings.Join(args, " ")
		calls = append(calls, command)
		switch command {
		case "project ls -json":
			return []byte(`[{"id":8,"name":"Ticket"},{"id":13,"name":"Empty","archived":true}]`), nil
		case "ls -project 8 -json":
			return []byte(`[{"id":"sign-in","project_id":8,"title":"Sign-in","status":"blocked","progress":40,"blocker":"Waiting for credentials"}]`), nil
		case "ls -project 13 -json":
			return []byte(`[]`), nil
		default:
			t.Fatalf("unexpected Backlog call %s", command)
			return nil, nil
		}
	})
	if err != nil || len(calls) != 3 || export.Projects[0].Tickets[0].Blocker != "Waiting for credentials" || export.Projects[1].Tickets == nil {
		t.Fatalf("%+v %v %v", export, calls, err)
	}
}

func TestBacklogImportComparison(t *testing.T) {
	f := testServer(t)
	f.user("admin")
	ctx := context.Background()
	progress := 40
	export := BacklogExport{Source: "https://backlog.example.ts.net", Projects: []BacklogProject{
		{ID: 8, Name: "Ticket", Tickets: []BacklogTask{
			{ID: "one", ProjectID: 8, Title: "One", Status: "todo"},
			{ID: "two", ProjectID: 8, Title: "Two", Status: "doing"},
			{ID: "three", ProjectID: 8, Title: "Three", Status: "blocked", Progress: &progress, Blocker: "Waiting for credentials"},
			{ID: "four", ProjectID: 8, Title: "Four", Status: "done", Archived: true},
			{ID: "five", ProjectID: 8, Title: "Five", Status: "doing", Omitted: true},
		}},
		{ID: 9, Name: "Archive", Archived: true, Tickets: []BacklogTask{{ID: "one", ProjectID: 9, Title: "Different scope", Status: "todo"}}},
		{ID: 13, Name: "Empty", Tickets: []BacklogTask{}},
	}}
	preview, err := ImportBacklog(ctx, f.db, export, true)
	if err != nil || !preview.DryRun || preview.Issues != 6 || preview.Projects != 3 {
		t.Fatalf("%+v %v", preview, err)
	}
	f.req("admin", "GET", platform+"/project/BL8", nil, 404)
	report, err := ImportBacklog(ctx, f.db, export, false)
	if err != nil {
		t.Fatal(err)
	}
	compared := report.ProjectsCompared[0]
	if compared.Backlog["blocked"] != 1 || compared.Backlog["rejected"] != 1 || compared.TicketVerified["Done"] != 2 ||
		compared.TicketVerified["In Progress"] != 2 || compared.ArchivedTickets != 1 || compared.TailnetVisible != 4 ||
		!reflect.DeepEqual(compared.TicketMapped, compared.TicketVerified) {
		t.Fatalf("%+v", compared)
	}
	project := f.req("admin", "GET", platform+"/project/BL8", nil, 200)
	if project["private"] != true {
		t.Fatal(project)
	}
	issue := f.req("admin", "GET", platform+"/issue/BL8-3", nil, 200)
	source := issue["fields"].(map[string]any)["backlogSource"].(map[string]any)
	if source["taskId"] != "three" || source["progress"] != float64(40) || source["blocker"] != "Waiting for credentials" {
		t.Fatal(source)
	}
	board := first(t, f.req("admin", "GET", agile+"/board?projectKeyOrId=BL8&type=kanban", nil, 200)["values"])
	boardIssues := f.req("admin", "GET", agile+"/board/"+id(int64(board["id"].(float64)))+"/issue", nil, 200)
	if boardIssues["total"] != float64(4) {
		t.Fatal("archived ticket was included on the board", boardIssues["total"])
	}
	f.req("admin", "GET", platform+"/issue/BL8-4", nil, 200)
	repeat, err := ImportBacklog(ctx, f.db, export, false)
	if err != nil || !repeat.AlreadyImported || repeat.ProjectsCompared[0].TicketVerified["Done"] != 2 {
		t.Fatalf("%+v %v", repeat, err)
	}
}
