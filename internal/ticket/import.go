package ticket

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

type ImportReport struct {
	Source                                                                         string
	Projects, Issues, Accounts, Comments, History, Links, Attachments, Memberships int
	DryRun, AlreadyImported                                                        bool
	Warnings                                                                       []string
}
type importAccount struct{ id, email, name string }
type importProject struct {
	source, key, name, description string
	private                        bool
	sequence                       int64
}
type importIssue struct {
	source, key, project, summary, description, kind, priority, assignee, reporter, parent, created, updated, extra string
	status                                                                                                          int
}
type importComment struct{ issue, author, body, created string }
type importHistory struct{ issue, author, items, created string }
type importLink struct{ issue, target, kind string }
type importMembership struct{ project, account, role string }
type importAttachment struct {
	issue, name, mime, path string
}
type importBundle struct {
	source      string
	accounts    []importAccount
	projects    []importProject
	issues      []importIssue
	comments    []importComment
	history     []importHistory
	links       []importLink
	memberships []importMembership
	attachments []importAttachment
	warnings    []string
}

var dryRun = errors.New("rollback import rehearsal")
var issueKey = regexp.MustCompile(`^[A-Z][A-Z0-9]*(?:-[A-Z]+)?-\d+$`)

func previousImport(ctx context.Context, db queryer, source string, preview bool) (ImportReport, error) {
	var report ImportReport
	var previous string
	if err := db.QueryRowContext(ctx, "SELECT report FROM imports WHERE source=?", source).Scan(&previous); err != nil {
		return report, err
	}
	if err := json.Unmarshal([]byte(previous), &report); err != nil {
		return report, err
	}
	report.AlreadyImported, report.DryRun = true, preview
	return report, nil
}

