package ticket

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"golang.org/x/oauth2"
)

const sessionCookie = "ticket_session"
const legacySessionCookie = "tk2_session"
const googleCookie = "ticket_google"

type googleAuth struct {
	mu       sync.Mutex
	provider *oidc.Provider
}

type googleSettings struct {
	enabled          bool
	clientID, secret string
	revision         int64
}

func readGoogleSettings(ctx context.Context, db queryer) (googleSettings, error) {
	var g googleSettings
	err := db.QueryRowContext(ctx, "SELECT enabled,client_id,client_secret,revision FROM google_settings WHERE id=1").
		Scan(&g.enabled, &g.clientID, &g.secret, &g.revision)
	return g, err
}

func (s *Server) google(ctx context.Context, settings googleSettings) (*oidc.Provider, *oauth2.Config, error) {
	if !settings.enabled {
		return nil, nil, failure{503, "Google sign-in is disabled"}
	}
	s.auth.mu.Lock()
	defer s.auth.mu.Unlock()
	if s.auth.provider == nil {
		provider, err := oidc.NewProvider(ctx, "https://accounts.google.com")
		if err != nil {
			return nil, nil, err
		}
		s.auth.provider = provider
	}
	cfg := &oauth2.Config{
		ClientID: settings.clientID, ClientSecret: settings.secret,
		RedirectURL: s.config.BaseURL + "/auth/google/callback", Endpoint: s.auth.provider.Endpoint(),
		Scopes: []string{oidc.ScopeOpenID, "email", "profile"},
	}
	return s.auth.provider, cfg, nil
}

func secret() string {
	return rand.Text()
}
func digest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func (s *Server) cookie(w http.ResponseWriter, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true, Secure: s.base.Scheme == "https", SameSite: http.SameSiteLaxMode, MaxAge: maxAge}) // #nosec G124 -- Config validation allows HTTP only on loopback.
}

func (s *Server) identify(r *http.Request) (actor, string, error) {
	var token, email, expected string
	if auth := r.Header.Get("Authorization"); auth != "" {
		if username, value, ok := r.BasicAuth(); ok {
			if strings.TrimSpace(username) == "" {
				return actor{}, "", failure{401, "Basic authentication requires an account email"}
			}
			email, token, expected = username, value, "api"
		} else if scheme, value, ok := strings.Cut(auth, " "); ok && strings.EqualFold(scheme, "Bearer") {
			token, expected = value, "api"
		}
	} else {
		for _, name := range []string{sessionCookie, legacySessionCookie} {
			if cookie, err := r.Cookie(name); err == nil {
				token, expected = cookie.Value, "session"
				break
			}
		}
	}
	if token == "" {
		return actor{}, "", failure{401, "Sign in or provide a Ticket API token"}
	}
	var user actor
	var kind string
	err := s.db.QueryRowContext(r.Context(), `SELECT a.id,a.email,a.name,a.state,a.admin,c.kind FROM credentials c JOIN accounts a ON a.id=c.account
		WHERE c.digest=? AND (c.kind=? OR (?='session' AND c.kind='password-setup')) AND c.expires>? AND (?='' OR lower(a.email)=lower(?))`,
		digest(token), expected, expected, time.Now().Unix(), email, email).Scan(&user.ID, &user.Email, &user.Name, &user.State, &user.Admin, &kind)
	if errors.Is(err, sql.ErrNoRows) {
		err = failure{401, "Invalid or expired credentials"}
	}
	return user, kind, err
}

func (s *Server) addCredential(ctx context.Context, person, kind, name string, ttl time.Duration) (string, error) {
	value := secret()
	_, err := s.db.ExecContext(ctx, "INSERT INTO credentials(digest,account,kind,name,expires) VALUES(?,?,?,?,?)", digest(value), person, kind, name, time.Now().Add(ttl).Unix())
	return value, err
}

