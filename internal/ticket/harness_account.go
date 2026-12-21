package ticket

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// IssueHarnessCredential is for a local operator with write access to the
// server database. The account receives only the requested project memberships.
func IssueHarnessCredential(ctx context.Context, db *sql.DB, keys []string) (string, error) {
	const account = "local-harness"
	if len(keys) == 0 {
		return "", errors.New("choose at least one project key")
	}
	token := secret()
	err := transaction(ctx, db, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO accounts(id,name,state) VALUES(?,'Ticket harness','active') ON CONFLICT DO NOTHING`, account); err != nil {
			return err
		}
		var state string
		var admin bool
		if err := tx.QueryRowContext(ctx, "SELECT state,admin FROM accounts WHERE id=?", account).Scan(&state, &admin); err != nil {
			return err
		}
		if state != "active" || admin {
			return errors.New("the Ticket harness account must be active and non-admin")
		}
		for _, key := range keys {
			var projectID int64
			if err := tx.QueryRowContext(ctx, "SELECT id FROM projects WHERE key=?", strings.ToUpper(strings.TrimSpace(key))).Scan(&projectID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO members(project,account,role) VALUES(?,?,'member')
				ON CONFLICT(project,account) DO UPDATE SET role='member'`, projectID, account); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO credentials(digest,account,kind,name,expires) VALUES(?,?,'api','local-harness',?)`,
			digest(token), account, time.Now().Add(90*24*time.Hour).Unix())
		return err
	})
	return token, err
}
