package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"

	"github.com/simonski/ticket/internal/ticket"

	tea "github.com/charmbracelet/bubbletea"
)

const serviceREST = "/rest/api/3"

const ticketUsage = `Usage: tk <command> [flags]

Connection
  login | logout | status | whoami | health | tui
  Set TICKET_URL to your Ticket server. Scripts can use TICKET_TOKEN.
  Use -json for structured list output.

Projects and issues
  project ls | project get KEY | project new KEY NAME | project resolve | project repo KEY REMOTE
  ls [-project KEY] [-a] [-n LIMIT] [-type TYPE] [-status STATUS]
  count [-project KEY] [-a] | search QUERY | get KEY | new PROJECT SUMMARY | comment KEY TEXT
  update KEY [-title TITLE] [-description TEXT]
  report KEY [-status todo|doing|blocked|done|rejected] [-progress 0–100] [-blocker TEXT]
  doc PROJECT FILE
  task [-project KEY] -id ID [-title TITLE] [-status STATUS] [-progress PERCENT]
  task get [-project KEY] -id ID | snapshot [-project KEY] [-file FILE]
  assign KEY ACCOUNT_ID | unassign KEY | user ls [QUERY]
  transition KEY STATUS_ID | close KEY | reopen KEY | delete KEY
  boards | dashboards | history KEY | request METHOD /path [JSON]

Server and data
  server [--db PATH] [--addr ADDRESS] [--url HTTPS_ORIGIN]
  admin-password [--db PATH] | migrate-ticket --source FILE [--db PATH]
  harness-setup --db PATH --projects KEY[,KEY]
  import --source HTTPS_PROJECT_URL [--type PROVIDER] [--project KEY] [--key KEY] [--db PATH] [--dry-run]
  export-backlog --url HTTPS_ORIGIN --file FILE
  import-backlog [--url HTTPS_ORIGIN | --source FILE] [--db PATH] [--dry-run] [--reconcile]

  version | upgrade | help
`

const serviceProjectUsage = "Usage: tk project ls | get KEY | new KEY NAME | resolve | repo KEY REMOTE"
const serviceIssueUsage = "Usage: tk ls [-project KEY] [-a] [-n LIMIT] [-type TYPE] [-status STATUS]"

