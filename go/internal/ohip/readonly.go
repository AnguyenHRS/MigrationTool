package ohip

import (
	"fmt"
	"net/http"
	"strings"
)

// ReadOnly wraps a transport so only GET requests (and the OAuth token POST) can leave the
// process. Commands that must not change the cloud (catalogue snapshot, mapping check,
// validate) use it, so a coding mistake cannot write to OPERA Cloud.
func ReadOnly(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return readOnly{base}
}

type readOnly struct{ base http.RoundTripper }

func (r readOnly) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method == http.MethodGet || req.Method == http.MethodHead ||
		(req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/oauth/v1/tokens")) {
		return r.base.RoundTrip(req)
	}
	return nil, fmt.Errorf("read-only mode: %s %s refused", req.Method, req.URL.Path)
}
