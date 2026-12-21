package ticket

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

type CloudSource struct{ Site, Project, Email, Token string }

type cloudImporter struct {
	client          *http.Client
	source          CloudSource
	bundle          importBundle
	accounts        map[string]bool
	stagingDir      string
	attachmentBytes int64
}

func ImportCloud(ctx context.Context, db *sql.DB, source CloudSource, preview bool) (ImportReport, error) {
	site, err := url.Parse(source.Site)
	if err != nil || site.Scheme != "https" || !strings.HasSuffix(strings.ToLower(site.Hostname()), ".atlassian.net") || site.User != nil || site.Port() != "" ||
		(site.Path != "" && site.Path != "/") || site.RawQuery != "" || site.Fragment != "" {
		return ImportReport{}, errors.New("Atlassian Cloud site must be an https://NAME.atlassian.net origin")
	}
	source.Site = "https://" + strings.ToLower(site.Hostname())
	source.Project = strings.ToUpper(strings.TrimSpace(source.Project))
	if !projectKey.MatchString(source.Project) {
		return ImportReport{}, errors.New("provide a source project key")
	}
	key := source.Site + "/" + source.Project
	previous, lookupErr := previousImport(ctx, db, key, preview)
	if !errors.Is(lookupErr, sql.ErrNoRows) {
		return previous, lookupErr
	}
	if source.Email == "" || source.Token == "" {
		return ImportReport{}, errors.New("provide a source project key, email and API token")
	}
	stagingDir, err := os.MkdirTemp("", "ticket-import-*")
	if err != nil {
		return ImportReport{}, err
	}
	defer os.RemoveAll(stagingDir)
	j := cloudImporter{
		client: &http.Client{Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		source: source, accounts: map[string]bool{}, stagingDir: stagingDir, bundle: importBundle{source: key, warnings: []string{
			"The imported project is private. Review project access and reconcile imported author identities before inviting users.",
		}},
	}
	if downloadErr := j.download(ctx); downloadErr != nil {
		return ImportReport{}, downloadErr
	}
	return storeImport(ctx, db, j.bundle, preview)
}
func (j *cloudImporter) get(ctx context.Context, path string, params url.Values) (io.ReadCloser, error) {
	u := j.source.Site + platform + path
	if len(params) > 0 {
		u += "?" + params.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, http.NoBody)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(j.source.Email, j.source.Token)
	res, err := j.client.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != 200 {
		_ = res.Body.Close()
		return nil, fmt.Errorf("Cloud GET %s returned %s", path, res.Status)
	}
	return res.Body, nil
}
func (j *cloudImporter) read(ctx context.Context, path string, query url.Values, data any) error {
	body, err := j.get(ctx, path, query)
	if err != nil {
		return err
	}
	defer body.Close()
	const limit = 16 << 20
	raw, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return err
	}
	if len(raw) > limit {
		return fmt.Errorf("Cloud response for %s exceeded the import size limit", path)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err = dec.Decode(data); err != nil {
		return fmt.Errorf("Cloud GET %s: %w", path, err)
	}
	return nil
}

func (j *cloudImporter) stageAttachment(ctx context.Context, attachmentID string, limit int64) (stagedPath string, size int64, err error) {
	body, err := j.get(ctx, "/attachment/content/"+attachmentID, url.Values{"redirect": {"false"}})
	if err != nil {
		return "", 0, err
	}
	defer body.Close()
	file, err := os.CreateTemp(j.stagingDir, "attachment-*")
	if err != nil {
		return "", 0, err
	}
	stagedPath = file.Name()
	size, copyErr := io.Copy(file, io.LimitReader(body, limit+1))
	closeErr := file.Close()
	if copyErr == nil && size > limit {
		copyErr = errors.New("Cloud attachment exceeded the import size limit")
	}
	if stageErr := errors.Join(copyErr, closeErr); stageErr != nil {
		_ = os.Remove(stagedPath)
		return "", 0, stageErr
	}
	return stagedPath, size, nil
}

type cloudUser struct{ AccountID, EmailAddress, DisplayName string }

func (j *cloudImporter) person(user cloudUser) string {
	if user.AccountID == "" {
		return ""
	}
	if !j.accounts[user.AccountID] {
		j.accounts[user.AccountID] = true
		j.bundle.accounts = append(j.bundle.accounts, importAccount{user.AccountID, user.EmailAddress, user.DisplayName})
	}
	return user.AccountID
}

type cloudIssue struct {
	ID, Key string
	Fields  map[string]json.RawMessage
}

func decodeField[T any](fields map[string]json.RawMessage, key string) T {
	var value T
	_ = json.Unmarshal(fields[key], &value)
	return value
}
func (j *cloudImporter) download(ctx context.Context) error {
	var p struct{ ID, Key, Name, Description string }
	if err := j.read(ctx, "/project/"+j.source.Project, nil, &p); err != nil {
		return err
	}
	if p.ID == "" || p.Key != j.source.Project {
		return errors.New("The cloud API returned an unexpected project")
	}
	j.bundle.projects = []importProject{{source: p.ID, key: p.Key, name: p.Name, description: p.Description, private: true}}
	query := url.Values{"jql": {"project = " + p.Key + " ORDER BY Rank ASC"}, "maxResults": {"50"}, "fields": {"*all"}}
	seen := map[string]bool{}
	for {
		var data struct {
			Issues        []cloudIssue
			IsLast        bool
			NextPageToken string
		}
		if err := j.read(ctx, "/search/jql", query, &data); err != nil {
			return err
		}
		for _, item := range data.Issues {
			if err := j.issue(ctx, p.ID, item); err != nil {
				return fmt.Errorf("import %s: %w", item.Key, err)
			}
		}
		if data.IsLast || data.NextPageToken == "" {
			break
		}
		if seen[data.NextPageToken] {
			return errors.New("The cloud API repeated a search pagination token")
		}
		seen[data.NextPageToken] = true
		query.Set("nextPageToken", data.NextPageToken)
	}
	return nil
}
func (j *cloudImporter) issue(ctx context.Context, project string, source cloudIssue) error {
	if !issueKey.MatchString(source.Key) || number(source.ID) < 1 {
		return errors.New("The cloud API returned an invalid issue ID or key")
	}
	f := source.Fields
	if security := string(f["security"]); security != "" && security != "null" {
		j.bundle.warnings = append(j.bundle.warnings, source.Key+": skipped because it has an issue security level")
		return nil
	}
	type named struct{ Name string }
	status := decodeField[struct {
		Name           string
		StatusCategory struct{ Key string }
	}](f, "status")
	n := 1
	switch status.StatusCategory.Key {
	case "indeterminate":
		n = 2
	case "done":
		n = 3
	}
	kind := decodeField[struct {
		Name    string
		Subtask bool
	}](f, "issuetype")
	name := importType(kind.Name)
	if kind.Subtask {
		name = "Subtask"
	}
	extra := object{"ticketSource": object{"sourceIssueId": source.ID, "status": status.Name}}
	for field, value := range f {
		if strings.HasPrefix(field, "customfield_") || field == "labels" || field == "components" || field == "fixVersions" || field == "timetracking" {
			extra[field] = value
		}
	}
	desc := string(f["description"])
	if !json.Valid([]byte(desc)) {
		desc = "null"
	}
	var parent struct{ Key string }
	_ = json.Unmarshal(f["parent"], &parent)
	j.bundle.issues = append(j.bundle.issues, importIssue{
		source: source.Key, key: source.Key, project: project, summary: decodeField[string](f, "summary"), description: desc, kind: name,
		priority: importPriority(decodeField[named](f, "priority").Name), status: n, assignee: j.person(decodeField[cloudUser](f, "assignee")),
		reporter: j.person(decodeField[cloudUser](f, "reporter")), parent: parent.Key, created: decodeField[string](f, "created"),
		updated: decodeField[string](f, "updated"), extra: jsonText(extra),
	})
	for _, l := range decodeField[[]struct {
		Type                      struct{ Name, Outward, Inward string }
		OutwardIssue, InwardIssue struct{ Key string }
	}](f, "issuelinks") {
		if l.OutwardIssue.Key != "" {
			j.bundle.links = append(j.bundle.links, importLink{source.Key, l.OutwardIssue.Key, l.Type.Outward})
		}
		if l.InwardIssue.Key != "" {
			j.bundle.links = append(j.bundle.links, importLink{l.InwardIssue.Key, source.Key, l.Type.Outward})
		}
	}
	const maxAttachment = 32 << 20
	for _, item := range decodeField[[]struct {
		ID, Filename, MimeType string
		Size                   int64
	}](f, "attachment") {
		if number(item.ID) < 1 {
			return errors.New("The cloud API returned an invalid attachment ID")
		}
		remaining := int64(256<<20) - j.attachmentBytes
		if item.Size > maxAttachment || item.Size > remaining || remaining <= 0 {
			j.bundle.warnings = append(j.bundle.warnings, source.Key+": skipped oversized attachment "+item.Filename)
			continue
		}
		path, size, err := j.stageAttachment(ctx, item.ID, min(maxAttachment, remaining))
		if err != nil {
			return err
		}
		j.attachmentBytes += size
		j.bundle.attachments = append(j.bundle.attachments, importAttachment{source.Key, item.Filename, item.MimeType, path})
	}
	resource := "/issue/" + source.ID
	if err := j.paged(ctx, resource+"/comment", "comments", func(value json.RawMessage) error {
		var c struct {
			Author     cloudUser
			Body       json.RawMessage
			Created    string
			Visibility *struct{}
		}
		if err := json.Unmarshal(value, &c); err != nil {
			return err
		}
		if c.Visibility != nil {
			j.bundle.warnings = append(j.bundle.warnings, source.Key+": skipped a restricted comment")
			return nil
		}
		if !json.Valid(c.Body) {
			return errors.New("invalid comment content")
		}
		j.bundle.comments = append(j.bundle.comments, importComment{source.Key, j.person(c.Author), string(c.Body), c.Created})
		return nil
	}); err != nil {
		return err
	}
	return j.paged(ctx, resource+"/changelog", "values", func(value json.RawMessage) error {
		var h struct {
			Author  cloudUser
			Items   json.RawMessage
			Created string
		}
		if err := json.Unmarshal(value, &h); err != nil {
			return err
		}
		if !json.Valid(h.Items) {
			return errors.New("invalid cloud changelog content")
		}
		j.bundle.history = append(j.bundle.history, importHistory{source.Key, j.person(h.Author), string(h.Items), h.Created})
		return nil
	})
}
func (j *cloudImporter) paged(ctx context.Context, path, property string, each func(json.RawMessage) error) error {
	for offset := 0; ; {
		var payload map[string]json.RawMessage
		if err := j.read(ctx, path, url.Values{"startAt": {id(int64(offset))}, "maxResults": {"100"}}, &payload); err != nil {
			return err
		}
		var items []json.RawMessage
		if err := json.Unmarshal(payload[property], &items); err != nil {
			return err
		}
		for _, item := range items {
			if err := each(item); err != nil {
				return err
			}
		}
		offset += len(items)
		var total int
		var last bool
		_ = json.Unmarshal(payload["total"], &total)
		_ = json.Unmarshal(payload["isLast"], &last)
		if last || len(items) == 0 || total > 0 && offset >= total {
			return nil
		}
	}
}