func (s *Server) authRoutes() {
	s.mux.HandleFunc("GET /auth/google", s.googleStart)
	s.mux.HandleFunc("GET /auth/google/callback", s.googleCallback)
	for pattern, handler := range map[string]func(http.ResponseWriter, *http.Request) error{
		"GET /auth/status":           s.sendAuthStatus,
		"POST /auth/password":        s.passwordLoginRequest,
		"POST /auth/register":        s.usernameRegister,
		"POST /auth/password/change": s.passwordChangeRequest,
	} {
		s.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if err := handler(w, r); err != nil {
				writeError(w, err)
			}
		})
	}
	s.mux.HandleFunc("POST /auth/logout", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != s.config.BaseURL {
			writeError(w, failure{403, "Invalid origin"})
			return
		}
		for _, name := range []string{sessionCookie, legacySessionCookie} {
			if cookie, err := r.Cookie(name); err == nil {
				if _, err = s.db.ExecContext(r.Context(), "DELETE FROM credentials WHERE digest=? AND kind IN ('session','password-setup')", digest(cookie.Value)); err != nil {
					writeError(w, err)
					return
				}
				s.cookie(w, name, "", -1)
			}
		}
		writeJSON(w, 204, nil)
	})
	s.handle("GET /rest/api/3/myself", func(w http.ResponseWriter, _ *http.Request, a actor) error { writeJSON(w, 200, a); return nil })
	s.handle("GET /ticket/tokens", s.tokens)
	s.handle("POST /ticket/tokens", s.createToken)
	s.handle("DELETE /ticket/tokens/{name}", s.revokeToken)
	s.handle("GET /ticket/admin/google", s.getGoogleSettings)
	s.handle("PUT /ticket/admin/google", s.setGoogleSettings)
	s.handle("GET /ticket/admin/registration", s.getRegistration)
	s.handle("PUT /ticket/admin/registration", s.setRegistration)
	s.handle("PUT /ticket/admin/accounts/{account}", s.setAccount)
	s.handle("GET /ticket/admin/imported-accounts", s.importedAccounts)
	s.handle("PUT /ticket/admin/imported-accounts/{account}", s.linkImportedAccount)
	s.handle("GET /rest/api/3/user/search", s.userSearch)
}

func (s *Server) googleStart(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	settings, err := readGoogleSettings(ctx, s.db)
	if err != nil {
		writeError(w, err)
		return
	}
	_, cfg, err := s.google(ctx, settings)
	if err != nil {
		writeError(w, err)
		return
	}
	state, nonce, verifier := secret(), secret(), oauth2.GenerateVerifier()
	destination := "home"
	if r.URL.Query().Get("view") == "tokens" {
		destination = "tokens"
	}
	s.cookie(w, googleCookie, strings.Join([]string{state, nonce, verifier, destination, id(settings.revision)}, "."), 600)
	http.Redirect(w, r, cfg.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), http.StatusFound)
}

