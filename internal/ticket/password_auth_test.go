package ticket

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLocalAdminBootstrapAndPasswordRotation(t *testing.T) {
	f := testServer(t)
	local, err := New(f.db, Config{BaseURL: "http://127.0.0.1:8080"})
	if err != nil {
		t.Fatal(err)
	}
	request := func(s *Server, method, path, body string, session *http.Cookie, code int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, s.config.BaseURL+path, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:32123"
		r.Header.Set("Origin", s.config.BaseURL)
		if session != nil {
			r.AddCookie(session)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, w.Code, code, w.Body.String())
		}
		return w
	}
	const initial = `{"username":"admin","password":"password"}`
	request(f.s, "POST", "/auth/password", initial, nil, 403)
	setup := request(local, "POST", "/auth/password", initial, nil, 204).Result().Cookies()[0]
	status := request(local, "GET", "/auth/status", "", setup, 200)
	if !strings.Contains(status.Body.String(), `"registration":"password-setup"`) {
		t.Fatal(status.Body.String())
	}
	request(local, "GET", platform+"/project", "", setup, 403)
	request(local, "POST", "/auth/password/change", `{"currentPassword":"password","newPassword":"too short"}`, setup, 400)
	request(local, "POST", "/auth/password/change", `{"currentPassword":"password","newPassword":"fixture passphrase 1"}`, setup, 204)
	request(local, "GET", platform+"/project", "", setup, 401)
	const rotated = `{"username":"admin","password":"fixture passphrase 1"}`
	session := request(f.s, "POST", "/auth/password", rotated, nil, 204).Result().Cookies()[0]
	if !session.Secure || !session.HttpOnly {
		t.Fatal("administrator session cookie must be secure on HTTPS")
	}
	request(f.s, "GET", platform+"/project", "", session, 200)
	request(f.s, "POST", "/auth/password/change", `{"currentPassword":"fixture passphrase 1","newPassword":"fixture passphrase 2"}`, session, 204)
	request(f.s, "GET", platform+"/project", "", session, 401)
	request(f.s, "POST", "/auth/password", initial, nil, 401)
}

func TestGoogleSettingsVisibilityAndDisable(t *testing.T) {
	f := testServer(t)
	f.user("admin")
	initial := f.req("", "GET", "/auth/status", nil, 200)
	if initial["googleEnabled"] != false {
		t.Fatal(initial)
	}
	f.req("", "GET", "/auth/google", nil, 503)
	f.req("admin", "PUT", "/ticket/admin/google", object{"enabled": true, "clientId": "fixture"}, 400)
	f.req("admin", "PUT", "/ticket/admin/google", object{"enabled": true, "clientId": "fixture", "clientSecret": "fixture-secret"}, 204)
	g := f.req("admin", "GET", "/ticket/admin/google", nil, 200)
	if g["enabled"] != true || g["secretConfigured"] != true || strings.Contains(jsonText(g), "fixture-secret") {
		t.Fatal(g)
	}
	if enabled := f.req("", "GET", "/auth/status", nil, 200); enabled["googleEnabled"] != true {
		t.Fatal(enabled)
	}
	f.req("admin", "PUT", "/ticket/admin/google", object{"enabled": false}, 204)
	f.req("", "GET", "/auth/google", nil, 503)
	settings := f.req("admin", "GET", "/ticket/admin/registration", nil, 200)
	if settings["mode"] != "disabled" {
		t.Fatal(settings)
	}
	f.req("admin", "GET", "/api/projects", nil, 404)
}
