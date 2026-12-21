package ticket

import (
	"context"
	"time"
)

type activityCounts [3]int

type activityChart struct {
	Mode    string                      `json:"mode"`
	Range   string                      `json:"range"`
	Start   time.Time                   `json:"start"`
	Seconds int64                       `json:"bucketSeconds"`
	Values  map[string][]activityCounts `json:"values"`
}

func overviewChart(ctx context.Context, db queryer, a actor, mode, interval string, now time.Time, overview []object, archived bool) (activityChart, error) {
	ranges := map[string]struct {
		count int
		step  time.Duration
	}{
		"1m": {30, 24 * time.Hour}, "2w": {14, 24 * time.Hour}, "1w": {7, 24 * time.Hour},
		"1d": {24, time.Hour}, "12h": {12, time.Hour}, "6h": {12, 30 * time.Minute}, "3h": {12, 15 * time.Minute},
	}
	if interval == "" {
		interval = "1m"
	}
	window, ok := ranges[interval]
	if !ok || mode != "activity" && mode != "burndown" {
		return activityChart{}, bad("Invalid chart or date range")
	}
	start := now.UTC().Truncate(window.step).Add(-time.Duration(window.count-1) * window.step)
	chart := activityChart{mode, interval, start, int64(window.step / time.Second), make(map[string][]activityCounts, len(overview))}
	for _, entry := range overview {
		key := entry["project"].(object)["key"].(string)
		chart.Values[key] = make([]activityCounts, window.count)
	}
	seconds, since, until := chart.Seconds, start.Unix(), now.Unix()
	if mode == "activity" {
		query := overviewProjects + `, tracked AS (
			SELECT i.id,i.status,i.created,i.updated,json_type(i.extra,'$.backlogSource') IS NOT NULL AS imported,p.key AS project_key
			FROM visible p JOIN issues i ON i.project=p.id
			WHERE ` + activeIssue + `
		), events AS (
			SELECT id AS issue,unixepoch(` + normalizedTime("i.updated") + `) AS timestamp FROM tracked i
				WHERE i.updated LIKE '____-__-__%' AND (i.updated<>i.created OR NOT i.imported)
			UNION ALL SELECT id,unixepoch(` + normalizedTime("i.created") + `) FROM tracked i
				WHERE i.created LIKE '____-__-__%' AND NOT i.imported
			UNION ALL SELECT c.issue,unixepoch(` + normalizedTime("c.created") + `)
				FROM tracked i JOIN comments c ON c.issue=i.id WHERE c.created LIKE '____-__-__%'
			UNION ALL SELECT h.issue,unixepoch(` + normalizedTime("h.created") + `)
				FROM tracked i JOIN history h ON h.issue=i.id WHERE h.created LIKE '____-__-__%'
		)
		SELECT i.project_key,(e.timestamp-?)/?,i.status,COUNT(DISTINCT i.id)
		FROM tracked i JOIN events e ON e.issue=i.id
		WHERE e.timestamp BETWEEN ? AND ? GROUP BY 1,2,3`
		rows, err := db.QueryContext(ctx, query, a.Admin, a.ID, a.Admin, archived, since, seconds, since, until)
		if err != nil {
			return chart, err
		}
		defer rows.Close()
		for rows.Next() {
			var key string
			var bucket, status, count int
			if err := rows.Scan(&key, &bucket, &status, &count); err != nil {
				return chart, err
			}
			chart.Values[key][bucket][status-1] = count
		}
		return chart, rows.Err()
	}
	query := overviewProjects + `, changes AS (
		SELECT i.id AS issue,h.id AS event,unixepoch(` + normalizedTime("h.created") + `) AS timestamp,
			lower(json_extract(j.value,'$.fromString')) AS old,lower(json_extract(j.value,'$.toString')) AS new
		FROM visible p JOIN issues i ON i.project=p.id JOIN history h ON h.issue=i.id
		JOIN json_each(h.items) j WHERE j.type='object' AND json_extract(j.value,'$.field')='status'
	), visible_issues AS (
		SELECT i.id,p.key,i.status,CASE WHEN json_type(i.extra,'$.backlogSource') IS NULL AND
			i.created LIKE '____-__-__%' THEN unixepoch(` + normalizedTime("i.created") + `) END AS created
		FROM visible p JOIN issues i ON i.project=p.id WHERE ` + activeIssue + `
	)
	SELECT i.id,i.key,i.status,COALESCE(i.created,0),COALESCE(c.timestamp,0),COALESCE(c.old,''),COALESCE(c.new,'')
	FROM visible_issues i LEFT JOIN changes c ON c.issue=i.id AND c.timestamp BETWEEN ? AND ?
	WHERE c.issue IS NOT NULL OR i.created BETWEEN ? AND ?
	ORDER BY i.id,c.timestamp DESC,c.event DESC`
	rows, err := db.QueryContext(ctx, query, a.Admin, a.ID, a.Admin, archived, since, until, since, until)
	if err != nil {
		return chart, err
	}
	defer rows.Close()

	// Walk each issue's history backwards from its current status. Imported snapshots
	// with no original creation time contribute to the baseline, not new work.
	statuses := map[string]int{"to do": 1, "in progress": 2, "done": 3}
	var currentID, created int64
	var currentKey string
	var status int
	recordCreation := func() {
		if currentID != 0 && created >= since && created <= until {
			chart.Values[currentKey][(created-since)/seconds][status-1]++
		}
	}
	for rows.Next() {
		var issueID, creation, timestamp int64
		var key, from, to string
		var latest int
		if err := rows.Scan(&issueID, &key, &latest, &creation, &timestamp, &from, &to); err != nil {
			return chart, err
		}
		if issueID != currentID {
			recordCreation()
			currentID, currentKey, created, status = issueID, key, creation, latest
		}
		if previous := statuses[from]; previous != 0 && statuses[to] == status && timestamp >= created {
			delta := &chart.Values[key][(timestamp-since)/seconds]
			delta[status-1]++
			delta[previous-1]--
			status = previous
		}
	}
	recordCreation()
	if err := rows.Err(); err != nil {
		return chart, err
	}
	for _, entry := range overview {
		counts := activityCounts{entry["todo"].(int), entry["inProgress"].(int), entry["done"].(int)}
		buckets := chart.Values[entry["project"].(object)["key"].(string)]
		for k := len(buckets) - 1; k >= 0; k-- {
			delta := buckets[k]
			buckets[k] = counts
			for status, change := range delta {
				counts[status] -= change
			}
		}
	}
	return chart, nil
}
