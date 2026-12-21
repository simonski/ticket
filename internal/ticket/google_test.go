package ticket

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/golang-jwt/jwt/v5"
)

func TestGoogleAuthorizationCodeCallback(t *testing.T) {
	f := testServer(t)
	contract := loadAPIContract(t)
	const clientID = "test-client"
	f.user("admin")
	f.req("admin", "PUT", "/ticket/admin/google", object{"clientId": clientID, "clientSecret": "fixture-secret", "enabled": true}, 204)
	f.req("admin", "PUT", "/ticket/admin/registration", object{"mode": "automatic"}, 204)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var nonce, challenge, audience string
	audience = clientID
	tokenCalls := 0
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var body string
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			body = jsonText(object{
				"issuer":                                "https://accounts.google.com",
				"authorization_endpoint":                "https://accounts.google.com/auth",
				"token_endpoint":                        "https://accounts.google.com/token",
				"jwks_uri":                              "https://accounts.google.com/keys",
				"id_token_signing_alg_values_supported": []string{"RS256"},
			})
		case "/keys":
			mod := base64.RawURLEncoding.EncodeToString(key.PublicKey.N.Bytes())
			body = jsonText(object{"keys": []object{{"kty": "RSA", "alg": "RS256", "kid": "test-key", "use": "sig", "n": mod, "e": "AQAB"}}})
		case "/token":
			tokenCalls++
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			if digest(r.Form.Get("code_verifier")) != challenge || r.Form.Get("code") != "fixture-code" {
				t.Fatalf("bad authorization code exchange: %s", r.Form.Get("grant_type"))
			}
			token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
				"iss": "https://accounts.google.com", "sub": "google-subject",
				"aud": audience, "exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(),
				"nonce": nonce, "email": "admin@example.test", "email_verified": true, "name": "Test admin",
			})
			token.Header["kid"] = "test-key"
			raw, err := token.SignedString(key)
			if err != nil {
				t.Fatal(err)
			}
			body = jsonText(object{"access_token": "fixture-access", "token_type": "Bearer", "id_token": raw})
		default:
			t.Fatalf("unexpected Google endpoint %s", r.URL)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	ctx := oidc.ClientContext(context.Background(), client)
	start := httptest.NewRequest("GET", "/auth/google?view=tokens", nil).WithContext(ctx)
	w := httptest.NewRecorder()
	f.s.ServeHTTP(w, start)
	contract.check(start.Pattern, start, w, nil)
	if w.Code != 302 {
		t.Fatal(w.Code, w.Body.String())
	}
	location, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	q := location.Query()
	nonce, challenge = q.Get("nonce"), q.Get("code_challenge")
	if nonce == "" || challenge == "" || q.Get("state") == "" || q.Get("code_challenge_method") != "S256" {
		t.Fatal("missing Google sign-in protections")
	}
	cookie := w.Result().Cookies()[0]
	if !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode {
		t.Fatal("insecure OAuth state cookie")
	}
	callback := func(state string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/auth/google/callback?"+url.Values{"state": {state}, "code": {"fixture-code"}}.Encode(), nil).WithContext(ctx)
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		f.s.ServeHTTP(w, r)
		contract.check(r.Pattern, r, w, nil)
		return w
	}
	if badState := callback("wrong"); badState.Code != 400 || tokenCalls != 0 {
		t.Fatal("invalid state reached token endpoint")
	}
	audience = "another-client"
	if badAudience := callback(q.Get("state")); badAudience.Code != 401 {
		t.Fatal("wrong audience accepted")
	}
	audience = clientID
	w = callback(q.Get("state"))
	if w.Code != 303 || w.Header().Get("Location") != "/#tokens" {
		t.Fatal(w.Code, w.Body.String())
	}
	var browser *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == sessionCookie {
			browser = c
			break
		}
	}
	if browser == nil || !browser.Secure || !browser.HttpOnly {
		t.Fatal("missing secure browser session")
	}
	status := httptest.NewRequest("GET", "/auth/status", nil)
	status.AddCookie(browser)
	w = httptest.NewRecorder()
	f.s.ServeHTTP(w, status)
	var person actor
	if err = json.Unmarshal(w.Body.Bytes(), &person); err != nil {
		t.Fatal(err)
	}
	if person.Admin || person.State != "active" || person.Email != "admin@example.test" {
		t.Fatalf("unexpected actor %#v", person)
	}
}
