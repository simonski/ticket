package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/simonski/ticket/internal/ticket"
	"golang.org/x/term"
)

const workspaceUsage = `Usage: tk workspace <command>

Server and data
  server [--db ticket-workspace.db] [--addr 127.0.0.1:8080] [--url https://tk.example.com]
  admin-password [--db ticket-workspace.db]
  migrate-ticket --source backup.db [--db ticket-workspace.db] [--dry-run]
  import --source HTTPS_PROJECT_URL [--type PROVIDER] [--project KEY] [--key KEY] [--db ticket-workspace.db] [--dry-run]
  export-backlog --url HTTPS_ORIGIN --file backlog.json
  import-backlog [--url HTTPS_ORIGIN | --source backlog.json] [--db ticket-workspace.db] [--dry-run]

Clients (set TICKET_URL; use tk workspace login or set TICKET_TOKEN)
  login | logout | tui | projects | boards | dashboards
  search QUERY | issue KEY | create PROJECT SUMMARY | comment KEY TEXT
  transition KEY STATUS_ID | request METHOD /path [JSON]
`

func runWorkspace(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Print(workspaceUsage)
		return nil
	}
	switch args[0] {
	case "server":
		return serveWorkspace(args[1:])
	case "admin-password":
		return setWorkspaceAdminPassword(args[1:])
	case "migrate-ticket", "import":
		return runWorkspaceImport(args[0], args[1:])
	case "export-backlog", "import-backlog":
		return runWorkspaceBacklog(args[0], args[1:])
	}
	client, err := newWorkspaceClient()
	if err != nil {
		return err
	}
	switch args[0] {
	case "login":
		return loginWorkspace(client)
	case "logout":
		for _, app := range []string{"ticket", "tk2"} {
			path, pathErr := client.credentialPath(app)
			if pathErr != nil {
				return pathErr
			}
			if removeErr := os.Remove(path); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
				return removeErr
			}
		}
		return nil
	}
	if client.token == "" {
		return errors.New("run tk workspace login or set TICKET_TOKEN")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if args[0] == "tui" {
		_, err = tea.NewProgram(workspaceModel{client: client, views: []string{"Issues", "Boards", "Dashboards"}}, tea.WithAltScreen()).Run()
		return err
	}
	const rest = "/rest/api/3"
	var method, path string
	payload := ""
	method = "GET"
	switch args[0] {
	case "projects":
		path = rest + "/project/search"
	case "boards":
		path = "/rest/agile/1.0/board"
	case "dashboards":
		path = rest + "/dashboard"
	case "search":
		if len(args) < 2 {
			return errors.New("usage: tk workspace search QUERY")
		}
		path = rest + "/search/jql?" + url.Values{"jql": {strings.Join(args[1:], " ")}}.Encode()
	case "issue":
		if len(args) != 2 {
			return errors.New("usage: tk workspace issue KEY")
		}
		path = rest + "/issue/" + url.PathEscape(args[1])
	case "create":
		if len(args) < 3 {
			return errors.New("usage: tk workspace create PROJECT SUMMARY")
		}
		method, path = "POST", rest+"/issue"
		payload = workspaceJSON(map[string]any{"fields": map[string]any{"project": map[string]string{"key": strings.ToUpper(args[1])}, "summary": strings.Join(args[2:], " ")}})
	case "comment":
		if len(args) < 3 {
			return errors.New("usage: tk workspace comment KEY TEXT")
		}
		method, path = "POST", rest+"/issue/"+url.PathEscape(args[1])+"/comment"
		payload = workspaceJSON(map[string]string{"body": strings.Join(args[2:], " ")})
	case "transition":
		if len(args) != 3 {
			return errors.New("usage: tk workspace transition KEY STATUS_ID")
		}
		method, path = "POST", rest+"/issue/"+url.PathEscape(args[1])+"/transitions"
		payload = workspaceJSON(map[string]any{"transition": map[string]string{"id": args[2]}})
	case "request":
		if len(args) < 3 || len(args) > 4 {
			return errors.New("usage: tk workspace request METHOD /path [JSON]")
		}
		method, path = strings.ToUpper(args[1]), args[2]
		if len(args) == 4 {
			payload = args[3]
		}
	default:
		return fmt.Errorf("unknown tk workspace command %q", args[0])
	}
	body, err := client.call(ctx, method, path, payload)
	if err != nil {
		return err
	}
	if len(body) == 0 {
		return nil
	}
	var pretty bytes.Buffer
	if err = json.Indent(&pretty, bytes.TrimSpace(body), "", "  "); err == nil {
		body = pretty.Bytes()
	}
	_, err = fmt.Fprintln(os.Stdout, string(body))
	return err
}

