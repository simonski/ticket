package ticket

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var sourcePathPart = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
var invalidKeyCharacter = regexp.MustCompile(`[^A-Z0-9]`)

type sourceUser struct {
	ID                    int64
	Login, Username, Name string
}

type sourceIssue struct {
	ID, Number, IID                 int64
	Title, Body, Description, State string
	Created                         string          `json:"created_at"`
	Updated                         string          `json:"updated_at"`
	PullRequest                     json.RawMessage `json:"pull_request"`
	Confidential                    bool
	Comments                        int `json:"comments"`
	Notes                           int `json:"user_notes_count"`
	Labels                          []json.RawMessage
	User, Author, Assignee          sourceUser
	Assignees                       []sourceUser
}

type sourceNote struct {
	ID                             int64
	Body                           string
	Created                        string `json:"created_at"`
	User, Author                   sourceUser
	System, Internal, Confidential bool
}

type issueSourceClient struct {
	client                *http.Client
	base, provider, token string
}

func importIssueProject(ctx context.Context, db *sql.DB, source *url.URL, provider, project, key, token string, preview bool) (ImportReport, error) {
	sourceKey := source.String() + "/" + project
	previous, err := previousImport(ctx, db, sourceKey, preview)
	if !errors.Is(err, sql.ErrNoRows) {
		return previous, err
	}
	slug := project[strings.LastIndexByte(project, '/')+1:]
	key = strings.ToUpper(strings.TrimSpace(key))
	if key == "" {
		key = invalidKeyCharacter.ReplaceAllString(strings.ToUpper(slug), "")
		if key == "" || key[0] < 'A' || key[0] > 'Z' {
			key = "P" + key
		}
		if len(key) > 15 {
			key = key[:15]
		}
	}
	if !projectKey.MatchString(key) {
		return ImportReport{}, errors.New("--key must start with a letter and contain at most 15 letters and digits")
	}
	api := source.String() + "/api/v4/projects/" + url.PathEscape(project)
	if provider == "github" {
		api = source.String() + "/api/v3/repos/" + project
		if source.Host == "github.com" {
			api = "https://api.github.com/repos/" + project
		}
	}
	c := issueSourceClient{
		client: &http.Client{Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		base:   api, provider: provider, token: strings.TrimSpace(token),
	}
	bundle, err := c.download(ctx, sourceKey, key)
	if err != nil {
		return ImportReport{}, err
	}
	return storeImport(ctx, db, bundle, preview)
}

func (c issueSourceClient) read(ctx context.Context, path string, query url.Values, result any) (http.Header, error) {
	target := c.base + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, http.NoBody)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	res, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s GET %s returned %s", c.provider, path, res.Status)
	}
	const limit = 16 << 20
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if len(body) > limit {
		return nil, errors.New("source response exceeded the import size limit")
	}
	return res.Header, json.Unmarshal(body, result)
}

func readSourcePages[T any](ctx context.Context, c issueSourceClient, path string, query url.Values, visit func(T) error) error {
	const size = 100
	query.Set("per_page", strconv.Itoa(size))
	for page := 1; ; page++ {
		query.Set("page", strconv.Itoa(page))
		var batch []T
		header, err := c.read(ctx, path, query, &batch)
		if err != nil {
			return err
		}
		for _, value := range batch {
			if err := visit(value); err != nil {
				return err
			}
		}
		// Use pagination headers as a hint without requesting URLs supplied by the server.
		if len(batch) == 0 || (len(batch) < size && header.Get("X-Next-Page") == "" && !strings.Contains(strings.Join(header.Values("Link"), ","), `rel="next"`)) {
			return nil
		}
	}
}

