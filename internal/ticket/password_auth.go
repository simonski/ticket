package ticket

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"mime"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/simonski/ticket/internal/password"
)

const localAdminID = "local-admin"
const localAdminName = "admin"
const initialPassword = "password" // #nosec G101 -- Only for a restricted local setup session.

type passwordLogin struct {
	mu         sync.Mutex
	retryAfter time.Time
}

func localAdminHash(ctx context.Context, db queryer) (string, error) {
	var hash string
	err := db.QueryRowContext(ctx, "SELECT hash FROM local_admin_password WHERE id=1").Scan(&hash)
	return hash, err
}

func passwordHash(newPassword string) (string, error) {
	if utf8.RuneCountInString(newPassword) < 15 || len(newPassword) > 1024 {
		return "", bad("Use a password of at least 15 characters and at most 1024 bytes")
	}
	return password.Hash(newPassword)
}

// SetAdminPassword allows an operator with access to the database to initialize or recover the administrator.
func SetAdminPassword(ctx context.Context, db *sql.DB, value string) error {
	current, err := localAdminHash(ctx, db)
	if err != nil {
		return err
	}
	return updateAdminPassword(ctx, db, current, value)
}

func updateAdminPassword(ctx context.Context, db *sql.DB, current, value string) error {
	hash, err := passwordHash(value)
	if err != nil {
		return err
	}
	return transaction(ctx, db, func(tx *sql.Tx) error {
		result, writeErr := tx.ExecContext(ctx, "UPDATE local_admin_password SET hash=? WHERE id=1 AND hash=?", hash, current)
		if writeErr != nil {
			return writeErr
		}
		updated, countErr := result.RowsAffected()
		if countErr != nil {
			return countErr
		}
		if updated != 1 {
			return failure{409, "The administrator password changed. Sign in again."}
		}
		if _, changeErr := tx.ExecContext(ctx, "UPDATE accounts SET state='active' WHERE id=?", localAdminID); changeErr != nil {
			return changeErr
		}
		_, revokeErr := tx.ExecContext(ctx, "DELETE FROM credentials WHERE account=? AND kind IN ('session','password-setup')", localAdminID)
		return revokeErr
	})
}

func (s *Server) mayBootstrap(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !net.ParseIP(host).IsLoopback() || !strings.EqualFold(r.Host, s.base.Host) {
		return false
	}
	if s.base.Scheme == "http" {
		return true
	}
	if s.config.TailscaleBootstrapUser == "" || !strings.EqualFold(r.Header.Get("X-Forwarded-Host"), s.base.Host) ||
		r.Header.Get("X-Forwarded-Proto") != "https" || r.Header.Get("Tailscale-Funnel-Request") != "" {
		return false
	}
	logins := r.Header.Values("Tailscale-User-Login")
	if len(logins) != 1 {
		return false
	}
	login, err := new(mime.WordDecoder).DecodeHeader(logins[0])
	return err == nil && login == s.config.TailscaleBootstrapUser
}

func (s *Server) passwordLoginRequest(w http.ResponseWriter, r *http.Request) error {
	if r.Header.Get("Origin") != s.config.BaseURL {
		return failure{403, "Invalid origin"}
	}
	var body struct{ Username, Password string }
	if err := readJSON(w, r, &body); err != nil {
		return err
	}
	denied := failure{401, "Invalid username or password"}
	if body.Password == "" || len(body.Password) > 1024 {
		return denied
	}
	username := normalizedUsername(body.Username)
	if username != localAdminName {
		return s.usernameLogin(w, r, username, body.Password)
	}
	ctx := r.Context()
	hash, err := localAdminHash(ctx, s.db)
	if err != nil {
		return err
	}
	if hash == "" && !s.mayBootstrap(r) {
		return failure{403, "Use the authorized Tailscale device or set the administrator password on the server"}
	}
	limiter := &s.passwordLogin
	if !limiter.mu.TryLock() {
		return loginThrottled(w)
	}
	defer limiter.mu.Unlock()
	if time.Now().Before(limiter.retryAfter) {
		return loginThrottled(w)
	}
	kind, ttl := "session", 12*time.Hour
	var match bool
	if hash == "" {
		kind, ttl = "password-setup", 10*time.Minute
		match = subtle.ConstantTimeCompare([]byte(body.Password), []byte(initialPassword)) == 1
	} else {
		match, err = password.Verify(hash, body.Password)
		if err != nil {
			return err
		}
	}
	if !match {
		limiter.retryAfter = time.Now().Add(time.Second)
		return denied
	}
	value := secret()
	result, err := s.db.ExecContext(ctx, `INSERT INTO credentials(digest,account,kind,expires)
		SELECT ?,?,?,? FROM local_admin_password WHERE id=1 AND hash=?`, digest(value), localAdminID, kind, time.Now().Add(ttl).Unix(), hash)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return denied
	}
	s.cookie(w, sessionCookie, value, int(ttl.Seconds()))
	writeJSON(w, 204, nil)
	return nil
}

