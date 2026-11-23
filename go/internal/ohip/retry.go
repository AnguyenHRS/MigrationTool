package ohip

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"strconv"
	"time"
)

// RetryPolicy configures Retry. The zero value is not useful; use DefaultRetryPolicy.
type RetryPolicy struct {
	Attempts   int           // total tries per request, the first included
	Base       time.Duration // first back-off; doubled after each try
	Max        time.Duration // back-off cap, also the cap for Retry-After
	PerAttempt time.Duration // timeout of one try (0 = none)
}

// DefaultRetryPolicy: 4 tries over about 15 s, one minute per try.
var DefaultRetryPolicy = RetryPolicy{Attempts: 4, Base: time.Second, Max: 30 * time.Second, PerAttempt: time.Minute}

// Retry wraps a transport with back-off retries (go/CLAUDE.md, decisions.md 2026-10-08):
//
//   - 429 on any method: the gateway throttled the call before OPERA saw it, so a repeat is safe;
//   - 5xx and network errors (timeouts) on GET and PUT, which are idempotent;
//   - 409 on PUT only ("being changed by another user").
//
// A POST that times out or gets a 5xx is never repeated here: it may have created the record,
// so the caller must verify before creating again (no blind create retry). The same holds for
// a PUT that adds rather than replaces (routing, keyword and note adds, an update with a new
// sub-record, a block status hop): its caller marks the context with NoRepeat and reads the
// record before sending again (phase 32l, review H2).
func Retry(base http.RoundTripper, p RetryPolicy) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return retry{base: base, p: p}
}

type noRepeatKey struct{}

// NoRepeat marks a request whose timeout or 5xx must not be repeated by Retry, because OPERA
// may have stored the first try and a second one would add the same thing again. A 429 (the
// gateway refused it) and a 409 on PUT (the record was locked) are still repeated: nothing was
// stored.
func NoRepeat(ctx context.Context) context.Context {
	return context.WithValue(ctx, noRepeatKey{}, true)
}

// IsNoRepeat reports whether ctx carries NoRepeat.
func IsNoRepeat(ctx context.Context) bool {
	v, _ := ctx.Value(noRepeatKey{}).(bool)
	return v
}

type retry struct {
	base http.RoundTripper
	p    RetryPolicy
}

func (r retry) RoundTrip(req *http.Request) (*http.Response, error) {
	for try := 1; ; try++ {
		resp, err := r.once(req)
		if try >= r.p.Attempts || !r.retryable(req.Method, IsNoRepeat(req.Context()), resp, err) {
			return resp, err
		}
		wait := r.backoff(try, resp)
		if resp != nil {
			io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
			resp.Body.Close()
		}
		if req.Body != nil && req.GetBody == nil {
			return nil, fmt.Errorf("%s %s: cannot repeat a request whose body cannot be re-read", req.Method, req.URL.Path)
		}
		select {
		case <-req.Context().Done():
			return nil, req.Context().Err()
		case <-time.After(wait):
		}
	}
}

// once sends one try with its own timeout. The timeout's cancel runs when the body is
// closed, so a slow body read is covered too.
func (r retry) once(req *http.Request) (*http.Response, error) {
	try := req
	if req.GetBody != nil && req.Body != nil {
		body, err := req.GetBody()
		if err != nil {
			return nil, err
		}
		try = req.Clone(req.Context())
		try.Body = body
	}
	if r.p.PerAttempt <= 0 {
		return r.base.RoundTrip(try)
	}
	ctx, cancel := context.WithTimeout(req.Context(), r.p.PerAttempt)
	resp, err := r.base.RoundTrip(try.WithContext(ctx))
	if err != nil {
		cancel()
		return nil, err
	}
	resp.Body = cancelOnClose{resp.Body, cancel}
	return resp, nil
}

func (r retry) retryable(method string, noRepeat bool, resp *http.Response, err error) bool {
	idempotent := (method == http.MethodGet || method == http.MethodHead || method == http.MethodPut) && !noRepeat
	if err != nil {
		// The caller's own cancellation is final; a try's timeout or a broken connection is not.
		return idempotent && !errors.Is(err, context.Canceled)
	}
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		return true
	case resp.StatusCode >= 500:
		return idempotent
	case resp.StatusCode == http.StatusConflict:
		return method == http.MethodPut
	}
	return false
}

// backoff honours Retry-After (seconds) when the server sends it, else doubles Base with
// jitter so parallel workers do not retry in step.
func (r retry) backoff(try int, resp *http.Response) time.Duration {
	if resp != nil {
		if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s >= 0 {
			return min(time.Duration(s)*time.Second, r.p.Max)
		}
	}
	d := r.p.Base << (try - 1)
	if d <= 0 || d > r.p.Max {
		d = r.p.Max
	}
	return d/2 + rand.N(d/2+1)
}

type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c cancelOnClose) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}
