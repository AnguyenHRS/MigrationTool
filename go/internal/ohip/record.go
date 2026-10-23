package ohip

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"time"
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
}

// problemBodyMax bounds the body read for the problem text of a failed call.
const problemBodyMax = 64 << 10

// Record reports every call that goes through base to sink. Placed under the retry layer, each
// try is one call. A non-2xx body is read for its problem text and handed back unread to the
// caller, so the client still decodes it.
func Record(base http.RoundTripper, sink func(Recorded)) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return recorder{base: base, sink: sink}
}

type recorder struct {
	base http.RoundTripper
	sink func(Recorded)
}

func (r recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	start := time.Now()
	resp, err := r.base.RoundTrip(req)
	c := Recorded{Ctx: req.Context(), Time: start, Method: req.Method, Path: req.URL.Path, Duration: time.Since(start)}
	switch {
	case err != nil:
		c.Problem = err.Error()
	default:
		c.Status = resp.StatusCode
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
	r.sink(c)
	return resp, err
}
