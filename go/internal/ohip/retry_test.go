package ohip

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var fastRetry = RetryPolicy{Attempts: 3, Base: time.Millisecond, Max: 5 * time.Millisecond, PerAttempt: time.Second}

// TestRetryRules: 429 is repeated for every method, 5xx only for GET and PUT, 409 only for
// PUT. A POST that gets a 5xx is never repeated (it may have created the record).
func TestRetryRules(t *testing.T) {
	tests := []struct {
		method string
		status int
		calls  int32 // calls made with Attempts 3
	}{
		{"POST", 429, 3},
		{"POST", 500, 1},
		{"POST", 502, 1},
		{"POST", 409, 1},
		{"GET", 503, 3},
		{"GET", 409, 1},
		{"GET", 404, 1},
		{"PUT", 500, 3},
		{"PUT", 409, 3},
		{"PUT", 400, 1},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+http.StatusText(tt.status), func(t *testing.T) {
			var calls atomic.Int32
			var bodies []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				b, _ := io.ReadAll(r.Body)
				bodies = append(bodies, string(b))
				w.WriteHeader(tt.status)
			}))
			defer srv.Close()
			hc := &http.Client{Transport: Retry(http.DefaultTransport, fastRetry)}
			var body io.Reader
			if tt.method != "GET" {
				body = strings.NewReader(`{"a":1}`)
			}
			req, _ := http.NewRequest(tt.method, srv.URL, body)
			resp, err := hc.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != tt.status || calls.Load() != tt.calls {
				t.Errorf("status %d after %d calls, want %d calls", resp.StatusCode, calls.Load(), tt.calls)
			}
			for _, b := range bodies {
				if tt.method != "GET" && b != `{"a":1}` {
					t.Errorf("repeated body = %q", b)
				}
			}
		})
	}
}

func TestRetryRecoversAndHonoursRetryAfter(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(429)
			return
		}
		io.WriteString(w, "ok")
	}))
	defer srv.Close()
	hc := &http.Client{Transport: Retry(http.DefaultTransport, fastRetry)}
	resp, err := hc.Post(srv.URL, "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(b) != "ok" || calls.Load() != 2 {
		t.Errorf("status %d body %q calls %d", resp.StatusCode, b, calls.Load())
	}
}

// TestRetryTimeout: a GET that hangs is cut by the per-try timeout and repeated; a POST that
// hangs is not repeated.
func TestRetryTimeout(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	}))
	defer srv.Close()
	p := fastRetry
	p.PerAttempt = 50 * time.Millisecond
	hc := &http.Client{Transport: Retry(http.DefaultTransport, p)}

	if _, err := hc.Get(srv.URL); err == nil || calls.Load() != 3 {
		t.Errorf("GET: err %v after %d calls", err, calls.Load())
	}
	calls.Store(0)
	if _, err := hc.Post(srv.URL, "application/json", strings.NewReader("{}")); err == nil || calls.Load() != 1 {
		t.Errorf("POST: err %v after %d calls", err, calls.Load())
	}
}
