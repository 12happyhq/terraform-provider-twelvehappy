package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A made-up key. No real key is used in any test.
const testKey = "mon_live_TESTKEY0123456789abcdef"

func newTest(t *testing.T, h http.HandlerFunc, retries int) (*Client, *[]time.Duration) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := New(Config{APIKey: testKey, BaseURL: srv.URL + "/v1", MaxRetries: retries, UserAgent: "terraform-provider-twelvehappy/1.2.3"})
	if err != nil {
		t.Fatal(err)
	}
	var waits []time.Duration
	c.sleep = func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	return c, &waits
}

func TestSendsKeyOnlyAsHeaderAndTheUserAgent(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testKey {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		if r.Header.Get("User-Agent") != "terraform-provider-twelvehappy/1.2.3" {
			t.Errorf("User-Agent = %q", r.Header.Get("User-Agent"))
		}
		if strings.Contains(r.URL.String(), testKey) {
			t.Error("the key is in the URL")
		}
		mustWrite(t, w, `{"data":{"id":"x"}}`)
	}, 0)

	var out struct{ Data struct{ ID string } }
	if err := c.Do(context.Background(), "GET", "/monitors/x", nil, &out); err != nil || out.Data.ID != "x" {
		t.Fatalf("out = %+v, err = %v", out, err)
	}
}

func TestA429IsRetriedAfterRetryAfterThenSucceeds(t *testing.T) {
	var n int32
	c, waits := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&n, 1) == 1 {
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(429)
			return
		}
		mustWrite(t, w, `{}`)
	}, 3)

	if err := c.Do(context.Background(), "POST", "/organizations/me/monitors", map[string]string{"a": "b"}, nil); err != nil {
		t.Fatal(err)
	}
	if n != 2 || len(*waits) != 1 || (*waits)[0] != 7*time.Second {
		t.Fatalf("calls = %d, waits = %v", n, *waits)
	}
}

func TestA429ForeverGivesADiagnosticAfterMaxRetries(t *testing.T) {
	var n int32
	c, waits := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&n, 1)
		w.Header().Set("Retry-After", "3600")
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(429)
		mustWrite(t, w, `{"title":"Too many requests","detail":"Slow down."}`)
	}, 2)

	err := c.Do(context.Background(), "GET", "/monitors/x", nil, nil)
	if Status(err) != 429 || !strings.Contains(err.Error(), "Too many requests. Slow down.") {
		t.Fatalf("err = %v", err)
	}
	if n != 3 {
		t.Fatalf("calls = %d, want 1 + 2 retries", n)
	}
	for _, w := range *waits {
		if w > maxWait {
			t.Fatalf("waited %v, more than the cap", w)
		}
	}
}

func TestAPostThatTimedOutIsNeverRetried(t *testing.T) {
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&n, 1)
		time.Sleep(300 * time.Millisecond)
	}))
	defer srv.Close()
	c, _ := New(Config{APIKey: testKey, BaseURL: srv.URL + "/v1", MaxRetries: 5, Timeout: 50 * time.Millisecond})
	c.sleep = func(context.Context, time.Duration) error { return nil }

	err := c.Do(context.Background(), "POST", "/organizations/me/monitors", map[string]string{}, nil)
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("err = %v", err)
	}
	if atomic.LoadInt32(&n) != 1 {
		t.Fatalf("the POST was sent %d times; it may already have created the thing", n)
	}
}

func TestA5xxOnAPostIsNotRetriedButOnAGetIs(t *testing.T) {
	var posts, gets int32
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			atomic.AddInt32(&posts, 1)
			w.WriteHeader(502)
			return
		}
		if atomic.AddInt32(&gets, 1) == 1 {
			w.WriteHeader(502)
			return
		}
		mustWrite(t, w, `{}`)
	}, 3)

	if err := c.Do(context.Background(), "POST", "/x", map[string]string{}, nil); Status(err) != 502 {
		t.Fatalf("POST err = %v", err)
	}
	if err := c.Do(context.Background(), "GET", "/x", nil, nil); err != nil {
		t.Fatalf("GET err = %v", err)
	}
	if posts != 1 || gets != 2 {
		t.Fatalf("posts = %d, gets = %d", posts, gets)
	}
}

func TestPutAndDeleteAreRetriedOn5xx(t *testing.T) {
	for _, method := range []string{"PUT", "DELETE"} {
		var n int32
		c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
			if atomic.AddInt32(&n, 1) == 1 {
				w.WriteHeader(503)
				return
			}
			w.WriteHeader(204)
		}, 2)
		if err := c.Do(context.Background(), method, "/x", nil, nil); err != nil || n != 2 {
			t.Fatalf("%s: err = %v, calls = %d", method, err, n)
		}
	}
}

