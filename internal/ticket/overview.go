package ticket

import (
	"database/sql"
	"net/http"
	"time"
)

// Cloud exports can use a numeric time-zone offset without a colon.
func normalizedTime(column string) string {
	return "CASE WHEN substr(" + column + ",-5,1) IN ('+','-') THEN substr(" + column +
		",1,length(" + column + ")-2)||':'||substr(" + column + ",-2) ELSE " + column + " END"
}

const recordedActivity = "(i.updated<>i.created OR json_type(i.extra,'$.backlogSource') IS NULL)"
const overviewProjects = `WITH authorized(id,key,name,description,private,role) AS (` + projectSelect + `),
	visible AS (
		SELECT p.*,COALESCE(m.color,'') AS color FROM authorized p LEFT JOIN project_monitoring m ON m.project=p.id
		WHERE COALESCE(m.archived,0)=?
	)`

func (s *Server) projectOverview(w http.ResponseWriter, r *http.Request, a actor) error {
	// Backlog snapshots lack original timestamps. An untouched import does not count as activity.
	archived := r.URL.Query().Get("archived") == "true"
	query := overviewProjects + `,
	counts AS (
		SELECT i.project,
			COUNT(*) FILTER (WHERE i.status=1) AS todo,
			COUNT(*) FILTER (WHERE i.status=2) AS in_progress,
			COUNT(*) FILTER (WHERE i.status=3) AS done,
			COUNT(*) FILTER (WHERE json_extract(i.extra,'$.workReport.status')='blocked') AS blocked,
			COUNT(*) FILTER (WHERE json_extract(i.extra,'$.workReport.status')='rejected') AS rejected
		FROM visible p JOIN issues i ON i.project=p.id WHERE ` + activeIssue + ` GROUP BY i.project
	), activity AS (
		SELECT i.project,i.id,i.key,i.summary,
			strftime('%Y-%m-%dT%H:%M:%fZ',` + normalizedTime("i.updated") + `) AS updated
		FROM visible p JOIN issues i ON i.project=p.id
		WHERE i.updated LIKE '____-__-__%' AND ` + recordedActivity + ` AND ` + activeIssue + `
	), recent AS (
		SELECT project,key,summary,updated,
			ROW_NUMBER() OVER (PARTITION BY project ORDER BY updated DESC,id DESC) AS position
		FROM activity WHERE updated IS NOT NULL
	)
	SELECT p.id,p.key,p.name,p.description,p.private,p.role,p.color,
		COALESCE(c.todo,0),COALESCE(c.in_progress,0),COALESCE(c.done,0),COALESCE(c.blocked,0),COALESCE(c.rejected,0),
		COALESCE(r.key,''),COALESCE(r.summary,''),COALESCE(r.updated,''),
		(SELECT json_group_array(name) FROM project_documents WHERE project=p.id)
	FROM visible p LEFT JOIN counts c ON c.project=p.id
	LEFT JOIN recent r ON r.project=p.id AND r.position=1
	ORDER BY r.updated DESC,p.key`
	ctx := r.Context()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	values, err := list(ctx, tx, func(row *sql.Rows) (object, error) {
		var p project
		var todo, inProgress, done, blocked, rejected int
		var key, summary, updated, color, documents string
		if scanErr := row.Scan(&p.ID, &p.Key, &p.Name, &p.Description, &p.Private, &p.Role, &color,
			&todo, &inProgress, &done, &blocked, &rejected, &key, &summary, &updated, &documents); scanErr != nil {
			return nil, scanErr
		}
		var activity object
		if key != "" {
			activity = object{"key": key, "summary": summary, "updated": updated}
		}
		return object{"project": s.projectJSON(p), "todo": todo, "inProgress": inProgress, "done": done,
			"blocked": blocked, "rejected": rejected, "latestActivity": activity, "color": color, "documents": rawJSON(documents)}, nil
	}, query, a.Admin, a.ID, a.Admin, archived)
	if err != nil {
		return err
	}
	result := object{"values": values}
	if mode := r.URL.Query().Get("chart"); mode != "" {
		chart, chartErr := overviewChart(ctx, tx, a, mode, r.URL.Query().Get("range"), time.Now(), values, archived)
		if chartErr != nil {
			return chartErr
		}
		result["chart"] = chart
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	writeJSON(w, 200, result)
	return nil
}