func (c issueSourceClient) download(ctx context.Context, source, key string) (importBundle, error) {
	b := importBundle{source: source, warnings: []string{
		"Imports create private projects. Review access and reconcile imported identities in Settings.",
		"Attachments, issue links, and change history are outside repository issue imports.",
	}}
	var project struct {
		ID                int64
		Name, Description string
	}
	if _, err := c.read(ctx, "", nil, &project); err != nil {
		return b, err
	}
	if project.ID < 1 || strings.TrimSpace(project.Name) == "" {
		return b, errors.New("the source API returned an invalid project")
	}
	sourceProject := id(project.ID)
	p := importProject{source: sourceProject, key: key, name: project.Name, description: project.Description, private: true}
	people := map[int64]bool{}
	person := func(user sourceUser) string {
		if user.ID < 1 {
			return ""
		}
		if !people[user.ID] {
			name := user.Name
			if name == "" {
				name = user.Login
				if name == "" {
					name = user.Username
				}
			}
			b.accounts = append(b.accounts, importAccount{id: id(user.ID), name: name})
			people[user.ID] = true
		}
		return id(user.ID)
	}
	github := c.provider == "github"
	issueQuery := url.Values{"scope": {"all"}, "order_by": {"created_at"}, "sort": {"asc"}}
	noteQuery := url.Values{"order_by": {"created_at"}, "sort": {"asc"}}
	if github {
		issueQuery = url.Values{"state": {"all"}, "sort": {"created"}, "direction": {"asc"}}
		noteQuery = url.Values{}
	}
	seen := map[int64]bool{}
	var skippedIssues, skippedNotes int
	err := readSourcePages(ctx, c, "/issues", issueQuery, func(item sourceIssue) error {
		number, author, text, notes, notesPath := item.IID, item.Author, item.Description, item.Notes, "/notes"
		if github {
			number, author, text, notes, notesPath = item.Number, item.User, item.Body, item.Comments, "/comments"
		}
		if number < 1 || item.ID < 1 || seen[number] {
			return errors.New("the source API returned an invalid or duplicate issue number")
		}
		seen[number] = true
		// Reserve even excluded numbers so newly created issues cannot reuse them.
		p.sequence = max(p.sequence, number)
		if item.Confidential || (len(item.PullRequest) != 0 && string(item.PullRequest) != "null") {
			skippedIssues++
			return nil
		}
		status := 1
		switch item.State {
		case "closed":
			status = 3
		case "open", "opened":
		default:
			return fmt.Errorf("unexpected source status %q for issue %d", item.State, number)
		}
		assignee := item.Assignee
		if assignee.ID == 0 && len(item.Assignees) > 0 {
			assignee = item.Assignees[0]
		}
		labels := make([]string, 0, len(item.Labels))
		for _, raw := range item.Labels {
			var label string
			if json.Unmarshal(raw, &label) != nil {
				var value struct{ Name string }
				if err := json.Unmarshal(raw, &value); err != nil {
					return err
				}
				label = value.Name
			}
			if label != "" {
				labels = append(labels, label)
			}
		}
		issue := id(number)
		b.issues = append(b.issues, importIssue{
			source: issue, key: key + "-" + issue, project: sourceProject, summary: item.Title, description: asADF(text),
			kind: "Task", priority: "Medium", status: status, reporter: person(author), assignee: person(assignee),
			created: item.Created, updated: item.Updated,
			extra: jsonText(object{"labels": labels, "ticketSource": object{"sourceIssueId": id(item.ID), "number": number, "status": item.State}}),
		})
		if notes == 0 {
			return nil
		}
		noteIDs := map[int64]bool{}
		return readSourcePages(ctx, c, "/issues/"+issue+notesPath, noteQuery, func(note sourceNote) error {
			if note.ID < 1 || noteIDs[note.ID] {
				return errors.New("the source API returned an invalid or duplicate comment ID")
			}
			noteIDs[note.ID] = true
			if note.System || note.Confidential || note.Internal {
				skippedNotes++
				return nil
			}
			writer := note.Author
			if github {
				writer = note.User
			}
			b.comments = append(b.comments, importComment{issue: issue, author: person(writer), body: asADF(note.Body), created: note.Created})
			return nil
		})
	})
	if skippedIssues > 0 {
		b.warnings = append(b.warnings, fmt.Sprintf("Skipped %d pull requests or confidential issues.", skippedIssues))
	}
	if skippedNotes > 0 {
		b.warnings = append(b.warnings, fmt.Sprintf("Skipped %d internal or system notes.", skippedNotes))
	}
	b.projects = []importProject{p}
	return b, err
}