func storeImport(ctx context.Context, db *sql.DB, b importBundle, preview bool) (ImportReport, error) {
	report := ImportReport{Source: b.source, DryRun: preview, Warnings: b.warnings}
	err := transaction(ctx, db, func(tx *sql.Tx) error {
		previous, lookupErr := previousImport(ctx, tx, b.source, preview)
		if lookupErr == nil {
			report = previous
			return nil
		}
		if !errors.Is(lookupErr, sql.ErrNoRows) {
			return lookupErr
		}
		people := map[string]string{}
		for _, a := range b.accounts {
			if a.id == "" || people[a.id] != "" {
				continue
			}
			key := "import-" + digest(b.source+"\n"+a.id)
			_, err := tx.ExecContext(ctx, "INSERT INTO accounts(id,email,name,state) VALUES(?,?,?,'imported') ON CONFLICT(id) DO NOTHING", key, a.email, a.name)
			if err != nil {
				return err
			}
			people[a.id] = key
			report.Accounts++
		}
		projectIDs := map[string]int64{}
		for _, p := range b.projects {
			if !projectKey.MatchString(p.key) {
				return fmt.Errorf("unsupported imported project key %q", p.key)
			}
			var conflict bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM projects WHERE key=?)", p.key).Scan(&conflict); err != nil {
				return err
			}
			if conflict {
				return fmt.Errorf("project key %s already exists", p.key)
			}
			n, err := insertProject(ctx, tx, p.key, p.name, p.description, p.private, "")
			if err != nil {
				return err
			}
			projectIDs[p.source] = n
			report.Projects++
			if _, err := tx.ExecContext(ctx, "UPDATE projects SET sequence=? WHERE id=?", p.sequence, n); err != nil {
				return err
			}
		}
		for _, m := range b.memberships {
			if projectIDs[m.project] == 0 || people[m.account] == "" {
				continue
			}
			_, err := tx.ExecContext(ctx, "INSERT INTO members(project,account,role) VALUES(?,?,?)", projectIDs[m.project], people[m.account], m.role)
			if err != nil {
				return err
			}
			report.Memberships++
		}
		keys := map[string]int64{}
		projects := map[string]int64{}
		rank := map[int64]int{}
		for _, i := range b.issues {
			p := projectIDs[i.project]
			if p == 0 || !issueKey.MatchString(i.key) {
				return fmt.Errorf("invalid project or key for imported issue %q", i.key)
			}
			if keys[i.source] != 0 {
				return fmt.Errorf("duplicate source issue %s", i.source)
			}
			rank[p]++
			var n int64
			err := tx.QueryRowContext(ctx, `INSERT INTO issues(key,project,summary,description,kind,status,priority,assignee,reporter,rank,created,updated,extra)
				VALUES(?,?,?,?,?,?,?,NULLIF(?,''),NULLIF(?,''),?,?,?,?) RETURNING id`,
				i.key, p, i.summary, i.description, i.kind, i.status, i.priority, people[i.assignee], people[i.reporter], rank[p], i.created, i.updated, i.extra).Scan(&n)
			if err != nil {
				return fmt.Errorf("import %s: %w", i.key, err)
			}
			keys[i.source], projects[i.source] = n, p
			report.Issues++
			suffix := i.key[strings.LastIndexByte(i.key, '-')+1:]
			sequence, err := strconv.ParseInt(suffix, 10, 64)
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, "UPDATE projects SET sequence=max(sequence,?) WHERE id=?", sequence, p); err != nil {
				return err
			}
		}
		for _, i := range b.issues {
			if i.parent == "" {
				continue
			}
			if keys[i.parent] == 0 || projects[i.source] != projects[i.parent] || i.parent == i.source {
				report.Warnings = append(report.Warnings, i.key+": parent is unavailable in its project")
				continue
			}
			var cycle bool
			if err := tx.QueryRowContext(ctx, `WITH RECURSIVE chain(id,parent) AS (SELECT id,parent FROM issues WHERE id=? UNION
				SELECT i.id,i.parent FROM issues i JOIN chain c ON c.parent=i.id) SELECT EXISTS(SELECT 1 FROM chain WHERE id=?)`, keys[i.parent], keys[i.source]).Scan(&cycle); err != nil {
				return err
			}
			if cycle {
				report.Warnings = append(report.Warnings, i.key+": cyclic parent skipped")
				continue
			}
			if _, err := tx.ExecContext(ctx, "UPDATE issues SET parent=? WHERE id=?", keys[i.parent], keys[i.source]); err != nil {
				return err
			}
		}
		for _, c := range b.comments {
			if keys[c.issue] == 0 {
				continue
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO comments(issue,author,body,created) VALUES(?,NULLIF(?,''),?,?)", keys[c.issue], people[c.author], c.body, c.created); err != nil {
				return err
			}
			report.Comments++
		}
		for _, h := range b.history {
			if keys[h.issue] == 0 {
				continue
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO history(issue,author,created,items) VALUES(?,NULLIF(?,''),?,?)", keys[h.issue], people[h.author], h.created, h.items); err != nil {
				return err
			}
			report.History++
		}
		for _, l := range b.links {
			if keys[l.issue] == 0 || keys[l.target] == 0 {
				report.Warnings = append(report.Warnings, l.issue+": link target "+l.target+" is outside this import")
				continue
			}
			result, err := tx.ExecContext(ctx, "INSERT INTO links(issue,target,kind) VALUES(?,?,?) ON CONFLICT DO NOTHING", keys[l.issue], keys[l.target], l.kind)
			if err != nil {
				return err
			}
			count, err := result.RowsAffected()
			if err != nil {
				return err
			}
			report.Links += int(count)
		}
		for _, a := range b.attachments {
			if keys[a.issue] == 0 {
				continue
			}
			data, err := os.ReadFile(a.path) // #nosec G304 -- The path comes from the private import staging directory.
			if err != nil {
				return err
			}
			if _, writeErr := tx.ExecContext(ctx, "INSERT INTO attachments(issue,filename,mime,data) VALUES(?,?,?,?)", keys[a.issue], a.name, a.mime, data); writeErr != nil {
				return writeErr
			}
			report.Attachments++
		}
		if preview {
			return dryRun
		}
		_, saveErr := tx.ExecContext(ctx, "INSERT INTO imports(source,imported,report) VALUES(?,?,?)", b.source, now(), jsonText(report))
		return saveErr
	})
	if errors.Is(err, dryRun) {
		err = nil
	}
	return report, err
}

func asADF(text string) string { doc, _ := adf(text); return doc }
func importType(value string) string {
	if strings.EqualFold(value, "Sub-task") {
		return "Subtask"
	}
	if name, err := selectName(value, issueTypes); err == nil {
		return name
	}
	if value == "" {
		return "Task"
	}
	return value
}
func importPriority(value string) string {
	if name, err := selectName(value, priorities); err == nil {
		return name
	}
	if value == "" {
		return "Medium"
	}
	return value
}