func loginThrottled(w http.ResponseWriter) error {
	w.Header().Set("Retry-After", "1")
	return failure{429, "Wait a second before trying again"}
}

func (s *Server) passwordChangeRequest(w http.ResponseWriter, r *http.Request) error {
	if r.Header.Get("Origin") != s.config.BaseURL {
		return failure{403, "Invalid origin"}
	}
	person, kind, err := s.identify(r)
	if err != nil {
		return err
	}
	if person.ID != localAdminID || (kind != "session" && kind != "password-setup") {
		return failure{403, "Sign in as the password-based administrator"}
	}
	var body struct{ CurrentPassword, NewPassword string }
	if readErr := readJSON(w, r, &body); readErr != nil {
		return readErr
	}
	if len(body.CurrentPassword) > 1024 {
		return bad("Current password is invalid")
	}
	if !s.passwordLogin.mu.TryLock() {
		return loginThrottled(w)
	}
	defer s.passwordLogin.mu.Unlock()
	if time.Now().Before(s.passwordLogin.retryAfter) {
		return loginThrottled(w)
	}
	ctx := r.Context()
	hash, err := localAdminHash(ctx, s.db)
	if err != nil {
		return err
	}
	var match bool
	if kind == "password-setup" {
		match = hash == "" && s.mayBootstrap(r) &&
			subtle.ConstantTimeCompare([]byte(body.CurrentPassword), []byte(initialPassword)) == 1
	} else if hash != "" {
		match, err = password.Verify(hash, body.CurrentPassword)
		if err != nil {
			return err
		}
	}
	if !match {
		s.passwordLogin.retryAfter = time.Now().Add(time.Second)
		return failure{401, "Current password is invalid"}
	}
	if changeErr := updateAdminPassword(ctx, s.db, hash, body.NewPassword); changeErr != nil {
		return changeErr
	}
	s.cookie(w, sessionCookie, "", -1)
	writeJSON(w, 204, nil)
	return nil
}

func (s *Server) sendAuthStatus(w http.ResponseWriter, r *http.Request) error {
	person, kind, err := s.identify(r)
	if err != nil {
		var denied failure
		if !errors.As(err, &denied) || denied.code != 401 {
			return err
		}
		person.State = "anonymous"
	}
	if kind == "password-setup" {
		person.State = "password-setup"
	}
	var googleEnabled, adminConfigured, usernames bool
	var registration string
	err = s.db.QueryRowContext(r.Context(), `SELECT g.enabled,p.hash<>'',
		COALESCE((SELECT value='enabled' FROM settings WHERE key='username_signin'),0),
		COALESCE((SELECT value FROM settings WHERE key='registration'),'disabled')
		FROM google_settings g CROSS JOIN local_admin_password p WHERE g.id=1 AND p.id=1`).Scan(&googleEnabled, &adminConfigured, &usernames, &registration)
	if err != nil {
		return err
	}
	writeJSON(w, 200, struct {
		actor
		GoogleEnabled   bool `json:"googleEnabled"`
		AdminConfigured bool `json:"adminConfigured"`
		LocalSetup      bool `json:"localSetup"`
		LocalAdmin      bool `json:"localAdmin"`
		UsernameEnabled bool `json:"usernameEnabled"`
		SignupEnabled   bool `json:"signupEnabled"`
	}{person, googleEnabled, adminConfigured, !adminConfigured && s.mayBootstrap(r), person.ID == localAdminID, usernames, usernames && registration != "disabled"})
	return nil
}
