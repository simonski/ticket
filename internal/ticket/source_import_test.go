package ticket

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestIdentifyImportSource(t *testing.T) {
	for _, tc := range []struct {
		url, override, key, provider, project string
	}{
		{"https://example.atlassian.net", "", "demo", "jira", "DEMO"},
		{"https://example.atlassian.net/jira/software/projects/DEMO/boards/1", "", "", "jira", "DEMO"},
		{"https://github.com/Org/Repo/issues/3", "", "", "github", "org/repo"},
		{"https://gitlab.com/group/sub/repo", "", "", "gitlab", "group/sub/repo"},
		{"https://gitlab.example.test/group/repo/-/issues", "", "", "gitlab", "group/repo"},
		{"https://gitlab.example.test/group/repo", "", "", "gitlab", "group/repo"},
		{"https://code.example.test/group/repo", "gitlab", "", "gitlab", "group/repo"},
	} {
		_, provider, project, err := identifyImportSource(SourceImport{URL: tc.url, Type: tc.override, Project: tc.key})
		if err != nil || provider != tc.provider || project != tc.project {
			t.Errorf("%s: got %q %q %v", tc.url, provider, project, err)
		}
	}
	for _, input := range []SourceImport{
		{URL: "http://github.com/org/repo"},
		{URL: "https://github.com/org"},
		{URL: "https://github.com/org/repo", Type: "gitlab"},
		{URL: "https://example.atlassian.net/browse/DEMO-1", Project: "OTHER"},
		{URL: "https://unknown.example.test/org/repo"},
	} {
		if _, _, _, err := identifyImportSource(input); err == nil {
			t.Errorf("accepted invalid source %+v", input)
		}
	}
}

func TestImportRepositoryIssues(t *testing.T) {
	for _, tc := range []struct {
		provider, source, api, notePath, issues, next, notes string
	}{
		{
			"github", "https://github.com/org/repo/issues", "https://api.github.com/repos/org/repo", "comments",
			`[{"id":101,"number":7,"title":"Done ticket","body":"Description","state":"closed","comments":1,"labels":[{"name":"bug"}],"user":{"id":1,"login":"reporter"},"assignee":{"id":2,"login":"owner"}},{"id":102,"number":9,"pull_request":{}}]`,
			`[{"id":103,"number":8,"title":"Another issue","state":"open"}]`,
			`[{"id":31,"body":"Visible comment","created_at":"2026-01-01T00:00:00Z","user":{"id":1,"login":"reporter"}}]`,
		},
		{
			"gitlab", "https://gitlab.com/group/sub/repo/-/issues", "https://gitlab.com/api/v4/projects/group%2Fsub%2Frepo", "notes",
			`[{"id":101,"iid":7,"title":"Done ticket","description":"Description","state":"closed","user_notes_count":2,"labels":["bug"],"author":{"id":1,"username":"reporter"},"assignees":[{"id":2,"username":"owner"}]},{"id":102,"iid":9,"confidential":true}]`,
			`[{"id":103,"iid":8,"title":"Another issue","state":"opened"}]`,
			`[{"id":31,"body":"Visible comment","created_at":"2026-01-01T00:00:00Z","author":{"id":1,"username":"reporter"}},{"id":32,"body":"Restricted comment","internal":true}]`,
		},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			f := testServer(t)
			f.user("admin")
			original := http.DefaultTransport
			t.Cleanup(func() { http.DefaultTransport = original })
			http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				wantToken := "github-token"
				if tc.provider == "gitlab" {
					wantToken = "gitlab-token"
				}
				if req.Header.Get("Authorization") != "Bearer "+wantToken {
					t.Fatal("incorrect provider credentials")
				}
				path := req.URL.Scheme + "://" + req.URL.Host + req.URL.EscapedPath()
				header := make(http.Header)
				var body string
				switch path {
				case tc.api:
					body = `{"id":200,"name":"Repository"}`
				case tc.api + "/issues":
					if req.URL.Query().Get("page") == "1" {
						body = tc.issues
						header.Set("Link", `<https://unrelated.example.test/page>; rel="next"`)
					} else if req.URL.Query().Get("page") == "2" {
						body = tc.next
					}
				case tc.api + "/issues/7/" + tc.notePath:
					body = tc.notes
				}
				if body == "" {
					t.Fatalf("unexpected request %s", req.URL)
				}
				return &http.Response{StatusCode: 200, Header: header, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			options := SourceImport{URL: tc.source, GitHubToken: "github-token", GitLabToken: "gitlab-token"}
			report, err := ImportSource(t.Context(), f.db, options, true)
			if err != nil || report.Issues != 2 || report.Comments != 1 || report.Accounts != 2 || !report.DryRun {
				t.Fatalf("preview: %+v %v", report, err)
			}
			f.req("admin", "GET", platform+"/project/REPO", nil, 404)
			report, err = ImportSource(t.Context(), f.db, options, false)
			if err != nil || report.Issues != 2 {
				t.Fatalf("import: %+v %v", report, err)
			}
			project := f.req("admin", "GET", platform+"/project/REPO", nil, 200)
			if project["private"] != true {
				t.Fatal("imported project must be private")
			}
			issue := f.req("admin", "GET", platform+"/issue/REPO-7", nil, 200)
			fields := issue["fields"].(map[string]any)
			if fields["status"].(map[string]any)["name"] != "Done" || fields["labels"].([]any)[0] != "bug" {
				t.Fatal(fields)
			}
			f.req("admin", "GET", platform+"/issue/REPO-9", nil, 404)
			comments := f.req("admin", "GET", platform+"/issue/REPO-7/comment", nil, 200)
			if comments["total"] != float64(1) || !strings.Contains(jsonText(comments), "Visible comment") {
				t.Fatal(comments)
			}
			report, err = ImportSource(t.Context(), f.db, SourceImport{URL: tc.source}, false)
			if err != nil || !report.AlreadyImported {
				t.Fatalf("repeat: %+v %v", report, err)
			}
			added := f.req("admin", "POST", platform+"/issue", object{"fields": object{"project": object{"key": "REPO"}, "summary": "New issue"}}, 201)
			if added["key"] != "REPO-10" {
				t.Fatal(added)
			}
		})
	}
}