func workspaceJSON(value any) string { body, _ := json.Marshal(value); return string(body) }

func serveWorkspace(args []string) error {
	flags := flag.NewFlagSet("workspace server", flag.ContinueOnError)
	dbPath := flags.String("db", defaultWorkspaceDatabase(), "SQLite database path")
	addr := flags.String("addr", "127.0.0.1:8080", "listen address")
	public := flags.String("url", defaultWorkspaceURL(), "public URL")
	bootstrapUser := flags.String("tailscale-bootstrap-user", "", "Tailscale Serve login allowed to initialize admin")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected server arguments")
	}
	if *bootstrapUser != "" {
		host, _, err := net.SplitHostPort(*addr)
		if err != nil || !net.ParseIP(host).IsLoopback() {
			return errors.New("Tailscale bootstrap requires a loopback listen address")
		}
	}
	db, err := ticket.Open(*dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	handler, err := ticket.New(db, ticket.Config{BaseURL: *public, TailscaleBootstrapUser: strings.TrimSpace(*bootstrapUser)})
	if err != nil {
		return err
	}
	server := &http.Server{Addr: *addr, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 45 * time.Second, IdleTimeout: 90 * time.Second}
	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	fmt.Fprintf(os.Stderr, "Ticket listening on %s, public URL %s\n", listener.Addr(), *public)
	select {
	case err = <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return server.Shutdown(shutdown)
	}
}

func setWorkspaceAdminPassword(args []string) error {
	flags := flag.NewFlagSet("workspace admin-password", flag.ContinueOnError)
	dbPath := flags.String("db", defaultWorkspaceDatabase(), "Ticket SQLite database")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected password command arguments")
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return errors.New("run admin-password in an interactive terminal")
	}
	db, err := ticket.Open(*dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	read := func(prompt string) ([]byte, error) {
		fmt.Fprint(os.Stderr, prompt)
		value, readErr := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		return value, readErr
	}
	first, err := read("New admin password (at least 15 characters): ")
	if err != nil {
		return err
	}
	defer clear(first)
	second, err := read("Confirm admin password: ")
	if err != nil {
		return err
	}
	defer clear(second)
	if !bytes.Equal(first, second) {
		return errors.New("passwords do not match")
	}
	if setErr := ticket.SetAdminPassword(context.Background(), db, string(first)); setErr != nil {
		return setErr
	}
	fmt.Fprintln(os.Stderr, "Password set for admin.")
	return nil
}

