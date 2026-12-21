package libticket

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const rest = "/rest/api/3"

// PageOptions requests an offset and limit. Zero uses the server default.
type PageOptions struct {
	StartAt    int `json:"startAt"`
	MaxResults int `json:"maxResults"`
}

func (p PageOptions) query() url.Values {
	query := url.Values{}
	if p.StartAt != 0 {
		query.Set("startAt", strconv.Itoa(p.StartAt))
	}
	if p.MaxResults != 0 {
		query.Set("maxResults", strconv.Itoa(p.MaxResults))
	}
	return query
}

func withQuery(path string, query url.Values) string {
	if len(query) == 0 {
		return path
	}
	return path + "?" + query.Encode()
}

type Project struct {
	ID             string `json:"id"`
	Key            string `json:"key"`
	Name           string `json:"name"`
	Self           string `json:"self"`
	Description    string `json:"description"`
	Private        bool   `json:"private"`
	Role           string `json:"role"`
	ProjectTypeKey string `json:"projectTypeKey"`
	Simplified     bool   `json:"simplified"`
}

type ProjectPage struct {
	PageOptions
	Values []Project `json:"values"`
	Total  int       `json:"total"`
	IsLast bool      `json:"isLast"`
}

func (c *Client) SearchProjects(ctx context.Context, query string, page PageOptions) (ProjectPage, error) {
	q := page.query()
	if query != "" {
		q.Set("query", query)
	}
	return requestJSON[ProjectPage](ctx, c, http.MethodGet, withQuery(rest+"/project/search", q), nil)
}

func (c *Client) GetProject(ctx context.Context, key string) (Project, error) {
	return requestJSON[Project](ctx, c, http.MethodGet, rest+"/project/"+url.PathEscape(key), nil)
}

func (c *Client) ProjectsByRepository(ctx context.Context, remote string) ([]Project, error) {
	result, err := requestJSON[struct{ Values []Project }](ctx, c, http.MethodGet, withQuery("/ticket/projects/by-repository", url.Values{"remote": {remote}}), nil)
	return result.Values, err
}

type IssueReference struct {
	ID   string `json:"id"`
	Key  string `json:"key"`
	Self string `json:"self"`
}

type AccountReference struct {
	AccountID   string `json:"accountId"`
	DisplayName string `json:"displayName"`
}

type NamedReference struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Document preserves rich-text nodes and attributes returned by Ticket.
type Document struct {
	Type    string            `json:"type"`
	Version json.Number       `json:"version"`
	Content []json.RawMessage `json:"content"`
}

type Attachment struct {
	ID       string `json:"id"`
	Filename string `json:"filename"`
	MIMEType string `json:"mimeType"`
	Size     int64  `json:"size"`
	Content  string `json:"content"`
}

type IssueLink struct {
	Type         struct{ Name string } `json:"type"`
	OutwardIssue IssueReference        `json:"outwardIssue"`
}

type Issue struct {
	IssueReference
	Fields IssueFields `json:"fields"`
	// TaskID is present when the issue was fetched by its stable task ID.
	TaskID string `json:"taskId,omitempty"`
}

// IssueFields may contain only the fields requested by the caller. Ticket can
// also return custom fields; use Request to read those without projection.
type IssueFields struct {
	Summary          string            `json:"summary"`
	Description      *Document         `json:"description"`
	Status           *NamedReference   `json:"status"`
	Priority         *NamedReference   `json:"priority"`
	IssueType        *NamedReference   `json:"issuetype"`
	Assignee         *AccountReference `json:"assignee"`
	Reporter         *AccountReference `json:"reporter"`
	Parent           *IssueReference   `json:"parent"`
	Project          *Project          `json:"project"`
	Resolution       *NamedReference   `json:"resolution"`
	Created          string            `json:"created"`
	Updated          string            `json:"updated"`
	Rank             int64             `json:"rank"`
	WorkReport       *WorkReport       `json:"workReport"`
	ActivityArchived *bool             `json:"activityArchived"`
	Attachments      []Attachment      `json:"attachment"`
	Links            []IssueLink       `json:"issuelinks"`
}

