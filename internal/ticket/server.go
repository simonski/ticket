package ticket

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql search_text.sql auth_settings.sql username_settings.sql activity_settings.sql reporting.sql web/* openapi.json
var embedded embed.FS

type object = map[string]any

type Config struct {
	BaseURL                string
	TailscaleBootstrapUser string
}

type routeMux interface {
	http.Handler
	Handle(string, http.Handler)
	HandleFunc(string, func(http.ResponseWriter, *http.Request))
}

type Server struct {
	db            *sql.DB
	config        Config
	base          *url.URL
	mux           routeMux
	auth          *googleAuth
	passwordLogin passwordLogin
}

func Open(path string) (*sql.DB, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	file, err := os.OpenFile(absolute, os.O_CREATE|os.O_RDWR, 0o600) // #nosec G304 -- This is the operator-selected SQLite path.
	if err != nil {
		return nil, err
	}
	if closeErr := file.Close(); closeErr != nil {
		return nil, closeErr
	}
	fileURL := url.URL{Scheme: "file", Path: absolute}
	db, err := sql.Open("sqlite", fileURL.String()+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	ctx := context.Background()
	err = transaction(ctx, db, func(tx *sql.Tx) error { return initializeSchema(ctx, tx) })
	if err == nil {
		_, err = db.ExecContext(ctx, "PRAGMA journal_mode = WAL")
	}
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func initializeSchema(ctx context.Context, tx *sql.Tx) error {
	const applicationID = 1414214146
	const schemaVersion = 6
	var current, version int
	if err := tx.QueryRowContext(ctx, "PRAGMA application_id").Scan(&current); err != nil {
		return err
	}
	if current == applicationID {
		if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
			return err
		}
		if version == schemaVersion {
			return nil
		}
		if version < 1 || version > schemaVersion {
			return fmt.Errorf("unsupported Ticket database schema %d", version)
		}
	} else {
		var populated bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name NOT LIKE 'sqlite_%')").Scan(&populated); err != nil {
			return err
		}
		if current != 0 || populated {
			return errors.New("database belongs to a different application; use a new destination and run tk migrate-ticket")
		}
		if err := applySchema(ctx, tx, "schema.sql"); err != nil {
			return err
		}
	}
	if version < 2 {
		if err := applySchema(ctx, tx, "search_text.sql"); err != nil {
			return err
		}
	}
	if version < 3 {
		if err := applySchema(ctx, tx, "auth_settings.sql"); err != nil {
			return err
		}
	}
	if version < 4 {
		if err := applySchema(ctx, tx, "username_settings.sql"); err != nil {
			return err
		}
	}
	if version < 5 {
		if err := applySchema(ctx, tx, "activity_settings.sql"); err != nil {
			return err
		}
	}
	if err := applySchema(ctx, tx, "reporting.sql"); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA application_id = %d; PRAGMA user_version = %d", applicationID, schemaVersion))
	return err
}

func applySchema(ctx context.Context, tx *sql.Tx, path string) error {
	schema, err := embedded.ReadFile(path)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, string(schema))
	return err
}

func New(db *sql.DB, config Config) (*Server, error) {
	base, err := url.Parse(config.BaseURL)
	if err != nil || base.Hostname() == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" ||
		(base.Path != "" && base.Path != "/") ||
		(base.Scheme != "https" && !(base.Scheme == "http" && (base.Hostname() == "localhost" || base.Hostname() == "127.0.0.1" || base.Hostname() == "::1"))) {
		return nil, errors.New("Ticket public URL must be an HTTPS origin or a loopback HTTP origin")
	}
	if config.TailscaleBootstrapUser != "" && (base.Scheme != "https" || !strings.HasSuffix(strings.ToLower(base.Hostname()), ".ts.net")) {
		return nil, errors.New("Tailscale bootstrap requires a tailnet HTTPS origin")
	}
	config.BaseURL = strings.TrimSuffix(config.BaseURL, "/")
	s := &Server{db: db, config: config, base: base, mux: http.NewServeMux(), auth: &googleAuth{}}
	s.routes()
	return s, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
	if !strings.HasPrefix(r.URL.Path, "/assets/") {
		w.Header().Set("Cache-Control", "no-store")
	}
	s.mux.ServeHTTP(w, r)
}

type failure struct {
	code    int
	message string
}

func (e failure) Error() string { return e.message }
func bad(message string) error  { return failure{400, message} }
func missing() error            { return failure{404, "Resource not found"} }

func writeJSON(w http.ResponseWriter, code int, result any) {
	if code == http.StatusNoContent {
		w.WriteHeader(code)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(result)
}

func writeError(w http.ResponseWriter, err error) {
	result := failure{500, "Internal server error"}
	switch {
	case errors.As(err, &result):
	case errors.Is(err, sql.ErrNoRows):
		result = failure{404, "Resource not found"}
	default:
		log.Printf("ticket request: %v", err)
	}
	writeJSON(w, result.code, object{"errorMessages": []string{result.message}, "errors": object{}})
}

func readJSON(w http.ResponseWriter, r *http.Request, result any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20))
	dec.UseNumber()
	if err := dec.Decode(&result); err != nil || result == nil {
		return bad("Invalid JSON body")
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return bad("Expected one JSON value")
	}
	return nil
}

type actor struct {
	ID    string `json:"accountId"`
	Email string `json:"emailAddress,omitempty"`
	Name  string `json:"displayName"`
	State string `json:"registration"`
	Admin bool   `json:"admin"`
}
type endpoint func(http.ResponseWriter, *http.Request, actor) error

func (s *Server) handle(pattern string, next endpoint) {
	s.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		person, kind, err := s.identify(r)
		if err == nil && kind == "password-setup" {
			err = failure{403, "Set a new administrator password first"}
		}
		if err == nil && person.State != "active" {
			err = failure{403, "Registration is required"}
		}
		if err == nil && kind == "session" && r.Method != "GET" && r.Method != "HEAD" && r.Header.Get("Origin") != s.config.BaseURL {
			err = failure{403, "Request origin does not match this instance"}
		}
		if err == nil {
			err = next(w, r, person)
		}
		if err != nil {
			writeError(w, err)
		}
	})
}

func (s *Server) routes() {
	assets, _ := fs.Sub(embedded, "web")
	s.mux.Handle("GET /assets/", http.StripPrefix("/assets/", http.FileServerFS(assets)))
	s.mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { http.ServeFileFS(w, r, assets, "index.html") })
	s.mux.HandleFunc("GET /openapi.json", func(w http.ResponseWriter, r *http.Request) { http.ServeFileFS(w, r, embedded, "openapi.json") })
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, object{"status": "ok"}) })
	s.authRoutes()
	s.issueRoutes()
	s.activityRoutes()
	s.reportingRoutes()
	s.planningRoutes()
}

func transaction(ctx context.Context, db *sql.DB, apply func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := apply(tx); err != nil {
		return err
	}
	return tx.Commit()
}

type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func list[T any](ctx context.Context, db queryer, scan func(*sql.Rows) (T, error), query string, args ...any) ([]T, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := []T{}
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, err
		}
		entries = append(entries, item)
	}
	return entries, rows.Err()
}

func jsonText(value any) string            { raw, _ := json.Marshal(value); return string(raw) }
func rawJSON(value string) json.RawMessage { return json.RawMessage(value) }
func now() string                          { return time.Now().UTC().Format(time.RFC3339Nano) }
func id(raw int64) string                  { return strconv.FormatInt(raw, 10) }
func number(raw string) int64              { n, _ := strconv.ParseInt(raw, 10, 64); return n }
func matchID(ref string) int64 {
	if n := number(ref); n > 0 {
		return n
	}
	return -1
}

func page(r *http.Request, maxSize int) (start, limit int, err error) {
	q := r.URL.Query()
	limit = maxSize
	for key, dst := range map[string]*int{"startAt": &start, "maxResults": &limit} {
		if raw := q.Get(key); raw != "" {
			n, parseErr := strconv.Atoi(raw)
			if parseErr != nil || n < 0 || key == "maxResults" && n == 0 {
				return 0, 0, bad(fmt.Sprintf("Invalid %s", key))
			}
			*dst = n
		}
	}
	return start, min(limit, maxSize), nil
}
func slice[T any](data []T, start, limit int) (items []T, next int) {
	start = min(start, len(data))
	end := start + min(limit, len(data)-start)
	return data[start:end], end
}