func runWorkspaceImport(command string, args []string) error {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	dbPath := flags.String("db", defaultWorkspaceDatabase(), "destination SQLite database")
	dry := flags.Bool("dry-run", false, "validate the import and roll back changes")
	var source string
	var options ticket.SourceImport
	migrate := command == "migrate-ticket"
	if migrate {
		flags.StringVar(&source, "source", "", "path to Ticket SQLite backup")
	} else {
		flags.StringVar(&source, "source", "", "HTTPS project URL")
		flags.StringVar(&options.Type, "type", "", "source type when the URL is ambiguous: github or gitlab")
		flags.StringVar(&options.Project, "project", "", "project key if the URL specifies only the site")
		flags.StringVar(&options.Key, "key", "", "destination project key for GitHub or GitLab")
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected import arguments")
	}
	if strings.TrimSpace(source) == "" {
		return errors.New("--source is required")
	}
	if migrate {
		if err := distinctWorkspaceDatabases(source, *dbPath); err != nil {
			return err
		}
	}
	db, err := ticket.Open(*dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	var report ticket.ImportReport
	if migrate {
		report, err = ticket.ImportTicket(ctx, db, source, *dry)
	} else {
		options.URL = source
		options.CloudEmail, options.CloudToken = os.Getenv("TICKET_CLOUD_EMAIL"), os.Getenv("TICKET_CLOUD_API_TOKEN")
		options.GitHubToken, options.GitLabToken = os.Getenv("TICKET_GITHUB_TOKEN"), os.Getenv("TICKET_GITLAB_TOKEN")
		report, err = ticket.ImportSource(ctx, db, options, *dry)
	}
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(report)
}
func distinctWorkspaceDatabases(source, target string) error {
	from, err := os.Stat(source)
	if err != nil {
		return err
	}
	to, err := os.Stat(target)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil && os.SameFile(from, to) {
		return errors.New("source and destination must be different SQLite files")
	}
	return nil
}

type workspaceClient struct {
	base, token string
	http        *http.Client
}

func defaultWorkspaceDatabase() string {
	const current = "ticket-workspace.db"
	if _, err := os.Stat(current); errors.Is(err, os.ErrNotExist) {
		const preview = "tk2.db"
		if _, legacyErr := os.Stat(preview); legacyErr == nil {
			return preview
		}
	}
	return current
}

func defaultWorkspaceURL() string {
	if value := os.Getenv("TICKET_URL"); value != "" {
		return value
	}
	return "http://127.0.0.1:8080"
}
func newWorkspaceClient() (workspaceClient, error) {
	base, err := url.Parse(defaultWorkspaceURL())
	if err != nil || base.Hostname() == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" || (base.Path != "" && base.Path != "/") ||
		(base.Scheme != "https" && !(base.Scheme == "http" && (base.Hostname() == "localhost" || base.Hostname() == "127.0.0.1" || base.Hostname() == "::1"))) {
		return workspaceClient{}, errors.New("TICKET_URL must be an HTTPS origin or loopback HTTP origin")
	}
	result := workspaceClient{base: strings.TrimSuffix(base.String(), "/"), token: strings.TrimSpace(os.Getenv("TICKET_TOKEN")),
		http: &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	if result.token == "" {
		for _, app := range []string{"ticket", "tk2"} {
			path, pathErr := result.credentialPath(app)
			if pathErr != nil {
				return workspaceClient{}, pathErr
			}
			body, readErr := os.ReadFile(path)
			if errors.Is(readErr, os.ErrNotExist) {
				continue
			}
			if readErr != nil {
				return workspaceClient{}, readErr
			}
			result.token = strings.TrimSpace(string(body))
			break
		}
	}

	return result, nil
}
func (c workspaceClient) call(ctx context.Context, method, path, payload string) ([]byte, error) {
	target, err := url.Parse(path)
	if err != nil || target.IsAbs() || target.Host != "" || !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return nil, errors.New("request requires a path on the configured Ticket server")
	}
	request, err := http.NewRequestWithContext(ctx, method, c.base+path, strings.NewReader(payload))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+c.token)
	request.Header.Set("Accept", "application/json")
	if payload != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := c.http.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	const maxResponse = 32 << 20
	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponse+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxResponse {
		return nil, errors.New("response exceeded 32 MiB")
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		var m struct{ ErrorMessages []string }
		if json.Unmarshal(body, &m) == nil && len(m.ErrorMessages) > 0 {
			return nil, fmt.Errorf("%s: %s", response.Status, strings.Join(m.ErrorMessages, ", "))
		}
		return nil, errors.New(response.Status)
	}
	return body, nil
}
func (c workspaceClient) credentialPath(app string) (string, error) {
	home, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, app, url.QueryEscape(c.base)+".token"), nil
}
func loginWorkspace(c workspaceClient) error {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return errors.New("use TICKET_TOKEN for non-interactive login")
	}
	page := c.base + "/#tokens"
	fmt.Fprintf(os.Stderr, "Sign in to Ticket at %s and create an API token.\n", page)
	var command *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		command = exec.Command("open", page)
	case "linux":
		command = exec.Command("xdg-open", page)
	}
	if command != nil {
		if err := command.Start(); err == nil {
			go func() { _ = command.Wait() }()
		}
	}
	fmt.Fprint(os.Stderr, "API token: ")
	value, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return err
	}
	c.token = strings.TrimSpace(string(value))
	if c.token == "" {
		return errors.New("empty token")
	}
	if _, err = c.call(context.Background(), "GET", "/rest/api/3/myself", ""); err != nil {
		return err
	}
	path, err := c.credentialPath("ticket")
	if err != nil {
		return err
	}
	if mkdirErr := os.MkdirAll(filepath.Dir(path), 0o700); mkdirErr != nil {
		return mkdirErr
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".token-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err = file.WriteString(c.token + "\n"); err != nil {
		file.Close()
		return err
	}
	if closeErr := file.Close(); closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), path)
}

