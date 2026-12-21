package ticket

import (
	"database/sql"
	"net/http"
)

func (s *Server) projectOverview(w http.ResponseWriter, r *http.Request, a actor) error {
	// Backlog snapshots lack original timestamps. An untouched import does not count as activity.
	const query = `WITH visible(id,key,name,description,private,role) AS (` + projectSelect + `),
	counts AS (
		SELECT i.project,
			COUNT(*) FILTER (WHERE i.status=1) AS todo,
			COUNT(*) FILTER (WHERE i.status=2) AS in_progress,
			COUNT(*) FILTER (WHERE i.status=3) AS done
		FROM visible p JOIN issues i ON i.project=p.id GROUP BY i.project
	), activity AS (
		SELECT i.project,i.id,i.key,i.summary,
			strftime('%Y-%m-%dT%H:%M:%fZ',CASE WHEN substr(i.updated,-5,1) IN ('+','-')
				THEN substr(i.updated,1,length(i.updated)-2)||':'||substr(i.updated,-2)
				ELSE i.updated END) AS updated
		FROM visible p JOIN issues i ON i.project=p.id
		WHERE i.updated LIKE '____-__-__%' AND (i.updated<>i.created OR json_type(i.extra,'$.backlogSource') IS NULL)
	), recent AS (
		SELECT project,key,summary,updated,
			ROW_NUMBER() OVER (PARTITION BY project ORDER BY updated DESC,id DESC) AS position
		FROM activity WHERE updated IS NOT NULL
	)
	SELECT p.id,p.key,p.name,p.description,p.private,p.role,
		COALESCE(c.todo,0),COALESCE(c.in_progress,0),COALESCE(c.done,0),
		COALESCE(r.key,''),COALESCE(r.summary,''),COALESCE(r.updated,'')
	FROM visible p LEFT JOIN counts c ON c.project=p.id
	LEFT JOIN recent r ON r.project=p.id AND r.position=1
	ORDER BY r.updated DESC,p.key`
	values, err := list(r.Context(), s.db, func(row *sql.Rows) (object, error) {
		var p project
		var todo, inProgress, done int
		var key, summary, updated string
		if err := row.Scan(&p.ID, &p.Key, &p.Name, &p.Description, &p.Private, &p.Role,
			&todo, &inProgress, &done, &key, &summary, &updated); err != nil {
			return nil, err
		}
		var activity object
		if key != "" {
			activity = object{"key": key, "summary": summary, "updated": updated}
		}
		return object{"project": s.projectJSON(p), "todo": todo, "inProgress": inProgress, "done": done, "latestActivity": activity}, nil
	}, query, a.Admin, a.ID, a.Admin)
	if err != nil {
		return err
	}
	writeJSON(w, 200, object{"values": values})
	return nil
}