func (s *Server) googleCallback(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie(googleCookie)
	s.cookie(w, googleCookie, "", -1)
	parts := []string(nil)
	if err == nil {
		parts = strings.Split(cookie.Value, ".")
	}
	if len(parts) != 5 || subtle.ConstantTimeCompare([]byte(parts[0]), []byte(r.URL.Query().Get("state"))) != 1 || r.URL.Query().Get("code") == "" {
		writeError(w, bad("Google sign-in has expired or was canceled"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	settings, err := readGoogleSettings(ctx, s.db)
	if err != nil {
		writeError(w, err)
		return
	}
	if parts[4] != id(settings.revision) {
		writeError(w, bad("Google sign-in settings changed. Sign in again."))
		return
	}
	provider, cfg, err := s.google(ctx, settings)
	if err != nil {
		writeError(w, err)
		return
	}
	token, err := cfg.Exchange(ctx, r.URL.Query().Get("code"), oauth2.VerifierOption(parts[2]))
	if err != nil {
		writeError(w, failure{401, "Google could not complete sign-in"})
		return
	}
	raw, _ := token.Extra("id_token").(string)
	verified, err := provider.Verifier(&oidc.Config{ClientID: cfg.ClientID}).Verify(ctx, raw)
	if err != nil || verified.Nonce != parts[1] || verified.Subject == "" {
		writeError(w, failure{401, "Google identity could not be verified"})
		return
	}
	var claims struct {
		Email    string
		Name     string
		Verified bool `json:"email_verified"`
	}
	if claimErr := verified.Claims(&claims); claimErr != nil || !claims.Verified || claims.Email == "" {
		writeError(w, failure{401, "A verified Google email is required"})
		return
	}
	value, err := s.completeGoogleSignIn(ctx, settings.revision, verified.Issuer+" "+verified.Subject, claims.Email, claims.Name)
	if err != nil {
		writeError(w, err)
		return
	}

	s.cookie(w, sessionCookie, value, 43200)
	destination := "/"
	if parts[3] == "tokens" {
		destination = "/#tokens"
	}
	http.Redirect(w, r, destination, http.StatusSeeOther)
}

func (s *Server) completeGoogleSignIn(ctx context.Context, revision int64, subject, email, name string) (string, error) {
	value := secret()
	err := transaction(ctx, s.db, func(tx *sql.Tx) error {
		settings, err := readGoogleSettings(ctx, tx)
		if err != nil {
			return err
		}
		if !settings.enabled || settings.revision != revision {
			return bad("Google sign-in settings changed. Sign in again.")
		}
		person, err := registerIdentity(ctx, tx, subject, email, name)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO credentials(digest,account,kind,expires) VALUES(?,?,'session',?)", digest(value), person, time.Now().Add(12*time.Hour).Unix())
		return err
	})
	return value, err
}

func registerIdentity(ctx context.Context, tx *sql.Tx, subject, email, name string) (string, error) {
	person := uuid.NewString()
	if name == "" {
		name = email
	}
	mode, _, policyErr := registrationPolicy(ctx, tx)
	if policyErr != nil {
		return "", policyErr
	}
	state := map[string]string{"manual": "pending", "automatic": "active", "disabled": "unregistered"}[mode]
	err := tx.QueryRowContext(ctx, `INSERT INTO accounts(id,subject,email,name,state) VALUES(?,?,?,?,?)
		ON CONFLICT(subject) DO UPDATE SET email=excluded.email,name=excluded.name,
			state=CASE WHEN accounts.state IN ('pending','unregistered') THEN excluded.state ELSE accounts.state END
		RETURNING id`, person, subject, email, name, state).Scan(&person)
	return person, err
}

func (s *Server) getGoogleSettings(w http.ResponseWriter, r *http.Request, a actor) error {
	if err := adminOnly(a); err != nil {
		return err
	}
	g, err := readGoogleSettings(r.Context(), s.db)
	if err != nil {
		return err
	}
	writeJSON(w, 200, object{"enabled": g.enabled, "clientId": g.clientID, "secretConfigured": g.secret != "", "redirectUrl": s.config.BaseURL + "/auth/google/callback"})
	return nil
}

func (s *Server) setGoogleSettings(w http.ResponseWriter, r *http.Request, a actor) error {
	if err := adminOnly(a); err != nil {
		return err
	}
	var body struct {
		Enabled      *bool
		ClientID     *string `json:"clientId"`
		ClientSecret *string `json:"clientSecret"`
	}
	if err := readJSON(w, r, &body); err != nil {
		return err
	}
	ctx := r.Context()
	err := transaction(ctx, s.db, func(tx *sql.Tx) error {
		g, err := readGoogleSettings(ctx, tx)
		if err != nil {
			return err
		}
		before := g
		if body.Enabled != nil {
			g.enabled = *body.Enabled
		}
		if body.ClientID != nil {
			g.clientID = strings.TrimSpace(*body.ClientID)
		}
		if body.ClientSecret != nil {
			g.secret = strings.TrimSpace(*body.ClientSecret)
		}
		if len(g.clientID) > 512 || len(g.secret) > 512 {
			return bad("Google client ID and secret must each be at most 512 bytes")
		}
		if g.enabled && (g.clientID == "" || g.secret == "") {
			return bad("Enter both a Google client ID and client secret before enabling sign-in")
		}
		if g == before {
			return nil
		}
		if _, changeErr := tx.ExecContext(ctx, "UPDATE google_settings SET enabled=?,client_id=?,client_secret=?,revision=revision+1 WHERE id=1", g.enabled, g.clientID, g.secret); changeErr != nil {
			return changeErr
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM credentials WHERE kind='session' AND account IN (SELECT id FROM accounts WHERE subject IS NOT NULL)")
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, 204, nil)
	return nil
}

func (s *Server) tokens(w http.ResponseWriter, r *http.Request, a actor) error {
	rows, err := list(r.Context(), s.db, func(row *sql.Rows) (object, error) {
		var name string
		var expires int64
		err := row.Scan(&name, &expires)
		return object{"name": name, "expires": time.Unix(expires, 0).UTC()}, err
	}, "SELECT DISTINCT name,expires FROM credentials WHERE account=? AND kind='api' AND expires>? ORDER BY name", a.ID, time.Now().Unix())
	if err != nil {
		return err
	}
	writeJSON(w, 200, rows)
	return nil
}

func (s *Server) createToken(w http.ResponseWriter, r *http.Request, a actor) error {
	_, kind, err := s.identify(r)
	if err != nil {
		return err
	}
	if kind != "session" {
		return failure{403, "Use a browser session to issue credentials"}
	}
	var body struct{ Name string }
	if readErr := readJSON(w, r, &body); readErr != nil {
		return readErr
	}
	body.Name = strings.TrimSpace(body.Name)
	if body.Name == "" || len(body.Name) > 80 || strings.Contains(body.Name, "/") {
		return bad("Provide a token name of 1 to 80 characters without a slash")
	}
	value, err := s.addCredential(r.Context(), a.ID, "api", body.Name, 90*24*time.Hour)
	if err != nil {
		return err
	}
	writeJSON(w, 201, object{"token": value, "name": body.Name})
	return nil
}
func (s *Server) revokeToken(w http.ResponseWriter, r *http.Request, a actor) error {
	_, err := s.db.ExecContext(r.Context(), "DELETE FROM credentials WHERE account=? AND kind='api' AND name=?", a.ID, r.PathValue("name"))
	if err != nil {
		return err
	}
	writeJSON(w, 204, nil)
	return nil
}

func adminOnly(a actor) error {
	if !a.Admin {
		return failure{403, "Administrator access is required"}
	}
	return nil
}

func (s *Server) getRegistration(w http.ResponseWriter, r *http.Request, a actor) error {
	if err := adminOnly(a); err != nil {
		return err
	}
	mode, usernameEnabled, err := registrationPolicy(r.Context(), s.db)
	if err != nil {
		return err
	}
	users, err := list(r.Context(), s.db, scanActor, `SELECT a.id,a.email,a.name,a.state,a.admin FROM accounts a
		WHERE a.subject IS NOT NULL OR EXISTS(SELECT 1 FROM username_credentials c WHERE c.account=a.id) ORDER BY a.name,a.id`)
	if err != nil {
		return err
	}
	writeJSON(w, 200, object{"mode": mode, "usernameEnabled": usernameEnabled, "accounts": users})
	return nil
}
func scanActor(row *sql.Rows) (actor, error) {
	var a actor
	err := row.Scan(&a.ID, &a.Email, &a.Name, &a.State, &a.Admin)
	return a, err
}
func (s *Server) setRegistration(w http.ResponseWriter, r *http.Request, a actor) error {
	if err := adminOnly(a); err != nil {
		return err
	}
	var body struct {
		Mode            *string
		UsernameEnabled *bool
	}
	if err := readJSON(w, r, &body); err != nil {
		return err
	}
	if body.Mode != nil {
		switch *body.Mode {
		case "automatic", "manual", "disabled":
		default:
			return bad("Use automatic, manual or disabled")
		}
	}
	ctx := r.Context()
	err := transaction(ctx, s.db, func(tx *sql.Tx) error {
		stmt := "INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value"
		if body.Mode != nil {
			if _, writeErr := tx.ExecContext(ctx, stmt, "registration", *body.Mode); writeErr != nil {
				return writeErr
			}
		}
		if body.UsernameEnabled == nil {
			return nil
		}
		value := "disabled"
		if *body.UsernameEnabled {
			value = "enabled"
		}
		if _, writeErr := tx.ExecContext(ctx, stmt, "username_signin", value); writeErr != nil {
			return writeErr
		}
		if *body.UsernameEnabled {
			return nil
		}
		_, revokeErr := tx.ExecContext(ctx, "DELETE FROM credentials WHERE kind='session' AND account IN (SELECT account FROM username_credentials)")
		return revokeErr
	})
	if err != nil {
		return err
	}
	writeJSON(w, 204, nil)
	return nil
}

func (s *Server) setAccount(w http.ResponseWriter, r *http.Request, a actor) error {
	if err := adminOnly(a); err != nil {
		return err
	}
	var body struct{ State string }
	if err := readJSON(w, r, &body); err != nil {
		return err
	}
	if body.State != "active" && body.State != "suspended" {
		return bad("Use active or suspended")
	}
	if a.ID == r.PathValue("account") {
		return bad("You cannot change your own registration")
	}
	result, err := s.db.ExecContext(r.Context(), "UPDATE accounts SET state=? WHERE id=? AND admin=0 AND (subject IS NOT NULL OR id IN (SELECT account FROM username_credentials))", body.State, r.PathValue("account"))
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return missing()
	}
	writeJSON(w, 204, nil)
	return nil
}

func (s *Server) importedAccounts(w http.ResponseWriter, r *http.Request, a actor) error {
	if err := adminOnly(a); err != nil {
		return err
	}
	start, limit, err := page(r, 100)
	if err != nil {
		return err
	}
	accounts, err := list(r.Context(), s.db, scanActor, `SELECT a.id,a.email,a.name,a.state,a.admin FROM accounts a
		LEFT JOIN account_links l ON l.source=a.id WHERE a.state='imported' AND l.source IS NULL ORDER BY a.name,a.id LIMIT ? OFFSET ?`, limit+1, start)
	if err != nil {
		return err
	}
	writeJSON(w, 200, object{"values": accounts[:min(len(accounts), limit)], "isLast": len(accounts) <= limit})
	return nil
}

func (s *Server) linkImportedAccount(w http.ResponseWriter, r *http.Request, a actor) error {
	if err := adminOnly(a); err != nil {
		return err
	}
	var body struct {
		AccountID          string `json:"accountId"`
		RestoreMemberships bool   `json:"restoreMemberships"`
	}
	if err := readJSON(w, r, &body); err != nil {
		return err
	}
	ctx, source := r.Context(), r.PathValue("account")
	err := transaction(ctx, s.db, func(tx *sql.Tx) error {
		var existing string
		err := tx.QueryRowContext(ctx, "SELECT target FROM account_links WHERE source=?", source).Scan(&existing)
		if err == nil {
			if existing != body.AccountID {
				return failure{409, "This imported account is already linked"}
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO account_links(source,target)
			SELECT old.id,new.id FROM accounts old CROSS JOIN accounts new WHERE old.id=? AND old.state='imported' AND new.id=? AND new.state='active'`, source, body.AccountID)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return bad("Choose an imported identity and an active Ticket account")
		}
		for _, statement := range []string{
			"UPDATE issues SET assignee=? WHERE assignee=?",
			"UPDATE issues SET reporter=? WHERE reporter=?",
			"UPDATE comments SET author=? WHERE author=?",
			"UPDATE history SET author=? WHERE author=?",
		} {
			if _, err := tx.ExecContext(ctx, statement, body.AccountID, source); err != nil {
				return err
			}
		}
		if body.RestoreMemberships {
			if _, err := tx.ExecContext(ctx, `INSERT INTO members(project,account,role)
				SELECT project,?,role FROM members WHERE account=? ON CONFLICT(project,account) DO NOTHING`, body.AccountID, source); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	writeJSON(w, 204, nil)
	return nil
}

func (s *Server) userSearch(w http.ResponseWriter, r *http.Request, a actor) error {
	start, limit, err := page(r, 100)
	if err != nil {
		return err
	}
	q := strings.ToLower(r.URL.Query().Get("query"))
	users, err := list(r.Context(), s.db, scanActor, `SELECT id,'',name,state,admin FROM accounts
		WHERE state='active' AND (instr(lower(name),?)>0 OR instr(lower(email),?)>0) ORDER BY name,id LIMIT ? OFFSET ?`, q, q, limit, start)
	if err != nil {
		return err
	}
	writeJSON(w, 200, users)
	return nil
}