type workspaceRow struct {
	ID              json.RawMessage
	Key, Name, Type string
	Fields          struct {
		Summary string
		Status  struct{ Name string }
	}
}
type workspaceRows struct {
	path   string
	data   []workspaceRow
	detail *workspaceRow
	err    error
}

type workspaceModel struct {
	client      workspaceClient
	views       []string
	view, index int
	rows        []workspaceRow
	filter      string
	editing     bool
	loaded      bool
	err         error
	customPath  string
	customTitle string
	issueKey    string
	detail      *workspaceRow
}

func (m workspaceModel) path() string {
	if m.issueKey != "" {
		return "/rest/api/3/issue/" + url.PathEscape(m.issueKey)
	}
	if m.customPath != "" {
		return m.customPath
	}
	paths := []string{"/rest/api/3/search/jql?" + url.Values{"jql": {m.filter}}.Encode(), "/rest/agile/1.0/board", "/rest/api/3/dashboard"}
	return paths[m.view]
}

func (m workspaceModel) load() tea.Cmd { return m.fetch("") }

func (m workspaceModel) fetch(transition string) tea.Cmd {
	return func() tea.Msg {
		path := m.path()
		if transition != "" {
			payload := workspaceJSON(map[string]any{"transition": map[string]string{"id": transition}})
			if _, err := m.client.call(context.Background(), "POST", path+"/transitions", payload); err != nil {
				return workspaceRows{path: path, err: err}
			}
		}
		body, err := m.client.call(context.Background(), "GET", path, "")
		if err != nil {
			return workspaceRows{path: path, err: err}
		}
		if m.issueKey != "" {
			var issue workspaceRow
			decodeErr := json.Unmarshal(body, &issue)
			return workspaceRows{path: path, detail: &issue, err: decodeErr}
		}
		var page struct{ Values, Issues []workspaceRow }
		if err = json.Unmarshal(body, &page); err != nil {
			return workspaceRows{path: path, err: err}
		}
		if page.Issues != nil {
			return workspaceRows{path: path, data: page.Issues}
		}
		return workspaceRows{path: path, data: page.Values}
	}
}
func (m workspaceModel) Init() tea.Cmd { return m.load() }
func (m workspaceModel) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := message.(type) {
	case workspaceRows:
		if msg.path != m.path() {
			return m, nil
		}
		m.rows, m.detail, m.err, m.loaded = msg.data, msg.detail, msg.err, true
		m.index = min(m.index, max(0, len(m.rows)-1))
	case tea.KeyMsg:
		key := msg.String()
		if key == "ctrl+c" {
			return m, tea.Quit
		}
		if m.editing {
			switch msg.Type {
			case tea.KeyEsc:
				m.editing = false
			case tea.KeyEnter:
				m.editing = false
				m.loaded = false
				m.index = 0
				return m, m.load()
			case tea.KeyBackspace:
				runes := []rune(m.filter)
				if len(runes) > 0 {
					m.filter = string(runes[:len(runes)-1])
				}
			case tea.KeyRunes:
				m.filter += string(msg.Runes)
			}
			return m, nil
		}
		switch key {
		case "q":
			return m, tea.Quit
		case "tab":
			m.view = (m.view + 1) % len(m.views)
			m.customPath, m.customTitle, m.issueKey = "", "", ""
			m.index = 0
			m.loaded = false
			return m, m.load()
		case "up", "k":
			m.index = max(0, m.index-1)
		case "down", "j":
			m.index = min(max(0, len(m.rows)-1), m.index+1)
		case "/":
			if m.view == 0 && m.issueKey == "" {
				m.editing = true
			}
		case "r":
			m.loaded = false
			return m, m.load()
		case "esc":
			if m.issueKey != "" {
				m.issueKey = ""
				m.loaded = false
				return m, m.load()
			}
			if m.customPath != "" {
				m.customPath, m.customTitle = "", ""
				m.index = 0
				m.loaded = false
				return m, m.load()
			}
		case "enter":
			if m.issueKey != "" || len(m.rows) == 0 || !m.loaded {
				return m, nil
			}
			if issue := m.rows[m.index]; issue.Key != "" {
				m.issueKey = issue.Key
				m.loaded = false
				return m, m.load()
			}
			if m.customPath == "" && m.view > 0 {
				entry := m.rows[m.index]
				rowID := strings.Trim(string(entry.ID), "\"")
				prefix, suffix := "/rest/agile/1.0/board/", "/issue"
				if m.view == 2 {
					prefix, suffix = "/ticket/dashboard/", "/data"
				}
				m.customPath = prefix + url.PathEscape(rowID) + suffix
				m.customTitle = entry.Name
				m.index = 0
				m.loaded = false
				return m, m.load()
			}
		case "1", "2", "3":
			if m.issueKey != "" && m.loaded {
				m.loaded = false
				return m, m.fetch(key)
			}
		}
	}
	return m, nil
}
func (m workspaceModel) View() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Ticket  ·  %s\n\n", m.views[m.view])
	if m.customTitle != "" {
		fmt.Fprintf(&b, "%s\n\n", m.customTitle)
	}
	switch {
	case m.editing:
		fmt.Fprintf(&b, "Query › %s█\n", m.filter)
	case !m.loaded:
		b.WriteString("Loading…\n")
	case m.err != nil:
		fmt.Fprintf(&b, "%s\n", workspaceTerminalText(m.err.Error()))
	case m.detail != nil:
		fmt.Fprintf(&b, "%s  %s\n\nStatus: %s\n\n1 To Do   2 In Progress   3 Done\n", workspaceTerminalText(m.detail.Key), workspaceTerminalText(m.detail.Fields.Summary), workspaceTerminalText(m.detail.Fields.Status.Name))
	case len(m.rows) == 0:
		b.WriteString("No results.\n")
	default:
		start := max(0, m.index-10)
		for index, row := range m.rows[start:min(len(m.rows), start+16)] {
			cursor := "  "
			if index+start == m.index {
				cursor = "› "
			}
			if row.Key != "" {
				fmt.Fprintf(&b, "%s%s  %s  [%s]\n", cursor, workspaceTerminalText(row.Key), workspaceTerminalText(row.Fields.Summary), workspaceTerminalText(row.Fields.Status.Name))
			} else {
				fmt.Fprintf(&b, "%s%s\n", cursor, workspaceTerminalText(row.Name))
			}
		}
	}
	b.WriteString("\nTab  View   ↑/↓  Select   Enter  Open   Esc  Back   /  Search   r  Refresh   q  Quit\n")
	return b.String()
}

func workspaceTerminalText(text string) string {
	return strings.Map(func(r rune) rune {
		if r < 32 || r >= 127 && r <= 159 {
			return ' '
		}
		return r
	}, text)
}