// IssueUpdate holds common editable fields. Nil leaves an optional field
// unchanged. For rich descriptions or custom fields, use Request.
type IssueUpdate struct {
	Summary     *string     `json:"summary,omitempty"`
	Description *string     `json:"description,omitempty"`
	Priority    *string     `json:"priority,omitempty"`
	IssueType   *string     `json:"issuetype,omitempty"`
	WorkReport  *WorkReport `json:"workReport,omitempty"`
}

type IssueCreate struct {
	Project     string
	Summary     string
	Description *string
	IssueType   *string
}

type IssueSearch struct {
	PageOptions
	JQL           string
	Fields        []string
	NextPageToken string
}

type IssuePage struct {
	Issues        []Issue `json:"issues"`
	IsLast        bool    `json:"isLast"`
	NextPageToken string  `json:"nextPageToken"`
}

func issuePath(key string) string { return rest + "/issue/" + url.PathEscape(key) }

func (c *Client) SearchIssues(ctx context.Context, opts IssueSearch) (IssuePage, error) {
	q := opts.PageOptions.query()
	q.Set("jql", opts.JQL)
	if len(opts.Fields) != 0 {
		q.Set("fields", strings.Join(opts.Fields, ","))
	}
	if opts.NextPageToken != "" {
		q.Set("nextPageToken", opts.NextPageToken)
	}
	return requestJSON[IssuePage](ctx, c, http.MethodGet, withQuery(rest+"/search/jql", q), nil)
}

func (c *Client) GetIssue(ctx context.Context, key string, fields ...string) (Issue, error) {
	q := url.Values{}
	if len(fields) != 0 {
		q.Set("fields", strings.Join(fields, ","))
	}
	return requestJSON[Issue](ctx, c, http.MethodGet, withQuery(issuePath(key), q), nil)
}

func (c *Client) CreateIssue(ctx context.Context, input IssueCreate) (IssueReference, error) {
	fields := struct {
		Project string `json:"project"`
		IssueUpdate
	}{Project: input.Project, IssueUpdate: IssueUpdate{Summary: &input.Summary, Description: input.Description, IssueType: input.IssueType}}
	return requestJSON[IssueReference](ctx, c, http.MethodPost, rest+"/issue", map[string]any{"fields": fields})
}

func (c *Client) UpdateIssue(ctx context.Context, key string, fields IssueUpdate) error {
	_, err := requestJSON[struct{}](ctx, c, http.MethodPut, issuePath(key), struct {
		Fields IssueUpdate `json:"fields"`
	}{Fields: fields})
	return err
}

// AssignIssue assigns the issue to an account. Pass nil to unassign it.
func (c *Client) AssignIssue(ctx context.Context, key string, accountID *string) error {
	_, err := requestJSON[struct{}](ctx, c, http.MethodPut, issuePath(key)+"/assignee", struct {
		AccountID *string `json:"accountId"`
	}{AccountID: accountID})
	return err
}

type Transition struct {
	ID   string         `json:"id"`
	Name string         `json:"name"`
	To   NamedReference `json:"to"`
}

// ListTransitions reports the status changes available for an issue.
func (c *Client) ListTransitions(ctx context.Context, key string) ([]Transition, error) {
	result, err := requestJSON[struct {
		Transitions []Transition `json:"transitions"`
	}](ctx, c, http.MethodGet, issuePath(key)+"/transitions", nil)
	return result.Transitions, err
}

func (c *Client) TransitionIssue(ctx context.Context, key, statusID string) error {
	_, err := requestJSON[struct{}](ctx, c, http.MethodPost, issuePath(key)+"/transitions", map[string]map[string]string{"transition": {"id": statusID}})
	return err
}

type Comment struct {
	ID      string            `json:"id"`
	Author  *AccountReference `json:"author"`
	Body    Document          `json:"body"`
	Created string            `json:"created"`
	Updated string            `json:"updated"`
}

type CommentPage struct {
	PageOptions
	Comments []Comment `json:"comments"`
	Total    int       `json:"total"`
}

func (c *Client) ListComments(ctx context.Context, key string, page PageOptions) (CommentPage, error) {
	return requestJSON[CommentPage](ctx, c, http.MethodGet, withQuery(issuePath(key)+"/comment", page.query()), nil)
}

func (c *Client) AddComment(ctx context.Context, key, text string) (Comment, error) {
	return requestJSON[Comment](ctx, c, http.MethodPost, issuePath(key)+"/comment", map[string]string{"body": text})
}
