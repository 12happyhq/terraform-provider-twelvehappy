// Package client is the one small HTTP client the provider talks to the
// 12happy API with. No SDK: Bearer key, JSON in and out, problem+json errors.
//
// Rules that hold for every call:
//   - the key is sent only in the Authorization header, and never appears in an
//     error, a diagnostic or a log line (errors are scrubbed of it);
//   - https only, except for a machine's own loopback address (the tests);
//   - redirects are refused, so the key cannot be sent to another host;
//   - a 429 is retried after Retry-After (capped), and a 5xx or a network error
//     is retried for GET, PUT and DELETE. A POST that may have reached the server
//     is never retried: a second one could create the thing twice.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// DefaultBaseURL is the production API.
const DefaultBaseURL = "https://be.12hpy.com/v1"

// DefaultMaxRetries is how many times a retryable failure is tried again.
const DefaultMaxRetries = 5

// maxWait caps one wait for Retry-After.
const maxWait = 60 * time.Second

// Config is what the provider block gives the client.
type Config struct {
	APIKey     string
	BaseURL    string
	MaxRetries int
	UserAgent  string
	// Timeout is one request's limit. Zero means 30 seconds.
	Timeout time.Duration
}

// Client talks to the API. Safe for concurrent use.
type Client struct {
	base       string
	key        string
	ua         string
	maxRetries int
	http       *http.Client
	sleep      func(context.Context, time.Duration) error
}

// New checks the configuration and builds a client.
func New(cfg Config) (*Client, error) {
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, errors.New("the API key is empty")
	}
	base := cfg.BaseURL
	if base == "" {
		base = DefaultBaseURL
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return nil, errors.New("api_url is not a valid URL")
	}
	loopback := u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"
	if u.Scheme != "https" && (u.Scheme != "http" || !loopback) {
		return nil, errors.New("api_url must use https")
	}
	if cfg.MaxRetries < 0 {
		return nil, errors.New("max_retries must not be negative")
	}
	timeout := cfg.Timeout
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	ua := cfg.UserAgent
	if ua == "" {
		ua = "terraform-provider-twelvehappy/dev"
	}
	return &Client{
		base:       strings.TrimRight(base, "/"),
		key:        cfg.APIKey,
		ua:         ua,
		maxRetries: cfg.MaxRetries,
		http: &http.Client{
			Timeout: timeout,
			// Never follow a redirect: the key must not reach another host.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		sleep: sleepContext,
	}, nil
}

func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// APIError is a failed call, as a diagnostic: the status, the problem's title
// and detail, and for a 422 its field messages. Never the response body, never the key.
type APIError struct {
	Status int
	Title  string
	Detail string
	// Fields are the validation messages of a 422, by field name.
	Fields map[string][]string
}

func (e *APIError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "HTTP %d", e.Status)
	if e.Title != "" {
		b.WriteString(": " + e.Title)
	}
	if e.Detail != "" {
		b.WriteString(". " + e.Detail)
	}
	for _, name := range sortedKeys(e.Fields) {
		for _, m := range e.Fields[name] {
			b.WriteString("\n  " + name + ": " + m)
		}
	}
	return b.String()
}

// IsNotFound reports whether err is a 404: the thing is gone.
func IsNotFound(err error) bool {
	var e *APIError
	return errors.As(err, &e) && e.Status == http.StatusNotFound
}

// Status returns the HTTP status of an API error, or 0.
func Status(err error) int {
	var e *APIError
	if errors.As(err, &e) {
		return e.Status
	}
	return 0
}

// Do sends one request. body is encoded as JSON when not nil; a 2xx answer is
// decoded into out when out is not nil.
func (c *Client) Do(ctx context.Context, method, path string, body, out any) error {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return fmt.Errorf("encoding the request: %w", err)
		}
	}
	idempotent := method == http.MethodGet || method == http.MethodPut || method == http.MethodDelete

	for attempt := 0; ; attempt++ {
		status, raw, header, err := c.once(ctx, method, path, payload)

		retryable := false
		var wait time.Duration
		switch {
		case err != nil:
			// A network error or a timeout: the server may have acted on a POST.
			retryable = idempotent && ctx.Err() == nil
			wait = backoff(attempt)
		case status == http.StatusTooManyRequests:
			// The server did not act on it, whatever the method.
			retryable = true
			wait = retryAfter(header, attempt)
		case status >= 500 && idempotent:
			retryable = true
			wait = backoff(attempt)
		}

		if retryable && attempt < c.maxRetries {
			if serr := c.sleep(ctx, wait); serr != nil {
				return serr
			}
			continue
		}
		if err != nil {
			return c.scrub(fmt.Errorf("could not reach the 12happy API: %s", describeNetworkError(err)))
		}
		if status >= 200 && status <= 299 {
			if out == nil || len(raw) == 0 {
				return nil
			}
			if jerr := json.Unmarshal(raw, out); jerr != nil {
				return fmt.Errorf("the 12happy API answered with something that is not JSON (HTTP %d)", status)
			}
			return nil
		}
		return c.problem(status, raw)
	}
}

// once is a single attempt.
func (c *Client) once(ctx context.Context, method, path string, payload []byte) (int, []byte, http.Header, error) {
	var rd io.Reader
	if payload != nil {
		rd = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.ua)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return 0, nil, nil, err
	}
	return res.StatusCode, raw, res.Header, nil
}

// problem turns an error answer into an APIError: RFC 7807 title and detail,
// and for a 422 the field messages. Nothing else of the body is kept.
func (c *Client) problem(status int, raw []byte) error {
	e := &APIError{Status: status}
	var p struct {
		Title  string              `json:"title"`
		Detail string              `json:"detail"`
		Errors map[string][]string `json:"errors"`
	}
	if status >= 300 && status < 400 {
		e.Title = "the API answered with a redirect, which is not followed"
		return e
	}
	if json.Unmarshal(raw, &p) == nil {
		e.Title = c.clean(p.Title)
		e.Detail = c.clean(p.Detail)
		if status == http.StatusUnprocessableEntity && len(p.Errors) > 0 {
			e.Fields = make(map[string][]string, len(p.Errors))
			for k, msgs := range p.Errors {
				for _, m := range msgs {
					e.Fields[c.clean(k)] = append(e.Fields[c.clean(k)], c.clean(m))
				}
			}
		}
	}
	return e
}

// clean keeps one line of at most 300 characters and hides the key if the API echoed it.
func (c *Client) clean(s string) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)), " ")
	if c.key != "" {
		s = strings.ReplaceAll(s, c.key, "***")
	}
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

func (c *Client) scrub(err error) error {
	if c.key == "" {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), c.key, "***"))
}

// describeNetworkError says what went wrong without the URL, which can carry names we do not need to echo.
func describeNetworkError(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		if ue.Timeout() {
			return "the request timed out"
		}
		err = ue.Err
	}
	return err.Error()
}

func retryAfter(h http.Header, attempt int) time.Duration {
	if s := h.Get("Retry-After"); s != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil && n >= 0 {
			return minDuration(time.Duration(n)*time.Second, maxWait)
		}
	}
	return backoff(attempt)
}

func backoff(attempt int) time.Duration {
	d := time.Second << uint(minInt(attempt, 5))
	return minDuration(d, maxWait)
}

func minDuration(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func sortedKeys(m map[string][]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
