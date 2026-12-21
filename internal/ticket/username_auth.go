package ticket

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/simonski/ticket/internal/password"
)

var usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,63}$`)

func normalizedUsername(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

func registrationPolicy(ctx context.Context, db queryer) (mode string, usernameEnabled bool, err error) {
	err = db.QueryRowContext(ctx, `SELECT COALESCE((SELECT value FROM settings WHERE key='registration'),'disabled'),
		COALESCE((SELECT value='enabled' FROM settings WHERE key='username_signin'),0)`).Scan(&mode, &usernameEnabled)
	return mode, usernameEnabled, err
}

func (s *Server) usernameLogin(w http.ResponseWriter, r *http.Request, username, value string) error {
	denied := failure{401, "Invalid username or password"}
	if !usernamePattern.MatchString(username) {
		return denied
	}
	ctx := r.Context()
	_, enabled, err := registrationPolicy(ctx, s.db)
	if err != nil {
		return err
	}
	if !enabled {
		return failure{403, "Username sign-in is disabled"}
	}
	var account, hash string
	err = s.db.QueryRowContext(ctx, "SELECT account,hash FROM username_credentials WHERE username=?", username).Scan(&account, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return denied
	}
	if err != nil {
		return err
	}
	if !s.passwordLogin.mu.TryLock() {
		return loginThrottled(w)
	}
	defer s.passwordLogin.mu.Unlock()
	if time.Now().Before(s.passwordLogin.retryAfter) {
		return loginThrottled(w)
	}
	ok, err := password.Verify(hash, value)
	if err != nil {
		return err
	}
	if !ok {
		s.passwordLogin.retryAfter = time.Now().Add(time.Second)
		return denied
	}
	const ttl = 12 * time.Hour
	token := secret()
	result, err := s.db.ExecContext(ctx, `INSERT INTO credentials(digest,account,kind,expires)
		SELECT ?,?,'session',? WHERE EXISTS(SELECT 1 FROM settings WHERE key='username_signin' AND value='enabled')`,
		digest(token), account, time.Now().Add(ttl).Unix())
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return failure{403, "Username sign-in is disabled"}
	}
	s.cookie(w, sessionCookie, token, int(ttl.Seconds()))
	writeJSON(w, 204, nil)
	return nil
}

func (s *Server) usernameRegister(w http.ResponseWriter, r *http.Request) error {
	if r.Header.Get("Origin") != s.config.BaseURL {
		return failure{403, "Invalid origin"}
	}
	var body struct{ Username, Password string }
	if err := readJSON(w, r, &body); err != nil {
		return err
	}
	ctx := r.Context()
	mode, enabled, err := registrationPolicy(ctx, s.db)
	if err != nil {
		return err
	}
	if !enabled || mode == "disabled" {
		return failure{403, "Username registration is closed"}
	}
	name := normalizedUsername(body.Username)
	if name == localAdminName || !usernamePattern.MatchString(name) {
		return bad("Use 2 to 64 letters, numbers, dots, underscores or hyphens, starting with a letter or number")
	}
	if !s.passwordLogin.mu.TryLock() {
		return loginThrottled(w)
	}
	defer s.passwordLogin.mu.Unlock()
	hash, err := passwordHash(body.Password)
	if err != nil {
		return err
	}
	state := "pending"
	err = transaction(ctx, s.db, func(tx *sql.Tx) error {
		mode, enabled, policyErr := registrationPolicy(ctx, tx)
		if policyErr != nil {
			return policyErr
		}
		if !enabled || mode == "disabled" {
			return failure{403, "Username registration is closed"}
		}
		if mode == "automatic" {
			state = "active"
		}
		var existing bool
		if lookupErr := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM username_credentials WHERE username=?)", name).Scan(&existing); lookupErr != nil {
			return lookupErr
		}
		if existing {
			return failure{409, "Username is already in use"}
		}
		account := uuid.NewString()
		if _, writeErr := tx.ExecContext(ctx, "INSERT INTO accounts(id,name,state) VALUES(?,?,?)", account, name, state); writeErr != nil {
			return writeErr
		}
		_, writeErr := tx.ExecContext(ctx, "INSERT INTO username_credentials(username,account,hash) VALUES(?,?,?)", name, account, hash)
		return writeErr
	})
	if err != nil {
		return err
	}
	writeJSON(w, 201, object{"registration": state})
	return nil
}
