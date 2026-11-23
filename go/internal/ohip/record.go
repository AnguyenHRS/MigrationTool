package ohip

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"oxi2ohip/internal/crashpoint"
)

// Recorded is one OHIP call as the HttpRequest log keeps it: metadata only. The body, the query
// string and the headers (OAuth token, app key) are never handed out (hard rule 2).
type Recorded struct {
	Ctx      context.Context // the request's context (it names the job, see store.WithJob)
	Time     time.Time
	Method   string
	Path     string // URL path, without the query string
	Status   int    // 0: no answer
	Duration time.Duration
	Problem  string // OHIP's problem text of a non-2xx answer, or the transport error
	// Audit is the write's audit tag (phase 33b), set on an answered write only: the body as
	// the tool built it, never the one on the wire. CloudID is the Location header's ID when
	// the answer has one. nil for a read and for a write its wrapper did not tag.
	Audit *AuditTag
}

// problemBodyMax bounds the body read for the problem text of a failed call.
const problemBodyMax = 64 << 10

// CallSink receives the calls Record sees.
type CallSink interface {
	// Record gets a read (GET, HEAD) once it is answered.
	Record(Recorded)
	// Start gets a write (POST, PUT, PATCH, DELETE) before it is sent; the returned finish gets
	// it once answered. An error refuses the send: a write that could not be logged first is
	// never sent (phase 32c), and the caller sees a call that was not made.
	Start(Recorded) (finish func(Recorded), err error)
}

// Record reports every call that goes through base to sink. Placed under the retry layer, each
// try is one call. A non-2xx body is read for its problem text and handed back unread to the
// caller, so the client still decodes it.
func Record(base http.RoundTripper, sink CallSink) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return recorder{base: base, sink: sink}
}

type recorder struct {
	base http.RoundTripper
	sink CallSink
}

// isWrite: a method that can change something in OPERA Cloud.
func isWrite(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, "":
		return false
	}
	return true
}

// ErrNotLogged: a write refused because its call log row could not be written first.
var ErrNotLogged = errors.New("not sent: the call could not be logged first")

func (r recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	start := time.Now()
	c := Recorded{Ctx: req.Context(), Time: start, Method: req.Method, Path: req.URL.Path}
	report := r.sink.Record
	if isWrite(req.Method) {
		finish, err := r.sink.Start(c)
		if err != nil {
			if req.Body != nil {
				req.Body.Close()
			}
			return nil, fmt.Errorf("%w: %v", ErrNotLogged, err)
		}
		report = finish
		crashpoint.Hit("before-send")
	}
	resp, err := r.base.RoundTrip(req)
	c.Duration = time.Since(start)
	switch {
	case err != nil:
		c.Problem = err.Error()
	default:
		c.Status = resp.StatusCode
		if t := auditTagOf(req.Context()); t != nil && isWrite(req.Method) {
			a := *t // one copy per try: a retry must not see this try's answer
			if id := idFromLocation(resp.Header.Get("Location")); id != "" {
				a.CloudID = id
			}
			c.Audit = &a
		}
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, problemBodyMax))
			rest := resp.Body
			resp.Body = struct {
				io.Reader
				io.Closer
			}{io.MultiReader(bytes.NewReader(b), rest), rest}
			c.Problem = problemText(b)
		}
	}
	report(c)
	return resp, err
}
