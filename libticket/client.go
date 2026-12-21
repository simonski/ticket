// Package libticket provides an HTTP client for the Ticket API.
package libticket

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const maxResponseBytes = 32 << 20

// Client can be shared by concurrent callers.
type Client struct {
	origin string
	token  string
	http   http.Client
}

// New connects to an HTTPS origin or a loopback HTTP origin. Pass nil to use
// the default transport and a 20-second timeout. Redirects are returned to the
// caller so credentials stay on the configured origin.
func New(origin, token string, client *http.Client) (*Client, error) {
	base, err := url.Parse(origin)
	if err != nil || base.Hostname() == "" || base.User != nil || base.RawQuery != "" || base.ForceQuery || base.Fragment != "" ||
		(base.Path != "" && base.Path != "/") ||
		(base.Scheme != "https" && !(base.Scheme == "http" && (base.Hostname() == "localhost" || base.Hostname() == "127.0.0.1" || base.Hostname() == "::1"))) {
		return nil, errors.New("Ticket URL must be an HTTPS origin or loopback HTTP origin")
	}
	configured := http.Client{Timeout: 20 * time.Second}
	if client != nil {
		configured = *client
	}
	configured.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{origin: strings.TrimSuffix(base.String(), "/"), token: strings.TrimSpace(token), http: configured}, nil
}

// Origin returns the configured server origin without a trailing slash.
func (c *Client) Origin() string { return c.origin }

// WithToken returns a client using the same transport and a different token.
func (c *Client) WithToken(token string) *Client {
	next := *c
	next.token = strings.TrimSpace(token)
	return &next
}

// APIError reports a non-2xx HTTP response. Messages and Fields are available
// when Ticket returned its JSON error envelope.
type APIError struct {
	StatusCode int
	Status     string
	Messages   []string                   `json:"errorMessages"`
	Fields     map[string]json.RawMessage `json:"errors"`
}

func (e *APIError) Error() string {
	if len(e.Messages) == 0 {
		return e.Status
	}
	return e.Status + ": " + strings.Join(e.Messages, ", ")
}

// Request sends an origin-relative request with an optional raw JSON body.
// The response is returned unchanged, up to 32 MiB.
func (c *Client) Request(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	target, err := url.Parse(path)
	if err != nil || target.IsAbs() || target.Host != "" || target.Fragment != "" || !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return nil, errors.New("request requires a path on the configured Ticket server")
	}
	req, err := http.NewRequestWithContext(ctx, method, c.origin+path, bytes.NewReader(body)) // #nosec G704 -- URL is constrained to the caller-configured origin.
	if err != nil {
		return nil, err
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	req.Header.Set("Accept", "application/json")
	if len(body) != 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req) // #nosec G704 -- The caller configures the origin and redirects are disabled.
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxResponseBytes {
		return nil, errors.New("Ticket response exceeded 32 MiB")
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		result := &APIError{}
		_ = json.Unmarshal(data, result)
		result.Status, result.StatusCode = resp.Status, resp.StatusCode
		return nil, result
	}
	return data, nil
}

func requestJSON[T any](ctx context.Context, c *Client, method, path string, input any) (result T, err error) {
	var body []byte
	if input != nil {
		body, err = json.Marshal(input)
		if err != nil {
			return result, err
		}
	}
	data, err := c.Request(ctx, method, path, body)
	if err != nil || len(data) == 0 {
		return result, err
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return result, fmt.Errorf("decode Ticket response: %w", err)
	}
	return result, nil
}
