package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/simonski/ticket/internal/ticket"
)

type workspaceLoopback struct{ handler http.Handler }

func (l workspaceLoopback) RoundTrip(r *http.Request) (*http.Response, error) {
	recorder := httptest.NewRecorder()
	l.handler.ServeHTTP(recorder, r)
	return recorder.Result(), nil
}

func TestRunWorkspaceClientWorkflow(t *testing.T) {
	db, err := ticket.Open(filepath.Join(t.TempDir(), "ticket-workspace.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("INSERT INTO accounts(id,email,name,state,admin) VALUES('administrator','admin@example.test','Admin','active',1)"); err != nil {
		t.Fatal(err)
	}
	const token = "ticket-test-client-token"
	sum := sha256.Sum256([]byte(token))
	if _, err = db.Exec("INSERT INTO credentials VALUES(?,?,'api','test',?)",
		base64.RawURLEncoding.EncodeToString(sum[:]), "administrator", time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	server, err := ticket.New(db, ticket.Config{BaseURL: "https://ticket.test"})
	if err != nil {
		t.Fatal(err)
	}
	transport := http.DefaultTransport
	http.DefaultTransport = workspaceLoopback{handler: server}
	t.Cleanup(func() { http.DefaultTransport = transport })
	t.Setenv("TICKET_URL", "https://ticket.test")
	t.Setenv("TICKET_TOKEN", token)
	commands := [][]string{
		{"workspace", "request", "POST", "/rest/api/3/project", `{"key":"CLI","name":"Command line"}`},
		{"workspace", "create", "CLI", "Created from the CLI"},
		{"workspace", "issue", "CLI-1"},
		{"workspace", "comment", "CLI-1", "A comment from the CLI"},
		{"workspace", "transition", "CLI-1", "2"},
		{"workspace", "search", `project = CLI AND status = "In Progress"`},
	}
	out := captureStdout(t, func() {
		for _, args := range commands {
			if err := run(args); err != nil {
				t.Fatalf("%s: %v", strings.Join(args, " "), err)
			}
		}
	})
	for _, value := range []string{"CLI-1", "Created from the CLI", "A comment from the CLI", "In Progress"} {
		if !strings.Contains(out, value) {
			t.Errorf("CLI output missing %q", value)
		}
	}
}

func TestWorkspaceImportCommandDetectsProvider(t *testing.T) {
	transport := http.DefaultTransport
	http.DefaultTransport = workspaceLoopback{handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host != "api.github.com" || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Fatal("expected GitHub authentication")
		}
		var body string
		switch r.URL.Path {
		case "/repos/team/repo":
			body = `{"id":1,"name":"Repo"}`
		case "/repos/team/repo/issues":
			body = `[{"id":8,"number":1,"title":"Imported issue","state":"open"}]`
		default:
			t.Fatalf("unexpected source path %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(body))
	})}
	t.Cleanup(func() { http.DefaultTransport = transport })
	t.Setenv("TICKET_GITHUB_TOKEN", "fixture")
	database := filepath.Join(t.TempDir(), "workspace.db")
	output := captureStdout(t, func() {
		if err := run([]string{"workspace", "import", "--source", "https://github.com/team/repo", "--db", database, "--dry-run"}); err != nil {
			t.Fatal(err)
		}
	})
	var report ticket.ImportReport
	if err := json.Unmarshal([]byte(output), &report); err != nil || !report.DryRun || report.Issues != 1 {
		t.Fatalf("import report %s: %v", output, err)
	}
}