func runTicketCLI(args []string) error {
	trimmed := make([]string, 0, len(args))
	jsonOutput := false
	for _, arg := range args {
		switch arg {
		case "-json", "--json":
			jsonOutput = true
		default:
			trimmed = append(trimmed, arg)
		}
	}
	args = trimmed
	if len(args) == 0 {
		fmt.Print(ticketUsage)
		return nil
	}
	command, args := args[0], args[1:]
	switch command {
	case "help", "-h", "--help":
		if len(args) == 1 && !helpRequested(args) {
			return runTicketCLI([]string{args[0], "--help"})
		}
		fmt.Print(ticketUsage)
		return nil
	case "version":
		return runVersion(args)
	case "upgrade":
		return runUpgrade(args)
	case "server":
		return serveTicket(args)
	case "harness-setup":
		return setupHarness(args)
	case "admin-password":
		return setTicketAdminPassword(args)
	case "migrate-ticket", "import":
		return runServiceImport(command, args)
	case "import-backlog", "export-backlog":
		return runServiceBacklog(command, args)
	case "project":
		if len(args) == 0 || helpRequested(args) {
			fmt.Println(serviceProjectUsage)
			return nil
		}
	case "ticket":
		switch {
		case len(args) == 0:
			command = "ls"
		case helpRequested(args):
			fmt.Print(ticketUsage)
			return nil
		default:
			command, args = args[0], args[1:]
		}
	}
	if helpRequested(args) {
		if command == "ls" || command == "list" {
			fmt.Println(serviceIssueUsage)
		} else {
			fmt.Print(ticketUsage)
		}
		return nil
	}
	switch command {
	case "login", "logout", "status", "whoami", "health", "tui", "gui", "-g", "--gui",
		"projects", "project", "ls", "list", "count", "search", "get", "show", "issue", "add", "new", "create", "bug", "comment",
		"transition", "active", "close", "complete", "reopen", "open", "history", "delete", "rm", "assign", "unassign", "user",
		"update", "edit", "report", "doc", "task", "snapshot", "boards", "board", "dashboards", "dashboard", "request", "api":
	default:
		return fmt.Errorf("no such command %q; use tk help", command)
	}

	c, err := newServiceClient()
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	switch command {
	case "login":
		if len(args) != 0 {
			return errors.New("usage: tk login")
		}
		return loginService(ctx, c)
	case "logout":
		if len(args) != 0 {
			return errors.New("usage: tk logout")
		}
		path, err := c.credentialPath()
		if err != nil {
			return err
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	case "status", "health":
		if len(args) != 0 {
			return fmt.Errorf("usage: tk %s", command)
		}
		if command == "health" {
			return c.printResponse(ctx, http.MethodGet, "/healthz", "")
		}
		result := map[string]any{"url": c.base, "authenticated": false}
		if _, err := c.call(ctx, http.MethodGet, "/healthz", ""); err != nil {
			return err
		}
		result["status"] = "ok"
		if c.token != "" {
			body, err := c.call(ctx, http.MethodGet, serviceREST+"/myself", "")
			if err != nil {
				return err
			}
			result["authenticated"], result["account"] = true, json.RawMessage(body)
		}
		return printJSON(result)
	}
	if c.token == "" {
		return errors.New("run tk login or set TICKET_TOKEN")
	}

	switch command {
	case "whoami":
		if len(args) != 0 {
			return errors.New("usage: tk whoami")
		}
		return c.printResponse(ctx, http.MethodGet, serviceREST+"/myself", "")
	case "tui", "gui", "-g", "--gui":
		if len(args) != 0 {
			return errors.New("usage: tk tui")
		}
		model := serviceModel{client: c, views: []string{"Issues", "Boards", "Dashboards"}}
		if key := strings.TrimSpace(os.Getenv("TICKET_PROJECT")); key != "" {
			model.filter = "project = " + strconv.Quote(key)
		}
		_, err := tea.NewProgram(model, tea.WithAltScreen()).Run()
		return err
	case "projects", "project":
		if command == "projects" {
			args = append([]string{"ls"}, args...)
		}
		return c.projects(ctx, args, jsonOutput)
	case "user":
		if len(args) < 1 || len(args) > 2 || args[0] != "ls" && args[0] != "list" {
			return errors.New("usage: tk user ls [QUERY]")
		}
		endpoint := serviceREST + "/user/search"
		if len(args) == 2 {
			endpoint += "?" + url.Values{"query": {args[1]}}.Encode()
		}
		return c.printResponse(ctx, http.MethodGet, endpoint, "")
	case "ls", "list", "count":
		return c.listIssues(ctx, args, jsonOutput, command == "count")
	case "search":
		if len(args) == 0 {
			return errors.New("usage: tk search QUERY")
		}
		values := url.Values{"jql": {strings.Join(args, " ")}}
		return c.printResponse(ctx, http.MethodGet, serviceREST+"/search/jql?"+values.Encode(), "")
	case "new", "create", "add", "bug":
		return c.createIssue(ctx, command, args)
	case "boards", "board", "dashboards", "dashboard":
		if len(args) != 0 && !(len(args) == 1 && (args[0] == "ls" || args[0] == "list")) {
			return fmt.Errorf("usage: tk %s [ls]", command)
		}
		if command == "boards" || command == "board" {
			return c.printResponse(ctx, http.MethodGet, "/rest/agile/1.0/board", "")
		}
		return c.printResponse(ctx, http.MethodGet, serviceREST+"/dashboard", "")
	case "request", "api":
		if len(args) < 2 || len(args) > 3 {
			return errors.New("usage: tk request METHOD /path [JSON]")
		}
		body := ""
		if len(args) == 3 {
			body = args[2]
		}
		return c.printResponse(ctx, strings.ToUpper(args[0]), args[1], body)
	case "task", "snapshot":
		return c.reportingCommand(ctx, command, args)
	case "doc":
		if len(args) != 2 {
			return errors.New("usage: tk doc PROJECT FILE")
		}
		file, err := os.Open(args[1]) // #nosec G304 G703 -- The local CLI user explicitly supplies the document path.
		if err != nil {
			return err
		}
		defer file.Close()
		const limit = ticket.ProjectDocumentLimit
		body, err := io.ReadAll(io.LimitReader(file, limit+1))
		if err != nil {
			return err
		}
		if len(body) > limit {
			return errors.New("document must be at most 1 MiB")
		}
		path := "/ticket/project/" + url.PathEscape(args[0]) + "/documents/" + url.PathEscape(filepath.Base(args[1]))
		return c.printResponse(ctx, http.MethodPut, path, serviceJSON(map[string]string{"body": string(body)}))
	default:
		return c.issueCommand(ctx, command, args)
	}
}

func helpRequested(args []string) bool {
	return len(args) == 1 && (args[0] == "help" || args[0] == "-h" || args[0] == "--help")
}

func (c serviceClient) printResponse(ctx context.Context, method, endpoint, payload string) error {
	body, err := c.call(ctx, method, endpoint, payload)
	if err != nil || len(body) == 0 {
		return err
	}
	var pretty bytes.Buffer
	if indentErr := json.Indent(&pretty, bytes.TrimSpace(body), "", "  "); indentErr == nil {
		body = pretty.Bytes()
	}
	_, err = fmt.Fprintln(os.Stdout, string(body))
	return err
}

type serviceProject struct {
	ID   string `json:"id"`
	Key  string `json:"key"`
	Name string `json:"name"`
	Role string `json:"role"`
}

type serviceIssueSummary struct {
	ID     string `json:"id"`
	Key    string `json:"key"`
	Fields struct {
		Summary string `json:"summary"`
		Status  struct {
			Name string `json:"name"`
		} `json:"status"`
	} `json:"fields"`
}

type servicePage[T any] struct {
	Values []T
	Issues []T
	IsLast bool
}

func serviceList[T any](ctx context.Context, c serviceClient, path string, params url.Values, limit int) ([]T, error) {
	items := []T{}
	for start := 0; ; {
		pageSize := 100
		if limit > 0 {
			pageSize = min(pageSize, limit-len(items))
		}
		params.Set("startAt", strconv.Itoa(start))
		params.Set("maxResults", strconv.Itoa(pageSize))
		body, err := c.call(ctx, http.MethodGet, path+"?"+params.Encode(), "")
		if err != nil {
			return nil, err
		}
		var page servicePage[T]
		if err := json.Unmarshal(body, &page); err != nil {
			return nil, err
		}
		batch := page.Values
		if page.Issues != nil {
			batch = page.Issues
		}
		if limit > 0 && len(batch) > limit-len(items) {
			batch = batch[:limit-len(items)]
		}
		items = append(items, batch...)
		if page.IsLast || len(batch) == 0 || limit > 0 && len(items) >= limit {
			return items, nil
		}
		start += len(batch)
	}
}

func (c serviceClient) projects(ctx context.Context, args []string, jsonOutput bool) error {
	switch args[0] {
	case "ls", "list":
		if len(args) != 1 {
			return errors.New(serviceProjectUsage)
		}
		items, err := serviceList[serviceProject](ctx, c, serviceREST+"/project/search", url.Values{}, 0)
		if err != nil {
			return err
		}
		if jsonOutput {
			return printJSON(items)
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "KEY\tNAME\tROLE")
		for _, item := range items {
			fmt.Fprintf(w, "%s\t%s\t%s\n", serviceTerminalText(item.Key), serviceTerminalText(item.Name), serviceTerminalText(item.Role))
		}
		return w.Flush()
	case "get", "show":
		if len(args) != 2 {
			return errors.New("usage: tk project get KEY")
		}
		return c.printResponse(ctx, http.MethodGet, serviceREST+"/project/"+url.PathEscape(args[1]), "")
	case "resolve":
		if len(args) != 1 {
			return errors.New("usage: tk project resolve")
		}
		key, err := c.reportingProject(ctx, "")
		if err == nil {
			fmt.Println(key)
		}
		return err
	case "repo":
		if len(args) != 3 {
			return errors.New("usage: tk project repo KEY REMOTE")
		}
		remote, err := ticket.RepositoryIdentity(args[2])
		if err != nil {
			return err
		}
		endpoint := "/ticket/project/" + url.PathEscape(args[1]) + "/repository"
		return c.printResponse(ctx, http.MethodPut, endpoint, serviceJSON(map[string]string{"remote": "ssh://" + remote}))

	case "new", "create", "add":
		fs := flag.NewFlagSet("project new", flag.ContinueOnError)
		key := fs.String("prefix", "", "project key")
		name := fs.String("title", "", "project name")
		description := fs.String("description", "", "project description")
		rest, err := parseFlagsWithPositionals(fs, args[1:])
		if err != nil {
			return err
		}
		if *key == "" && len(rest) > 0 {
			*key, rest = rest[0], rest[1:]
		}
		if *name == "" {
			*name, rest = strings.Join(rest, " "), nil
		}
		if *key == "" || *name == "" || len(rest) > 0 {
			return errors.New("usage: tk project new KEY NAME")
		}
		payload := serviceJSON(map[string]string{"key": strings.ToUpper(*key), "name": *name, "description": *description})
		return c.printResponse(ctx, http.MethodPost, serviceREST+"/project", payload)
	default:
		return fmt.Errorf("unknown project command %q; use tk project help", args[0])
	}
}

func projectFlag(fs *flag.FlagSet) *string {
	project := fs.String("project", "", "project key")
	fs.StringVar(project, "project_id", "", "project key")
	return project
}

func (c serviceClient) listIssues(ctx context.Context, args []string, jsonOutput, countOnly bool) error {
	fs := flag.NewFlagSet("ls", flag.ContinueOnError)
	project := projectFlag(fs)
	all := fs.Bool("a", false, "include Done issues")
	fs.BoolVar(all, "all", false, "include Done issues")
	limit := fs.Int("n", 0, "maximum issues (0 for all)")
	status := fs.String("status", "", "issue status")
	kind := fs.String("type", "", "issue type")
	fs.StringVar(kind, "t", "", "issue type")
	count := fs.Bool("count", countOnly, "print only the issue count")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *kind == "" && fs.NArg() == 1 {
		*kind = fs.Arg(0)
	} else if fs.NArg() != 0 {
		return errors.New(serviceIssueUsage)
	}
	if *limit < 0 {
		return errors.New("-n must be zero or greater")
	}
	if *project == "" {
		*project = strings.TrimSpace(os.Getenv("TICKET_PROJECT"))
	}
	var query []string
	if *project != "" {
		ref := strings.TrimSpace(*project)
		if _, err := strconv.ParseUint(ref, 10, 64); err == nil {
			body, err := c.call(ctx, http.MethodGet, serviceREST+"/project/"+url.PathEscape(ref), "")
			if err != nil {
				return err
			}
			var p serviceProject
			if err := json.Unmarshal(body, &p); err != nil {
				return err
			}
			ref = p.Key
		}
		query = append(query, "project = "+strconv.Quote(ref))
	}
	if *status != "" {
		query = append(query, "status = "+strconv.Quote(*status))
	} else if !*all {
		query = append(query, "status != Done")
	}
	if *kind != "" {
		query = append(query, "issuetype = "+strconv.Quote(*kind))
	}
	jql := strings.Join(query, " AND ")
	if jql != "" {
		jql += " "
	}
	params := url.Values{"jql": {jql + "ORDER BY updated DESC"}, "fields": {"summary,status"}}
	items, err := serviceList[serviceIssueSummary](ctx, c, serviceREST+"/search/jql", params, *limit)
	if err != nil {
		return err
	}
	if *count {
		if jsonOutput {
			return printJSON(map[string]int{"count": len(items)})
		}
		fmt.Println(len(items))
		return nil
	}
	if jsonOutput {
		return printJSON(items)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "KEY\tSTATUS\tSUMMARY")
	for _, item := range items {
		fmt.Fprintf(w, "%s\t%s\t%s\n", serviceTerminalText(item.Key), serviceTerminalText(item.Fields.Status.Name), serviceTerminalText(item.Fields.Summary))
	}
	return w.Flush()
}

func (c serviceClient) createIssue(ctx context.Context, command string, args []string) error {
	fs := flag.NewFlagSet("new", flag.ContinueOnError)
	project := projectFlag(fs)
	title := fs.String("title", "", "issue summary")
	description := fs.String("description", "", "issue description")
	fs.StringVar(description, "d", "", "issue description")
	kind := fs.String("type", "", "issue type")
	rest, err := parseFlagsWithPositionals(fs, args)
	if err != nil {
		return err
	}
	if *project == "" && (len(rest) > 1 || len(rest) == 1 && *title != "") {
		*project, rest = rest[0], rest[1:]
	}
	if *project == "" {
		*project = strings.TrimSpace(os.Getenv("TICKET_PROJECT"))
	}
	if *title == "" {
		*title, rest = strings.Join(rest, " "), nil
	}
	if *title == "" || *project == "" || len(rest) != 0 {
		return errors.New("usage: tk new PROJECT SUMMARY or tk new -project KEY -title SUMMARY")
	}
	fields := map[string]any{"project": map[string]string{"key": strings.ToUpper(*project)}, "summary": *title}
	if *description != "" {
		fields["description"] = *description
	}
	if command == "bug" && *kind == "" {
		*kind = "Bug"
	}
	if *kind != "" {
		fields["issuetype"] = map[string]string{"name": *kind}
	}
	return c.printResponse(ctx, http.MethodPost, serviceREST+"/issue", serviceJSON(map[string]any{"fields": fields}))
}

func (c serviceClient) issueCommand(ctx context.Context, command string, args []string) error {
	fs := flag.NewFlagSet(command, flag.ContinueOnError)
	id := fs.String("id", "", "issue key")
	var title, description string
	if command == "edit" || command == "update" {
		fs.StringVar(&title, "title", "", "issue summary")
		fs.StringVar(&description, "description", "", "issue description")
	}
	var workStatus, blocker string
	var progress int
	if command == "report" {
		fs.StringVar(&workStatus, "status", "", "todo, doing, blocked, done or rejected")
		fs.StringVar(&blocker, "blocker", "", "reason work is blocked")
		fs.IntVar(&progress, "progress", 0, "progress from 0 to 100")
	}
	if command == "comment" && len(args) > 0 && args[0] == "add" {
		args = args[1:]
	}
	rest, err := parseFlagsWithPositionals(fs, args)
	if err != nil {
		return err
	}
	key, rest, err := resolveIDFlag(*id, rest)
	if err != nil {
		return fmt.Errorf("tk %s requires an issue key", command)
	}
	endpoint := serviceREST + "/issue/" + url.PathEscape(key)
	method, payload := http.MethodGet, ""
	if len(rest) > 0 && command != "comment" && command != "transition" && command != "assign" {
		return fmt.Errorf("unexpected arguments for tk %s", command)
	}
	switch command {
	case "history":
		endpoint += "/changelog"
	case "rm", "delete":
		method = http.MethodDelete
	case "comment":
		if len(rest) == 0 {
			return errors.New("usage: tk comment KEY TEXT")
		}
		method, endpoint = http.MethodPost, endpoint+"/comment"
		payload = serviceJSON(map[string]string{"body": strings.Join(rest, " ")})
	case "assign", "unassign":
		var account any
		if command == "assign" {
			if len(rest) != 1 {
				return errors.New("usage: tk assign KEY ACCOUNT_ID")
			}
			account = rest[0]
		}
		method, endpoint = http.MethodPut, endpoint+"/assignee"
		payload = serviceJSON(map[string]any{"accountId": account})
	case "edit", "update":
		fields := map[string]string{}
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "title":
				fields["summary"] = title
			case "description":
				fields["description"] = description
			}
		})
		if len(fields) == 0 {
			return errors.New("usage: tk update KEY [-title TITLE] [-description TEXT]")
		}
		method, payload = http.MethodPut, serviceJSON(map[string]any{"fields": fields})
	case "report":
		report := map[string]any{}
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "status":
				report[f.Name] = workStatus
			case "blocker":
				report[f.Name] = blocker
			case "progress":
				report[f.Name] = progress
			}
		})
		if len(report) == 0 {
			return errors.New("usage: tk report KEY [-status STATUS] [-progress PERCENT] [-blocker TEXT]")
		}
		method, payload = http.MethodPut, serviceJSON(map[string]any{"fields": map[string]any{"workReport": report}})
	case "transition", "close", "complete", "open", "reopen", "active":
		status := "1"
		switch command {
		case "close", "complete":
			status = "3"
		case "active":
			status = "2"
		case "transition":
			if len(rest) != 1 {
				return errors.New("usage: tk transition KEY STATUS_ID")
			}
			status = rest[0]
		}
		method, endpoint = http.MethodPost, endpoint+"/transitions"
		payload = serviceJSON(map[string]any{"transition": map[string]string{"id": status}})
	}
	return c.printResponse(ctx, method, endpoint, payload)
}

func parseFlagsWithPositionals(fs *flag.FlagSet, args []string) ([]string, error) {
	var positionals []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		rest := fs.Args()
		if len(rest) == 0 {
			break
		}
		positionals = append(positionals, rest[0])
		args = rest[1:]
	}
	return positionals, nil
}

func resolveIDFlag(flagVal string, positional []string) (id string, remaining []string, err error) {
	idVal := strings.TrimSpace(flagVal)
	if idVal != "" {
		return idVal, positional, nil
	}
	if len(positional) > 0 {
		return positional[0], positional[1:], nil
	}
	return "", nil, errors.New("missing ticket id")
}

func printJSON(value any) error {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}
