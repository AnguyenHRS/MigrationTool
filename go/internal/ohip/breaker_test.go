package ohip

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeRT answers each call with the next outcome of its script: a status, or 0 for no answer.
type fakeRT struct {
	script []int
	calls  atomic.Int32
	err    error // the error of a 0 outcome (nil: a transport error)
}

func (f *fakeRT) RoundTrip(req *http.Request) (*http.Response, error) {
	i := int(f.calls.Add(1)) - 1
	s := 200
	if i < len(f.script) {
		s = f.script[i]
	}
	if s == 0 {
		if f.err != nil {
			return nil, f.err
		}
		return nil, errors.New("connection refused")
	}
	return &http.Response{StatusCode: s, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}, Request: req}, nil
}

func get(t *testing.T, rt http.RoundTripper, ctx context.Context, method, path string) {
	t.Helper()
	req, _ := http.NewRequestWithContext(ctx, method, "https://x.oc-test.com"+path+"?name=SECRET", nil)
	if resp, err := rt.RoundTrip(req); err == nil {
		resp.Body.Close()
	}
}

// TestBreakerCounts: which answers count, which reset, and when the breaker trips.
func TestBreakerCounts(t *testing.T) {
	tests := []struct {
		name   string
		limit  int
		script []int
		err    error
		trips  bool
	}{
		{"five 503 trip", 5, []int{503, 503, 503, 503, 503}, nil, true},
		{"a 200 resets", 5, []int{503, 503, 503, 503, 200, 503, 503, 503, 503}, nil, false},
		{"401 and 403 count", 5, []int{401, 403, 401, 500, 502}, nil, true},
		{"404 resets", 5, []int{503, 503, 503, 503, 404, 503, 503, 503, 503}, nil, false},
		{"400 resets", 3, []int{503, 503, 400, 503, 503}, nil, false},
		{"no answer counts", 3, []int{0, 0, 0}, nil, true},
		{"own cancel neither", 3, []int{503, 503, 0, 0, 0}, context.Canceled, false},
		{"not logged neither", 3, []int{503, 503, 0, 0, 0}, ErrNotLogged, false},
		{"limit 0 is off", 0, []int{503, 503, 503, 503, 503, 503, 503, 503}, nil, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			b := NewBreaker()
			b.SetLimit(tc.limit)
			var reasons []string
			b.OnTrip = func(_ context.Context, r string) { reasons = append(reasons, r) }
			rt := b.Wrap(&fakeRT{script: tc.script, err: tc.err})
			for range tc.script {
				get(t, rt, context.Background(), http.MethodGet, "/crm/v1/profiles")
			}
			if b.Tripped() != tc.trips || (len(reasons) == 1) != tc.trips {
				t.Fatalf("tripped %v, reasons %q; want trip %v", b.Tripped(), reasons, tc.trips)
			}
			if tc.trips && (!strings.Contains(reasons[0], "GET /crm/v1/profiles") || strings.Contains(reasons[0], "SECRET")) {
				t.Errorf("reason %q: want the path, never the query", reasons[0])
			}
		})
	}
}

// TestBreakerAboveRetry: a GET tried 4 times by Retry counts once.
func TestBreakerAboveRetry(t *testing.T) {
	b := NewBreaker()
	b.SetLimit(2)
	f := &fakeRT{script: []int{503, 503, 503, 503}}
	rt := b.Wrap(Retry(f, RetryPolicy{Attempts: 4, Base: time.Millisecond, Max: time.Millisecond}))
	get(t, rt, context.Background(), http.MethodGet, "/crm/v1/profiles")
	if f.calls.Load() != 4 || b.Tripped() {
		t.Fatalf("%d tries, tripped %v: want 4 tries counted once", f.calls.Load(), b.Tripped())
	}
}

// TestBreakerHolds: while tripped a new call waits in Hold and is not sent when Hold refuses;
// after Hold lets it go the count starts again. The token request and a WithoutHold call are
// never held.
func TestBreakerHolds(t *testing.T) {
	b := NewBreaker()
	b.SetLimit(2)
	release := make(chan error)
	var held atomic.Int32
	b.Hold = func(ctx context.Context) error { held.Add(1); return <-release }
	f := &fakeRT{script: []int{503, 503}}
	rt := b.Wrap(f)
	get(t, rt, context.Background(), http.MethodGet, "/a")
	get(t, rt, context.Background(), http.MethodGet, "/a")
	if !b.Tripped() {
		t.Fatal("not tripped")
	}
	// Not held: the token request and the probe.
	get(t, rt, context.Background(), http.MethodPost, "/oauth/v1/tokens")
	get(t, rt, WithoutHold(context.Background()), http.MethodGet, "/bof/v1/hotels/X/businessDate")
	if held.Load() != 0 || f.calls.Load() != 4 {
		t.Fatalf("held %d, sent %d: want 0 held, 4 sent", held.Load(), f.calls.Load())
	}

	// A held call refused: not sent.
	done := make(chan error)
	go func() {
		req, _ := http.NewRequest(http.MethodPost, "https://x.oc-test.com/crm/v1/profiles", strings.NewReader("{}"))
		_, err := rt.RoundTrip(req)
		done <- err
	}()
	release <- errors.New("post stopped")
	if err := <-done; !errors.Is(err, ErrHeldStopped) || f.calls.Load() != 4 {
		t.Fatalf("err %v, sent %d: want ErrHeldStopped and nothing sent", err, f.calls.Load())
	}

	// A held call let go: sent, and the breaker is reset.
	go func() {
		req, _ := http.NewRequest(http.MethodGet, "https://x.oc-test.com/crm/v1/profiles", nil)
		resp, err := rt.RoundTrip(req)
		if err == nil {
			resp.Body.Close()
		}
		done <- err
	}()
	release <- nil
	if err := <-done; err != nil || f.calls.Load() != 5 || b.Tripped() {
		t.Fatalf("err %v, sent %d, tripped %v: want sent and reset", err, f.calls.Load(), b.Tripped())
	}
}
