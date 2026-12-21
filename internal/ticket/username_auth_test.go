package ticket

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUsernameSignInAndRegistration(t *testing.T) {
	t.Setenv("TICKET_FAST_HASH", "1")
	f := testServer(t)
	f.user("admin")
	const settings = "/ticket/admin/registration"
	const credentials = `{"username":"Fixture-user","password":"fixture passphrase"}`
	browser := func(method, path, body string, session *http.Cookie, code int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Origin", f.s.config.BaseURL)
		if session != nil {
			r.AddCookie(session)
		}
		w := httptest.NewRecorder()
		f.s.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, w.Code, code, w.Body.String())
		}
		return w
	}
	status := f.req("", "GET", "/auth/status", nil, 200)
	if status["usernameEnabled"] != false || status["signupEnabled"] != false || status["googleEnabled"] != false {
		t.Fatal(status)
	}
	browser("POST", "/auth/register", credentials, nil, 403)
	browser("POST", "/auth/password", credentials, nil, 403)
	f.req("admin", "PUT", settings, object{"mode": "manual"}, 204)
	browser("POST", "/auth/register", credentials, nil, 403)
	f.req("admin", "PUT", settings, object{"usernameEnabled": true}, 204)
	status = f.req("", "GET", "/auth/status", nil, 200)
	if status["signupEnabled"] != true || status["googleEnabled"] != false {
		t.Fatal(status)
	}
	if w := browser("POST", "/auth/register", credentials, nil, 201); !strings.Contains(w.Body.String(), `"registration":"pending"`) {
		t.Fatal(w.Body.String())
	}
	session := browser("POST", "/auth/password", credentials, nil, 204).Result().Cookies()[0]
	browser("GET", platform+"/myself", "", session, 403)
	var id string
	for _, entry := range f.req("admin", "GET", settings, nil, 200)["accounts"].([]any) {
		account := entry.(map[string]any)
		if account["displayName"] == "fixture-user" {
			id = account["accountId"].(string)
		}
	}
	if id == "" {
		t.Fatal("username account missing from the approval list")
	}
	f.req("admin", "PUT", "/ticket/admin/accounts/"+id, object{"state": "active"}, 204)
	browser("GET", platform+"/myself", "", session, 200)
	f.req("admin", "PUT", settings, object{"mode": "disabled"}, 204)
	browser("POST", "/auth/register", credentials, nil, 403)
	browser("POST", "/auth/password", credentials, nil, 204)
	if err := SetAdminPassword(t.Context(), f.db, "admin fixture passphrase"); err != nil {
		t.Fatal(err)
	}
	admin := browser("POST", "/auth/password", `{"username":"admin","password":"admin fixture passphrase"}`, nil, 204).Result().Cookies()[0]
	f.req("admin", "PUT", settings, object{"usernameEnabled": false}, 204)
	browser("GET", platform+"/myself", "", session, 401)
	browser("GET", platform+"/myself", "", admin, 200)
	f.req("admin", "PUT", settings, object{"mode": "automatic", "usernameEnabled": true}, 204)
	if w := browser("POST", "/auth/register", strings.Replace(credentials, "Fixture-user", "second-user", 1), nil, 201); !strings.Contains(w.Body.String(), `"registration":"active"`) {
		t.Fatal(w.Body.String())
	}
}

func TestTailscaleAdministratorSetup(t *testing.T) {
	f := testServer(t)
	const origin = "https://ticket.example.ts.net"
	const owner = "owner@example.test"
	s, err := New(f.db, Config{BaseURL: origin, TailscaleBootstrapUser: owner})
	if err != nil {
		t.Fatal(err)
	}
	for _, login := range []string{"", "other@example.test", owner} {
		r := httptest.NewRequest("POST", origin+"/auth/password", strings.NewReader(`{"username":"admin","password":"password"}`))
		r.RemoteAddr = "127.0.0.1:32123"
		r.Header.Set("Origin", origin)
		r.Header.Set("X-Forwarded-Host", r.Host)
		r.Header.Set("X-Forwarded-Proto", "https")
		if login != "" {
			r.Header.Set("Tailscale-User-Login", login)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if login != owner {
			if w.Code != 403 {
				t.Fatalf("unauthorized setup returned %d", w.Code)
			}
			continue
		}
		if w.Code != 204 {
			t.Fatalf("authorized setup returned %d: %s", w.Code, w.Body.String())
		}
		cookie := w.Result().Cookies()[0]
		if !cookie.Secure || !cookie.HttpOnly {
			t.Fatal("setup cookie must be secure on HTTPS")
		}
		r = httptest.NewRequest("GET", origin+platform+"/project", nil)
		r.AddCookie(cookie)
		w = httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("setup session project access returned %d", w.Code)
		}
	}
}