func ImportTicket(ctx context.Context, dest *sql.DB, path string, preview bool) (ImportReport, error) {
	sourcePath, err := filepath.Abs(path)
	if err != nil {
		return ImportReport{}, err
	}
	u := url.URL{Scheme: "file", Path: sourcePath}
	source, err := sql.Open("sqlite", u.String()+"?mode=ro&_pragma=query_only(1)")
	if err != nil {
		return ImportReport{}, err
	}
	defer source.Close()
	b := importBundle{source: "ticket", warnings: []string{
		"Imported Ticket identities require administrator review before accounts or project access are granted.",
		"Native releases, agents, time entries, documents and workflow rules require separate export. Original issue stage and state are stored in the imported issue metadata.",
	}}
	tx, err := source.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return ImportReport{}, err
	}
	defer func() { _ = tx.Rollback() }()
	columns, err := list(ctx, tx, func(row *sql.Rows) ([2]string, error) {
		var column [2]string
		scanErr := row.Scan(&column[0], &column[1])
		return column, scanErr
	}, `SELECT s.name,c.name FROM sqlite_schema s JOIN pragma_table_info(s.name) c WHERE s.type='table'`)
	if err != nil {
		return ImportReport{}, err
	}
	schema := map[string]map[string]bool{}
	for _, column := range columns {
		if schema[column[0]] == nil {
			schema[column[0]] = map[string]bool{}
		}
		schema[column[0]][column[1]] = true
	}
	column := func(table, name, fallback string) string {
		if schema[table][name] {
			return table + "." + name
		}
		return fallback
	}
	tickets := "tickets"
	if schema[tickets] == nil {
		tickets = "tasks"
	}
	if schema[tickets] == nil || schema["projects"] == nil || schema["users"] == nil {
		return ImportReport{}, errors.New("source does not contain a Ticket database schema")
	}
	ticketColumn := func(name, fallback string) string { return column(tickets, name, fallback) }
	ticketID := ticketColumn("ticket_id", tickets+".task_id")
	b.projects, err = list(ctx, tx, func(row *sql.Rows) (importProject, error) {
		var p importProject
		var visibility string
		scanErr := row.Scan(&p.source, &p.key, &p.name, &p.description, &visibility, &p.sequence)
		p.private = visibility != "public"
		p.key = strings.ToUpper(p.key)
		return p, scanErr
	}, "SELECT project_id,prefix,title,"+column("projects", "description", "''")+","+
		column("projects", "visibility", "'private'")+","+column("projects", "ticket_sequence", "0")+" FROM projects ORDER BY project_id")
	if err != nil {
		return ImportReport{}, fmt.Errorf("read Ticket projects: %w", err)
	}
	accountRefs := map[string]string{}
	b.accounts, err = list(ctx, tx, func(row *sql.Rows) (importAccount, error) {
		var a importAccount
		var username string
		scanErr := row.Scan(&a.id, &a.email, &a.name, &username)
		if a.name == "" {
			a.name = username
		}
		accountRefs[username] = a.id
		accountRefs[a.id] = a.id
		return a, scanErr
	}, "SELECT user_id,"+column("users", "email", "''")+","+column("users", "display_name", "username")+",username FROM users ORDER BY user_id")
	if err != nil {
		return ImportReport{}, err
	}
	if schema["project_members"] != nil {
		b.memberships, err = list(ctx, tx, func(row *sql.Rows) (importMembership, error) {
			var m importMembership
			scanErr := row.Scan(&m.project, &m.account, &m.role)
			switch strings.ToLower(m.role) {
			case "admin", "owner":
				m.role = "admin"
			case "viewer", "reader":
				m.role = "viewer"
			default:
				m.role = "member"
			}
			return m, scanErr
		}, "SELECT project_id,user_id,role FROM project_members")
		if err != nil {
			return ImportReport{}, err
		}
	}
	labels := "'[]'"
	if schema["ticket_labels"]["ticket_id"] && schema["labels"]["label_id"] {
		labels = "(SELECT json_group_array(l.name) FROM ticket_labels tl JOIN labels l ON l.label_id=tl.label_id WHERE tl.ticket_id=" + ticketID + ")"
	}
	ticketQuery := "SELECT " + strings.Join([]string{
		ticketID, "project_id", "COALESCE(" + ticketColumn("parent_id", "NULL") + ",'')", "type", "title",
		ticketColumn("description", "''"), ticketColumn("stage", "''"), ticketColumn("state", "''"),
		ticketColumn("priority", "3"), ticketColumn("estimate_effort", "0"), ticketColumn("assignee", "''"),
		"COALESCE(" + ticketColumn("created_by", "NULL") + ",'')", ticketColumn("draft", "0"), ticketColumn("complete", "0"),
		ticketColumn("archived", "0"), ticketColumn("created_at", "CURRENT_TIMESTAMP"), ticketColumn("updated_at", "CURRENT_TIMESTAMP"),
		"COALESCE(" + ticketColumn("release_id", "NULL") + ",'')", labels,
	}, ",") + " FROM " + tickets + " WHERE " + ticketColumn("deleted", "0") + "=0 ORDER BY project_id," + ticketColumn("sort_order", ticketID) + "," + ticketID
	b.issues, err = list(ctx, tx, func(row *sql.Rows) (importIssue, error) {
		var i importIssue
		var stage, state string
		var draft, complete, archived bool
		var priority, estimate int
		var release, labels string
		scanErr := row.Scan(&i.source, &i.project, &i.parent, &i.kind, &i.summary, &i.description, &stage, &state, &priority, &estimate, &i.assignee, &i.reporter, &draft, &complete, &archived, &i.created, &i.updated, &release, &labels)
		i.key = strings.ToUpper(i.source)
		i.kind = importType(i.kind)
		i.assignee = accountRefs[i.assignee]
		i.reporter = accountRefs[i.reporter]
		i.priority = importPriority(id(int64(priority)))
		i.description = asADF(i.description)
		i.status = 1
		switch {
		case complete:
			i.status = 3
		case !draft && (state == "active" || state == "success" || state == "fail"):
			i.status = 2
		}
		i.extra = jsonText(object{"storyPoints": estimate, "labels": rawJSON(labels), "ticketSource": object{"ticketId": i.source, "stage": stage, "state": state, "draft": draft, "archived": archived, "releaseId": release}})
		return i, scanErr
	}, ticketQuery)
	if err != nil {
		return ImportReport{}, fmt.Errorf("read Ticket issues: %w", err)
	}
	if schema["comments"] != nil {
		b.comments, err = list(ctx, tx, func(row *sql.Rows) (importComment, error) {
			var c importComment
			scanErr := row.Scan(&c.issue, &c.author, &c.body, &c.created)
			c.body = asADF(c.body)
			return c, scanErr
		}, "SELECT "+column("comments", "item_id", "task_id")+",user_id,comment,created_at FROM comments ORDER BY id")
		if err != nil {
			return ImportReport{}, err
		}
	}
	historyTable := "ticket_history"
	if schema[historyTable] == nil {
		historyTable = "history_events"
	}
	if schema[historyTable] != nil {
		historyID := column(historyTable, "ticket_id", historyTable+".task_id")
		b.history, err = list(ctx, tx, func(row *sql.Rows) (importHistory, error) {
			var h importHistory
			var name, payload string
			scanErr := row.Scan(&h.issue, &h.author, &name, &payload, &h.created)
			h.items = jsonText([]object{{"field": name, "toString": payload}})
			return h, scanErr
		}, "SELECT "+historyID+",COALESCE(created_by,''),event_type,payload,created_at FROM "+historyTable+" WHERE "+historyID+" IS NOT NULL ORDER BY id")
		if err != nil {
			return ImportReport{}, err
		}
	}
	if schema["dependencies"] != nil {
		b.links, err = list(ctx, tx, func(row *sql.Rows) (importLink, error) {
			var l importLink
			scanErr := row.Scan(&l.issue, &l.target)
			l.kind = "Depends on"
			return l, scanErr
		}, "SELECT "+column("dependencies", "ticket_id", "task_id")+",depends_on FROM dependencies")
		if err != nil {
			return ImportReport{}, err
		}
	}
	if commitErr := tx.Commit(); commitErr != nil {
		return ImportReport{}, commitErr
	}
	return storeImport(ctx, dest, b, preview)
}
