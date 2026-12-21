package ticket

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

var jqlToken = regexp.MustCompile(`^\s*(?:"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|!=|!~|<=|>=|[=~<>,()]|[A-Za-z0-9_@.\-:]+)`)

type jqlQuery struct {
	where, order string
	args         []any
}
type jqlParser struct {
	tokens []string
	at     int
	args   []any
	actor  string
	depth  int
}

func (p *jqlParser) peek() string {
	if p.at == len(p.tokens) {
		return ""
	}
	return p.tokens[p.at]
}
func (p *jqlParser) take() string {
	v := p.peek()
	if v != "" {
		p.at++
	}
	return v
}
func (p *jqlParser) accept(value string) bool {
	if strings.EqualFold(p.peek(), value) {
		p.at++
		return true
	}
	return false
}
func parseJQL(source, actor string) (jqlQuery, error) {
	if len(source) > 8192 {
		return jqlQuery{}, bad("The query is too long")
	}
	p := jqlParser{actor: actor}
	for text := strings.TrimSpace(source); text != ""; {
		match := jqlToken.FindString(text)
		if match == "" {
			return jqlQuery{}, bad("Unexpected query near " + text)
		}
		p.tokens = append(p.tokens, strings.TrimSpace(match))
		text = strings.TrimSpace(text[len(match):])
	}
	q := jqlQuery{where: "1=1", order: "i.rank ASC,i.id ASC"}
	if p.peek() != "" && !strings.EqualFold(p.peek(), "order") {
		where, err := p.expression("or")
		if err != nil {
			return q, err
		}
		q.where = where
	}
	if p.accept("order") {
		if !p.accept("by") {
			return q, bad("Expected ORDER BY")
		}
		parts := []string{}
		for {
			name := strings.ToLower(p.take())
			field, ok := jqlFields[name]
			if !ok {
				return q, bad("Unsupported query sort field " + name)
			}
			direction := "ASC"
			if p.accept("desc") {
				direction = "DESC"
			} else {
				p.accept("asc")
			}
			parts = append(parts, field+" "+direction)
			if !p.accept(",") {
				break
			}
		}
		q.order = strings.Join(append(parts, "i.id ASC"), ",")
	}
	if p.peek() != "" {
		return q, bad("Unexpected query token " + p.peek())
	}
	q.args = p.args
	return q, nil
}

func (p *jqlParser) expression(level string) (string, error) {
	switch level {
	case "or", "and":
		next := "and"
		if level == "and" {
			next = "primary"
		}
		terms := []string{}
		for {
			value, err := p.expression(next)
			if err != nil {
				return "", err
			}
			terms = append(terms, value)
			if !p.accept(level) {
				break
			}
		}
		return "(" + strings.Join(terms, " "+strings.ToUpper(level)+" ") + ")", nil
	default:
		if p.depth >= 32 {
			return "", bad("The query is nested too deeply")
		}
		p.depth++
		defer func() { p.depth-- }()
		if p.accept("not") {
			v, err := p.expression("primary")
			return "(NOT " + v + ")", err
		}
		if p.accept("(") {
			v, err := p.expression("or")
			if err != nil {
				return "", err
			}
			if !p.accept(")") {
				return "", bad("Expected closing parenthesis")
			}
			return v, nil
		}
		return p.condition()
	}
}

const descriptionText = "i.description_text"

var jqlFields = map[string]string{
	"project": "p.key", "key": "i.key", "issuekey": "i.key", "id": "i.id", "summary": "i.summary", "description": descriptionText,
	"text": "(i.summary || ' ' || COALESCE(" + descriptionText + ",''))", "status": "i.status", "issuetype": "i.kind", "type": "i.kind", "priority": "i.priority",
	"assignee": "i.assignee", "reporter": "i.reporter", "parent": "par.key", "sprint": "i.sprint", "rank": "i.rank", "created": "i.created", "updated": "i.updated",
}

