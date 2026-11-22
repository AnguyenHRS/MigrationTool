package ohip

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
)

// Breaker is the outage breaker of a live post (phase 32f). It counts the calls in a row that
// got no answer, a 5xx, a 401 or a 403; any other answer starts the count again. When the count
// reaches the limit it trips: OnTrip is told once, and every new call waits in Hold before it is
// sent, so the records under way do not fire into a dead server and a create whose answer was
// lost is verified only once OPERA Cloud answers again.
//
// Placed above Retry: a GET tried 4 times is one call. The hooks keep this package free of the
// orchestrator; they find the post's control in the request's context.
type Breaker struct {
	// OnTrip gets the reason when the breaker trips (called once per trip, outside the lock).
	OnTrip func(ctx context.Context, reason string)
	// Hold blocks a call while the breaker is tripped, until the post goes on (nil) or is stopped
	// (an error: the call is not sent).
	Hold func(ctx context.Context) error

	mu      sync.Mutex
	limit   int
	count   int
	tripped bool
}

// ErrHeldStopped: a call held during an outage was not sent because the post was stopped.
var ErrHeldStopped = errors.New("not sent: the post was stopped during an OPERA Cloud outage")

// NewBreaker returns a breaker with the limit 0 (off) until SetLimit.
func NewBreaker() *Breaker { return &Breaker{} }

// SetLimit sets the number of failed calls in a row that trips the breaker; 0 turns it off.
func (b *Breaker) SetLimit(n int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.limit = n
}

// Reset starts the count again and lets calls through (OPERA Cloud answers again).
func (b *Breaker) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.count, b.tripped = 0, false
}

// Tripped reports whether the breaker holds calls now.
func (b *Breaker) Tripped() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.tripped
}

type noHoldKey struct{}

// WithoutHold marks calls made with ctx as never held (the CLI's probe: it must reach OPERA Cloud
// while the post is paused). They are still counted.
func WithoutHold(ctx context.Context) context.Context {
	return context.WithValue(ctx, noHoldKey{}, true)
}

// Wrap returns base with the breaker in front of it.
func (b *Breaker) Wrap(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return breakerRT{b: b, base: base}
}

type breakerRT struct {
	b    *Breaker
	base http.RoundTripper
}

// isTokenCall: the OAuth token request runs under the token source's lock, so holding it would
// keep every other caller (the probe too) from getting a token.
func isTokenCall(req *http.Request) bool {
	return req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/oauth/v1/tokens")
}

func (t breakerRT) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	if t.b.Tripped() && t.b.Hold != nil && !isTokenCall(req) && ctx.Value(noHoldKey{}) == nil {
		if err := t.b.Hold(ctx); err != nil {
			if req.Body != nil {
				req.Body.Close()
			}
			return nil, fmt.Errorf("%s %s: %w", req.Method, req.URL.Path, ErrHeldStopped)
		}
		// The post goes on (Resume, or the probe got an answer): a fresh count.
		t.b.Reset()
	}
	resp, err := t.base.RoundTrip(req)
	t.b.observe(req, resp, err)
	return resp, err
}

// observe counts or resets on the outcome of one call.
func (b *Breaker) observe(req *http.Request, resp *http.Response, err error) {
	var what string
	switch {
	case err != nil:
		// The caller's own cancellation and a write refused before sending say nothing about
		// OPERA Cloud.
		if errors.Is(err, context.Canceled) || errors.Is(err, ErrNotLogged) || errors.Is(err, ErrHeldStopped) {
			return
		}
		what = "no answer"
	case resp.StatusCode >= 500 || resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		what = fmt.Sprintf("HTTP %d", resp.StatusCode)
	}
	b.mu.Lock()
	if what == "" {
		b.count = 0
		b.mu.Unlock()
		return
	}
	b.count++
	trip := b.limit > 0 && b.count >= b.limit && !b.tripped
	if trip {
		b.tripped = true
	}
	n := b.count
	b.mu.Unlock()
	if trip && b.OnTrip != nil {
		// The path only: the query string can hold names or IDs of guests.
		b.OnTrip(req.Context(), fmt.Sprintf("OPERA Cloud did not answer %d calls in a row (last: %s %s: %s)", n, req.Method, req.URL.Path, what))
	}
}
