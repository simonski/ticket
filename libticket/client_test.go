package libticket_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/simonski/ticket/libticket"
)

func TestTransportErrorAndRedirectIsolation(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("followed a redirect")
	}))
	defer target.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing bearer credential")
		}
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, target.URL, http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusForbidden)
		if _, err := io.WriteString(w, `{"errorMessages":["Project membership required"],"errors":{"project":"read only"}}`); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	transport := &http.Client{}
	client, err := libticket.New(server.URL+"/", "fixture", transport)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path string
		code int
	}{{"/redirect", 302}, {"/rest/api/3/project/TEST", 403}} {
		_, err := client.Request(t.Context(), "GET", tc.path, nil)
		var apiErr *libticket.APIError
		if !errors.As(err, &apiErr) || apiErr.StatusCode != tc.code {
			t.Fatalf("%s: %v", tc.path, err)
		}
		if tc.code == 403 && (len(apiErr.Messages) != 1 || string(apiErr.Fields["project"]) != `"read only"`) {
			t.Fatal(apiErr)
		}
	}
	if transport.CheckRedirect != nil {
		t.Fatal("caller client was modified")
	}
	for _, path := range []string{target.URL, "//" + target.Listener.Addr().String(), "/healthz#fragment"} {
		if _, err := client.Request(t.Context(), "GET", path, nil); err == nil {
			t.Errorf("accepted disallowed path %q", path)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := client.Request(ctx, "GET", "/healthz", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation was not preserved: %v", err)
	}
}

func TestDocumentWithQuotedVersion(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"key":"TEST-1","fields":{"description":{"type":"doc","version":"1","content":[]}}}`)
	}))
	defer server.Close()
	client, err := libticket.New(server.URL, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	issue, err := client.GetIssue(t.Context(), "TEST-1")
	if err != nil || issue.Fields.Description == nil || issue.Fields.Description.Version.String() != "1" {
		t.Fatalf("%+v: %v", issue, err)
	}
}