func (p *jqlParser) value() (string, error) {
	raw := p.take()
	if raw == "" || len(raw) == 1 && strings.ContainsRune("(),=~<>", rune(raw[0])) {
		return "", bad("Expected query field value")
	}
	if strings.EqualFold(raw, "currentUser") && p.accept("(") {
		if !p.accept(")") {
			return "", bad("Expected currentUser()")
		}
		return p.actor, nil
	}
	if raw[0] == '"' {
		v, err := strconv.Unquote(raw)
		if err != nil {
			return "", bad("Invalid quoted query value")
		}
		return v, nil
	}
	if raw[0] == '\'' {
		return strings.NewReplacer("\\'", "'", "\\\\", "\\").Replace(raw[1 : len(raw)-1]), nil
	}
	return raw, nil
}
func (p *jqlParser) condition() (string, error) {
	name := strings.ToLower(p.take())
	field, ok := jqlFields[name]
	if !ok {
		return "", bad("Unsupported query field " + name)
	}
	op := strings.ToLower(p.take())
	var values []string
	switch op {
	case "is":
		not := p.accept("not")
		if !p.accept("empty") && !p.accept("null") {
			return "", bad("Expected IS EMPTY or IS NOT EMPTY")
		}
		if not {
			return "(" + field + " IS NOT NULL)", nil
		}
		return "(" + field + " IS NULL)", nil
	case "not", "in":
		if op == "not" {
			if !p.accept("in") {
				return "", bad("Expected NOT IN")
			}
			op = "not in"
		}
		if !p.accept("(") {
			return "", bad("Expected a query value list")
		}
		for {
			v, err := p.value()
			if err != nil {
				return "", err
			}
			values = append(values, v)
			if !p.accept(",") {
				break
			}
		}
		if !p.accept(")") {
			return "", bad("Expected closing parenthesis after query values")
		}
	case "=", "!=", "~", "!~", "<", ">", "<=", ">=":
		v, err := p.value()
		if err != nil {
			return "", err
		}
		values = []string{v}
	default:
		return "", bad("Unsupported query operator " + op)
	}
	var expr string
	comparison := field
	switch name {
	case "id", "sprint", "rank", "status":
	default:
		comparison += " COLLATE NOCASE"
	}
	switch op {
	case "~", "!~":
		expr = "instr(lower(" + field + "),lower(?))"
		if op == "~" {
			expr += ">0"
		} else {
			expr += "=0"
		}
	case "in", "not in":
		expr = comparison + " " + op + " (" + strings.TrimSuffix(strings.Repeat("?,", len(values)), ",") + ")"
	default:
		expr = comparison + " " + op + " ?"
	}
	for _, v := range values {
		switch name {
		case "status":
			n := number(v)
			for k, status := range statusNames {
				if k > 0 && strings.EqualFold(v, status) {
					n = int64(k)
					break
				}
			}
			if n < 1 || n > 3 {
				return "", bad("Unknown status " + v)
			}
			p.args = append(p.args, n)
		case "id", "sprint", "rank":
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				return "", bad("Expected numeric query value for " + name)
			}
			p.args = append(p.args, n)
		default:
			p.args = append(p.args, v)
		}
	}
	return "(" + expr + ")", nil
}

const issueVisibility = ` LEFT JOIN members m ON m.project=p.id AND m.account=? WHERE (? OR p.private=0 OR m.account IS NOT NULL)`

func (s *Server) queryIssues(ctx context.Context, a actor, q jqlQuery, where string, args []any, start, limit int) ([]issue, error) {
	params := []any{a.ID, a.Admin}
	params = append(params, q.args...)
	params = append(params, args...)
	params = append(params, limit, start)
	return list(ctx, s.db, func(row *sql.Rows) (issue, error) { return scanIssue(row) },
		"SELECT "+issueColumns+issueFrom+issueVisibility+" AND ("+q.where+")"+where+" ORDER BY "+q.order+" LIMIT ? OFFSET ?", params...)
}
func (s *Server) search(w http.ResponseWriter, r *http.Request, a actor) error {
	start, limit, err := page(r, 100)
	if err != nil {
		return err
	}
	var in struct {
		JQL                 string
		Fields              []string
		StartAt, MaxResults int
		NextPageToken       string
	}
	q := r.URL.Query()
	in.JQL, in.Fields, in.StartAt, in.MaxResults, in.NextPageToken = q.Get("jql"), fieldQuery(r), start, limit, q.Get("nextPageToken")
	if r.Method == "POST" {
		if checkErr := readJSON(w, r, &in); checkErr != nil {
			return checkErr
		}
	}
	if in.StartAt < 0 || in.MaxResults < 1 {
		return bad("Invalid search page size or offset")
	}
	in.MaxResults = min(in.MaxResults, 100)
	if in.NextPageToken != "" {
		token, decodeErr := base64.RawURLEncoding.DecodeString(in.NextPageToken)
		if decodeErr != nil {
			return bad("Invalid nextPageToken")
		}
		var k struct {
			Offset int
			Query  string
		}
		if parseErr := json.Unmarshal(token, &k); parseErr != nil || k.Offset < 0 || k.Query != digest(in.JQL) {
			return bad("Invalid nextPageToken for this query")
		}
		in.StartAt = k.Offset
	}
	query, err := parseJQL(in.JQL, a.ID)
	if err != nil {
		return err
	}
	items, err := s.queryIssues(r.Context(), a, query, "", nil, in.StartAt, in.MaxResults+1)
	if err != nil {
		return err
	}
	last := len(items) <= in.MaxResults
	out := []object{}
	for _, item := range items[:min(len(items), in.MaxResults)] {
		out = append(out, s.issueJSON(item, in.Fields))
	}
	result := object{"issues": out, "isLast": last}
	if r.URL.Path == platform+"/search" {
		var total int
		params := append([]any{a.ID, a.Admin}, query.args...)
		if queryErr := s.db.QueryRowContext(r.Context(), "SELECT COUNT(*)"+issueFrom+issueVisibility+" AND ("+query.where+")", params...).Scan(&total); queryErr != nil { // #nosec G202 -- The parser emits fixed SQL expressions and binds every value as an argument.
			return queryErr
		}
		result["startAt"], result["maxResults"], result["total"] = in.StartAt, in.MaxResults, total
	} else if !last {
		body := jsonText(object{"Offset": in.StartAt + len(out), "Query": digest(in.JQL)})
		result["nextPageToken"] = base64.RawURLEncoding.EncodeToString([]byte(body))
	}
	writeJSON(w, 200, result)
	return nil
}