func TestARedirectIsRefusedAndNotFollowed(t *testing.T) {
	var elsewhere int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&elsewhere, 1)
		if r.Header.Get("Authorization") != "" {
			t.Error("the key reached another host")
		}
	}))
	defer other.Close()
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/steal", http.StatusFound)
	}, 0)

	err := c.Do(context.Background(), "GET", "/x", nil, nil)
	if Status(err) != 302 || !strings.Contains(err.Error(), "redirect") {
		t.Fatalf("err = %v", err)
	}
	if elsewhere != 0 {
		t.Fatal("the redirect was followed")
	}
}

func TestProblemJSONBecomesADiagnosticWithItsFieldMessagesAndNeverTheBody(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(422)
		mustWrite(t, w, `{"title":"Validation failed","detail":"The given data was invalid.",
			"errors":{"target":["The target must be a URL."],"interval_seconds":["Too short."]},
			"debug":"BODY-TEXT-THAT-MUST-NOT-BE-SHOWN"}`)
	}, 0)

	err := c.Do(context.Background(), "POST", "/x", map[string]string{}, nil)
	msg := err.Error()
	for _, want := range []string{"HTTP 422", "Validation failed", "interval_seconds: Too short.", "target: The target must be a URL."} {
		if !strings.Contains(msg, want) {
			t.Errorf("%q is missing from %q", want, msg)
		}
	}
	if strings.Contains(msg, "BODY-TEXT") {
		t.Error("the response body was shown")
	}
	if strings.Index(msg, "interval_seconds") > strings.Index(msg, "target:") {
		t.Error("field messages are not in a stable order")
	}
}

func TestThe403PlanSentenceIsTheDiagnostic(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(403)
		mustWrite(t, w, `{"title":"Not on your plan","detail":"Your Free plan does not include maintenance windows.","plan":"free"}`)
	}, 0)

	err := c.Do(context.Background(), "POST", "/x", map[string]string{}, nil)
	if !strings.Contains(err.Error(), "Your Free plan does not include maintenance windows.") {
		t.Fatalf("err = %v", err)
	}
}

func TestTheKeyNeverAppearsInAnErrorEvenWhenTheAPIEchoesIt(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		mustWrite(t, w, `{"title":"Unauthenticated","detail":"Bad key `+testKey+`"}`)
	}, 0)

	err := c.Do(context.Background(), "GET", "/x", nil, nil)
	if strings.Contains(err.Error(), testKey) || !strings.Contains(err.Error(), "Bad key ***") {
		t.Fatalf("err = %v", err)
	}
}

func TestAnUnreachableAPIIsADiagnosticWithoutTheKey(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	c, _ := New(Config{APIKey: testKey, BaseURL: url + "/v1"})

	err := c.Do(context.Background(), "GET", "/x", nil, nil)
	if err == nil || !strings.Contains(err.Error(), "could not reach the 12happy API") || strings.Contains(err.Error(), testKey) {
		t.Fatalf("err = %v", err)
	}
}

func TestNotFoundIsRecognised(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(404) }, 0)

	if err := c.Do(context.Background(), "GET", "/x", nil, nil); !IsNotFound(err) {
		t.Fatalf("err = %v", err)
	}
	if IsNotFound(errors.New("other")) || IsNotFound(nil) {
		t.Fatal("IsNotFound is too eager")
	}
}

func TestNewRefusesWhatItShould(t *testing.T) {
	for name, cfg := range map[string]Config{
		"an empty key":          {},
		"plain http elsewhere":  {APIKey: testKey, BaseURL: "http://example.com/v1"},
		"a base URL that isn't": {APIKey: testKey, BaseURL: "nonsense"},
		"negative retries":      {APIKey: testKey, MaxRetries: -1},
	} {
		if _, err := New(cfg); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err := New(Config{APIKey: testKey, BaseURL: "http://127.0.0.1:1/v1"}); err != nil {
		t.Errorf("loopback http was refused: %v", err)
	}
}

func TestAContextCancelStopsTheWait(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(429)
	}))
	defer srv.Close()
	c, _ := New(Config{APIKey: testKey, BaseURL: srv.URL + "/v1", MaxRetries: 5})
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	start := time.Now()
	if err := c.Do(ctx, "GET", "/x", nil, nil); err == nil {
		t.Fatal("expected an error")
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("the wait ignored the context")
	}
}

func mustWrite(t *testing.T, w http.ResponseWriter, body string) {
	t.Helper()
	if _, err := w.Write([]byte(body)); err != nil {
		t.Errorf("write: %v", err)
	}
}
