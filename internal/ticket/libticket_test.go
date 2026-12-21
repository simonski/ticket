package ticket

import (
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/simonski/ticket/libticket"
)

func TestPublicGoClientAgainstTicket(t *testing.T) {
	f := testServer(t)
	admin := f.user("admin")
	f.req("admin", "POST", platform+"/project", object{"key": "SDK", "name": "SDK project"}, 201)
	f.req("admin", "PUT", "/ticket/project/SDK/repository", object{"remote": "https://github.com/example/sdk"}, 204)
	server := httptest.NewServer(f.s)
	defer server.Close()
	client, err := libticket.New(server.URL, f.tokens["admin"], nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	p, err := client.GetProject(ctx, "SDK")
	if err != nil || p.Name != "SDK project" {
		t.Fatalf("%+v: %v", p, err)
	}
	projects, err := client.ProjectsByRepository(ctx, "git@github.com:example/sdk.git")
	if err != nil || len(projects) != 1 || projects[0].Key != p.Key {
		t.Fatalf("%+v: %v", projects, err)
	}
	page, err := client.SearchProjects(ctx, "SDK", libticket.PageOptions{MaxResults: 1})
	if err != nil || !page.IsLast || page.Total != 1 || page.MaxResults != 1 {
		t.Fatalf("%+v: %v", page, err)
	}
	description := "Created from Go"
	created, err := client.CreateIssue(ctx, libticket.IssueCreate{Project: p.Key, Summary: "First issue", Description: &description})
	if err != nil || created.Key != "SDK-1" {
		t.Fatalf("%+v: %v", created, err)
	}
	priority := "High"
	if err := client.UpdateIssue(ctx, created.Key, libticket.IssueUpdate{Priority: &priority}); err != nil {
		t.Fatal(err)
	}
	if err := client.AssignIssue(ctx, created.Key, &admin); err != nil {
		t.Fatal(err)
	}
	transitions, err := client.ListTransitions(ctx, created.Key)
	if err != nil || len(transitions) != 2 || transitions[1].To.Name != "Done" {
		t.Fatalf("%+v: %v", transitions, err)
	}
	if err := client.TransitionIssue(ctx, created.Key, "3"); err != nil {
		t.Fatal(err)
	}
	issue, err := client.GetIssue(ctx, created.Key)
	if err != nil || issue.Fields.Priority == nil || issue.Fields.Status == nil ||
		issue.Fields.Priority.Name != priority || issue.Fields.Status.Name != "Done" || issue.Fields.Description == nil ||
		issue.Fields.Assignee == nil || issue.Fields.Assignee.AccountID != admin {
		t.Fatalf("%+v: %v", issue, err)
	}
	if err := client.AssignIssue(ctx, issue.Key, nil); err != nil {
		t.Fatal(err)
	}
	comment, err := client.AddComment(ctx, issue.Key, "Verified through libticket")
	if err != nil || comment.ID == "" {
		t.Fatalf("%+v: %v", comment, err)
	}
	comments, err := client.ListComments(ctx, issue.Key, libticket.PageOptions{MaxResults: 20})
	if err != nil || comments.Total != 1 || comments.Comments[0].ID != comment.ID {
		t.Fatalf("%+v: %v", comments, err)
	}
	title, percent := "Second issue", 25
	for range 2 {
		receipts, err := client.ReportTasks(ctx, p.Key, []libticket.TaskReport{
			{ID: "external/second", Title: &title, WorkReport: libticket.WorkReport{Status: libticket.WorkDoing, Progress: &percent}},
		})
		if err != nil || len(receipts) != 1 || receipts[0].Key != "SDK-2" {
			t.Fatalf("%+v: %v", receipts, err)
		}
	}
	task, err := client.GetTask(ctx, p.Key, "external/second")
	if err != nil || task.Fields.WorkReport == nil || task.Fields.WorkReport.Progress == nil || *task.Fields.WorkReport.Progress != percent {
		t.Fatalf("%+v: %v", task, err)
	}
	search := libticket.IssueSearch{JQL: "project = SDK ORDER BY key", PageOptions: libticket.PageOptions{MaxResults: 1}}
	first, err := client.SearchIssues(ctx, search)
	if err != nil || first.IsLast || first.NextPageToken == "" || len(first.Issues) != 1 {
		t.Fatalf("%+v: %v", first, err)
	}
	search.NextPageToken = first.NextPageToken
	second, err := client.SearchIssues(ctx, search)
	if err != nil || !second.IsLast || len(second.Issues) != 1 || second.Issues[0].Key == first.Issues[0].Key {
		t.Fatalf("%+v: %v", second, err)
	}

	_, err = client.WithToken("").GetProject(ctx, p.Key)
	var apiErr *libticket.APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 401 {
		t.Fatalf("unauthenticated request: %v", err)
	}
}
