package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/simonski/ticket/internal/ticket"
)

type serviceLoopback struct{ handler http.Handler }

func (l serviceLoopback) RoundTrip(r *http.Request) (*http.Response, error) {
	recorder := httptest.NewRecorder()
	l.handler.ServeHTTP(recorder, r)
	return recorder.Result(), nil
}

func TestTicketHelp(t *testing.T) {
	for _, args := range [][]string{{"help", "help"}, {"--help", "--help"}, {"help", "project"}} {
		output := captureStdout(t, func() {
			if err := run(args); err != nil {
				t.Fatal(err)
			}
		})
		if !strings.HasPrefix(output, "Usage: tk ") {
			t.Fatalf("expected help for %v, got %q", args, output)
		}
	}
}

func TestRunServiceClientWorkflow(t *testing.T) {
	db, err := ticket.Open(filepath.Join(t.TempDir(), "ticket-server.db"))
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
	http.DefaultTransport = serviceLoopback{handler: server}
	t.Cleanup(func() { http.DefaultTransport = transport })
	t.Setenv("TICKET_URL", "https://ticket.test")
	t.Setenv("TICKET_TOKEN", token)
	commands := [][]string{
		{"project", "new", "CLI", "Command line"},
		{"project", "ls"},
		{"create", "CLI", "Created from the CLI"},
		{"issue", "CLI-1"},
		{"comment", "CLI-1", "A comment from the CLI"},
		{"assign", "CLI-1", "administrator"},
		{"unassign", "CLI-1"},
		{"transition", "CLI-1", "2"},
		{"search", `project = CLI AND status = "In Progress"`},
		{"ls", "-project_id", "CLI"},
		{"whoami"},
		{"status"},
		{"health"},
	}
	out := captureStdout(t, func() {
		for _, args := range commands {
			if err := run(args); err != nil {
				t.Fatalf("%s: %v", strings.Join(args, " "), err)
			}
		}
	})
	for _, value := range []string{"Command line", "CLI-1", "Created from the CLI", "A comment from the CLI", "In Progress", "https://ticket.test"} {
		if !strings.Contains(out, value) {
			t.Errorf("CLI output missing %q", value)
		}
	}
	_, err = db.Exec(`WITH RECURSIVE n(value) AS (SELECT 2 UNION ALL SELECT value+1 FROM n WHERE value<105)
		INSERT INTO issues(key,project,summary,rank,created,updated)
		SELECT 'CLI-'||n.value,p.id,'Paged issue',n.value,'2000-01-01T00:00:00Z','2000-01-01T00:00:00Z'
		FROM n CROSS JOIN projects p WHERE p.key='CLI'`)
	if err != nil {
		t.Fatal(err)
	}
	listing := captureStdout(t, func() {
		if err := run([]string{"ls", "-project", "CLI", "-json"}); err != nil {
			t.Fatal(err)
		}
	})
	var issues []serviceIssueSummary
	if err := json.Unmarshal([]byte(listing), &issues); err != nil || len(issues) != 105 {
		t.Fatalf("expected 105 paginated issues, got %d: %v", len(issues), err)
	}
}

func TestServiceImportCommandDetectsProvider(t *testing.T) {
	transport := http.DefaultTransport
	http.DefaultTransport = serviceLoopback{handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	database := filepath.Join(t.TempDir(), "ticket-server.db")
	output := captureStdout(t, func() {
		if err := run([]string{"import", "--source", "https://github.com/team/repo", "--db", database, "--dry-run"}); err != nil {
			t.Fatal(err)
		}
	})
	var report ticket.ImportReport
	if err := json.Unmarshal([]byte(output), &report); err != nil || !report.DryRun || report.Issues != 1 {
		t.Fatalf("import report %s: %v", output, err)
	}
}

func captureStdout(t *testing.T, action func()) string {
	t.Helper()
	file, err := os.CreateTemp(t.TempDir(), "stdout-*")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	original := os.Stdout
	os.Stdout = file
	defer func() { os.Stdout = original }()
	action()
	text, err := os.ReadFile(file.Name())
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}
