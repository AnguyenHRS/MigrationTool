package cli

import (
	"context"
	"fmt"
	"io"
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
	return connectBreaker(g, readOnly, calls, nil, stderr)
}

// connectBreaker is connectWith with the outage breaker (phase 32f) in front of the retries,
// so a call tried several times counts once; nil: none.
func connectBreaker(g *globals, readOnly bool, calls ohip.CallSink, br *ohip.Breaker, stderr io.Writer) (*ohip.Client, error) {
	cfg, warnings, err := config.Load(g.env)
	for _, w := range warnings {
		fmt.Fprintln(stderr, "warning:", w)
	}
	if err != nil {
		return nil, err
	}
	// A copy: the wrappers below must not pile up on a client shared between runs (tests hand
	// out one httptest client; a stale call log would point at a closed store).
	shared := newHTTPClient()
	c := *shared
	hc := &c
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
	return ohip.New(cfg, auth.New(cfg, hc), hc)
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
