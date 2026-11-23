package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	"oxi2ohip/internal/auth"
	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/config"
	"oxi2ohip/internal/license"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/ohip"
)

// connectReadOnly loads .env, checks the UAT rule (inside config.Load) and returns an OHIP
// client whose transport refuses everything but GET and the token request: the commands
// using it must never change the cloud.
func connectReadOnly(g *globals, stderr io.Writer) (*ohip.Client, error) {
	return connect(g, true, stderr)
}

// connect returns an OHIP client on the run's shared HTTP client, with back-off retries
// (ohip.Retry) and, when readOnly, the read-only transport.
func connect(g *globals, readOnly bool, stderr io.Writer) (*ohip.Client, error) {
	return connectWith(g, readOnly, nil, stderr)
}

// retryPolicy is the back-off of every OHIP client (a var so tests can shorten it).
var retryPolicy = ohip.DefaultRetryPolicy

// connectWith is connect with each OHIP call (each try) reported to calls when it is set.
func connectWith(g *globals, readOnly bool, calls ohip.CallSink, stderr io.Writer) (*ohip.Client, error) {
	client, _, err := connectBreaker(g, readOnly, calls, nil, 0, stderr)
	return client, err
}

// idleConnTimeout is how long a kept connection may wait for the next call (Go's default).
const idleConnTimeout = 90 * time.Second

// poolTransport returns a transport that keeps workers + 4 idle connections to OPERA Cloud
// (phase 32j), and a func that drops them when the run ends. Go's default transport keeps 2
// idle per host, so with 8-16 workers most calls opened a new TLS connection (32i: 51-90 new
// connections for 60 records; 8-16 with workers + 4). The base is cloned, never changed: tests
// and the crashtest seam hand out shared transports (their dialler and TLS config are kept).
// workers 0 or a transport that is not an *http.Transport (test fakes): base unchanged.
func poolTransport(base http.RoundTripper, workers int) (http.RoundTripper, func()) {
	if workers <= 0 {
		return base, func() {}
	}
	if base == nil {
		base = http.DefaultTransport
	}
	t, ok := base.(*http.Transport)
	if !ok {
		return base, func() {}
	}
	tr := t.Clone()
	tr.MaxIdleConnsPerHost = workers + 4
	if tr.MaxIdleConns != 0 && tr.MaxIdleConns < tr.MaxIdleConnsPerHost {
		tr.MaxIdleConns = tr.MaxIdleConnsPerHost
	}
	tr.IdleConnTimeout = idleConnTimeout
	return tr, tr.CloseIdleConnections
}

// connectBreaker is connectWith with the outage breaker (phase 32f) in front of the retries,
// so a call tried several times counts once (nil: none), and, when workers > 0, a connection
// pool sized for that many calls at once (poolTransport). The returned func drops the pool's
// idle connections; call it when the run ends.
func connectBreaker(g *globals, readOnly bool, calls ohip.CallSink, br *ohip.Breaker, workers int, stderr io.Writer) (*ohip.Client, func(), error) {
	cfg, warnings, err := config.Load(g.env)
	for _, w := range warnings {
		fmt.Fprintln(stderr, "warning:", w)
	}
	if err != nil {
		return nil, nil, err
	}
	// A copy: the wrappers below must not pile up on a client shared between runs (tests hand
	// out one httptest client; a stale call log would point at a closed store).
	shared := newHTTPClient()
	c := *shared
	hc := &c
	var closeIdle func()
	hc.Transport, closeIdle = poolTransport(hc.Transport, workers)
	if readOnly {
		hc.Transport = ohip.ReadOnly(hc.Transport)
	}
	if calls != nil {
		hc.Transport = ohip.Record(hc.Transport, calls) // under the retry layer: one entry per try
	}
	// OPERA Cloud's Date header moves the licence clock forward (phase 30a).
	hc.Transport = license.ServerDate(hc.Transport)
	// The retry transport times each try itself; a client-wide timeout would cut the retries short.
	hc.Transport = ohip.Retry(hc.Transport, retryPolicy)
	if br != nil {
		hc.Transport = br.Wrap(hc.Transport)
	}
	hc.Timeout = 0
	client, err := ohip.New(cfg, auth.New(cfg, hc), hc)
	if err != nil {
		closeIdle()
		return nil, nil, err
	}
	return client, closeIdle, nil
}

// fetchCatalogue loads every cloud list once, read-only.
func fetchCatalogue(ctx context.Context, g *globals, stderr io.Writer) (*catalogue.Catalogue, error) {
	client, err := connectReadOnly(g, stderr)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	return catalogue.Fetch(ctx, client)
}

// runCatalogue handles
//   - `catalogue snapshot --out <dir>`: fetch the cloud lists (read-only) and write them;
//   - `catalogue from-mapping --base <snapshot> --out <dir>`: build the reference catalogue
//     from the mapping files' cloud codes, other lists copied from base (no network).
//
// Both print list sizes, sources and how well each mapping file's cloud codes are covered.
func runCatalogue(ctx context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	if len(args) == 0 || (args[0] != "snapshot" && args[0] != "from-mapping") {
		fmt.Fprintln(stderr, "usage: oxi2ohip catalogue snapshot --out <dir> | catalogue from-mapping --base <dir> --out <dir>")
		return exitError
	}
	sub := args[0]
	fs := newFlagSet("catalogue "+sub, g, stderr)
	out := fs.String("out", "", "folder to write the snapshot to")
	baseDir := fs.String("base", "", "from-mapping: snapshot of a real cloud for the lists no mapping file covers")
	if err := fs.Parse(args[1:]); err != nil {
		return exitError
	}
	fail := func(err error) int {
		fmt.Fprintf(stderr, "catalogue %s: %v\n", sub, err)
		return exitError
	}
	if *out == "" {
		return fail(fmt.Errorf("--out is required"))
	}
	if sub == "from-mapping" && *baseDir == "" {
		return fail(fmt.Errorf("--base is required"))
	}
	set, err := mapping.Load(g.mapping)
	if err != nil {
		return fail(err)
	}

	var cat *catalogue.Catalogue
	if sub == "snapshot" {
		cat, err = fetchCatalogue(ctx, g, stderr)
	} else {
		var base *catalogue.Catalogue
		if base, err = catalogue.Read(*baseDir); err == nil {
			cat, err = catalogue.FromMapping(set, base)
		}
	}
	if err != nil {
		return fail(err)
	}
	if err := cat.Write(*out); err != nil {
		return fail(err)
	}

	type listInfo struct {
		Codes  int    `json:"codes"`
		Source string `json:"source"`
	}
	lists := map[string]listInfo{}
	for _, name := range catalogue.ListNames() {
		lists[name] = listInfo{cat.Len(name), cat.Source(name)}
	}
	coverage := catalogue.MappingCoverage(set, cat)
	if coverage == nil {
		coverage = []catalogue.Coverage{}
	}
	summary := struct {
		Coverage []catalogue.Coverage `json:"coverage"`
		Lists    map[string]listInfo  `json:"lists"`
		Out      string               `json:"out"`
	}{coverage, lists, *out}
	if err := writeJSON(stdout, summary); err != nil {
		return fail(err)
	}
	return exitOK
}
