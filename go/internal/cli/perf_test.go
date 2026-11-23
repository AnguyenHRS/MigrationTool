//go:build perf

package cli

// Phase 32i: posting throughput per number of workers, measured offline. `post` runs in
// process against liveFake behind a latency layer, on the UAT-shaped host perf.oc-test.com
// dialled to the fake (as breakerHost does), so no production switch is needed and nothing can
// reach a real OPERA Cloud.
//
//	go test -tags perf -run TestPostThroughput -v -timeout 2h ./internal/cli
//
// Knobs (environment): PERF_PROFILES (default 40) and PERF_RESERVATIONS (default 20) records,
// PERF_WORKERS (default "1,4,8,12,16"), PERF_LATENCY (per call, default "300ms,1s"),
// PERF_DIAL (cost of a new connection, TCP and TLS, default 150ms), PERF_THROTTLE (calls at
// once above which the fake answers 429, default 0 = never), PERF_IDLE ("default" = the
// transport as the tool builds it: Go's 2 idle connections per host before phase 32j, workers +
// 4 since; "workers" = the test sets workers + 4 itself, default both),
// PERF_AUDIT (phase 33b: "on", "off" or "on,off", the audit copy of accepted writes; default
// "on"), PERF_OUT (file for the result table).

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// perfLayer is the network in front of liveFake: every call but the token waits latency
// (outside the fake's lock, so the fake itself never serialises the calls), the profile
// search answers by name or keyword like OPERA (liveFake's returns every profile, which makes
// the cost grow with the square of the record count), and above throttle calls at once the
// answer is 429 with Retry-After 1.
type perfLayer struct {
	next     http.Handler
	fake     *liveFake
	latency  time.Duration
	throttle int

	inFlight  atomic.Int64
	calls     atomic.Int64
	writes    atomic.Int64
	throttled atomic.Int64
	busy      sync.Mutex
	durations []time.Duration
}

func (p *perfLayer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/oauth/v1/tokens" {
		p.next.ServeHTTP(w, r)
		return
	}
	start := time.Now()
	n := p.inFlight.Add(1)
	defer p.inFlight.Add(-1)
	p.calls.Add(1)
	if p.throttle > 0 && int(n) > p.throttle {
		p.throttled.Add(1)
		w.Header().Set("Retry-After", "1")
		http.Error(w, "too many requests", http.StatusTooManyRequests)
		return
	}
	if r.Method != http.MethodGet {
		p.writes.Add(1)
	}
	time.Sleep(p.latency)
	if r.Method == http.MethodGet && r.URL.Path == "/crm/v1/profiles" {
		p.search(w, r)
	} else {
		p.next.ServeHTTP(w, r)
	}
	p.busy.Lock()
	p.durations = append(p.durations, time.Since(start))
	p.busy.Unlock()
}

// search returns the stored profiles whose body holds the searched name or keyword value.
func (p *perfLayer) search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	want := q.Get("profileName")
	if want == "" {
		want = q.Get("keyword")
	}
	p.fake.mu.Lock()
	defer p.fake.mu.Unlock()
	var info []string
	for id, body := range p.fake.profiles {
		if want != "" && bytes.Contains(bytes.ToLower(body), []byte(`"`+strings.ToLower(want)+`"`)) {
			info = append(info, `{"profileIdList":[{"type":"Profile","id":"`+id+`"}]}`)
		}
	}
	fmt.Fprint(w, `{"profileSummaries":{"profileInfo":[`+strings.Join(info, ",")+`]}}`)
}

// letters spells n in lower-case letters (names with digits could read as invalid).
func letters(n int) string {
	s := ""
	for {
		s = string(rune('a'+n%26)) + s
		n /= 26
		if n == 0 {
			return s
		}
	}
}

// perfInput writes np guest profiles cloned from 49463 and nr reservations cloned from
// 29525401 (each with its own guest, all with the same travel agent, as an export has), plus
// the token file for their cards.
func perfInput(t *testing.T, dir string, np, nr int) (in, tokens string) {
	t.Helper()
	in = filepath.Join(dir, "in")
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(in, 0o755))
	prof := string(mustReadFile(t, "../../../testdata/samples/profile/49463.xml"))
	for i := 0; i < np; i++ {
		id := strconv.Itoa(600000 + i)
		x := strings.ReplaceAll(prof, "49463", id)
		x = strings.ReplaceAll(x, "Phua", "Phua"+letters(i))
		must(os.WriteFile(filepath.Join(in, id+".xml"), []byte(x), 0o644))
	}
	res := string(mustReadFile(t, "../../../testdata/samples/reservation/29525401.xml"))
	var tok strings.Builder
	tok.WriteString("reservationId,last4,expiry,token\n")
	for i := 0; i < nr; i++ {
		id := strconv.Itoa(70000000 + i)
		x := strings.ReplaceAll(res, "29525401", id)
		x = strings.ReplaceAll(x, "17250969", strconv.Itoa(80000000+i))
		x = strings.ReplaceAll(x, "Sahmat", "Sahmat"+letters(i))
		must(os.WriteFile(filepath.Join(in, id+".xml"), []byte(x), 0o644))
		fmt.Fprintf(&tok, "%s,1799,2027-12,tok_perf_%s\n", id, id)
	}
	tokens = filepath.Join(dir, "tokens.csv")
	must(os.WriteFile(tokens, []byte(tok.String()), 0o600))
	return in, tokens
}

type perfCase struct {
	workers  int
	latency  time.Duration
	dial     time.Duration
	throttle int
	idle     string // "default" or "workers"
}

type perfResult struct {
	perfCase
	wall                        time.Duration
	records                     int
	calls, writes, throttled    int64
	conns                       int64
	p50, p95                    time.Duration
	created, failed, unfinished int
	duplicates                  int
}

func runPerfCase(t *testing.T, c perfCase, np, nr int) perfResult {
	t.Helper()
	mux, fake := liveFakeHandler()
	layer := &perfLayer{next: mux, fake: fake, latency: c.latency, throttle: c.throttle}
	srv := httptest.NewUnstartedServer(layer)
	var conns atomic.Int64
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			conns.Add(1)
		}
	}
	srv.StartTLS()
	defer srv.Close()

	old := newHTTPClient
	newHTTPClient = func() *http.Client {
		tr := srv.Client().Transport.(*http.Transport).Clone()
		addr := srv.Listener.Addr().String()
		dialer := &net.Dialer{Timeout: 5 * time.Second}
		tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
			time.Sleep(c.dial) // a new connection's TCP and TLS round trips to OPERA Cloud
			return dialer.DialContext(ctx, network, addr)
		}
		tr.TLSClientConfig = &tls.Config{RootCAs: tr.TLSClientConfig.RootCAs, ServerName: "example.com"}
		if c.idle == "workers" {
			tr.MaxIdleConnsPerHost = c.workers + 4
		}
		return &http.Client{Transport: tr}
	}
	defer func() { newHTTPClient = old }()

	dir := t.TempDir()
	ownStateDir(t) // each fake is an OPERA Cloud of its own (phase 32m)
	env := writeEnv(t, "https://perf.oc-test.com", "")
	in, tokens := perfInput(t, dir, np, nr)
	settings := filepath.Join(dir, "settings.json")
	os.WriteFile(settings, []byte(fmt.Sprintf(`{"hotelTimeZone": "Asia/Bangkok", "defaultLanguage": "E", "workers": %d}`, c.workers)), 0o644)
	args := []string{"--env", env, "--settings", settings, "--store", filepath.Join(dir, "runs", "store.db"), "--tokens", tokens,
		"--mapping", "../../../mapping", "--catalogue", "../../../testdata/catalogue", "post", in}
	var stdout, stderr bytes.Buffer
	start := time.Now()
	code := run(context.Background(), args, &stdout, &stderr)
	wall := time.Since(start)
	var s struct {
		Profiles     struct{ Created, Matched, Failed, Unfinished int }
		Reservations struct{ Created, Failed, Unfinished int }
	}
	if err := json.Unmarshal(stdout.Bytes(), &s); err != nil {
		t.Fatalf("exit %d, no summary: %v\nstderr %s", code, err, stderr.String())
	}

	r := perfResult{perfCase: c, wall: wall, records: np + nr,
		calls: layer.calls.Load(), writes: layer.writes.Load(), throttled: layer.throttled.Load(), conns: conns.Load(),
		created:    s.Profiles.Created + s.Reservations.Created,
		failed:     s.Profiles.Failed + s.Reservations.Failed,
		unfinished: s.Profiles.Unfinished + s.Reservations.Unfinished}
	sort.Slice(layer.durations, func(i, j int) bool { return layer.durations[i] < layer.durations[j] })
	if n := len(layer.durations); n > 0 {
		r.p50, r.p95 = layer.durations[n/2], layer.durations[n*95/100]
	}
	// Duplicates: two stored profiles with the same surname, or two reservations with one PMSID.
	fake.mu.Lock()
	names := map[string]int{}
	for _, b := range fake.profiles {
		var d struct {
			Customer struct {
				PersonName []struct{ Surname string }
			}
			Company struct{ CompanyName string }
		}
		json.Unmarshal(b, &d)
		name := d.Company.CompanyName
		if len(d.Customer.PersonName) > 0 {
			name = d.Customer.PersonName[0].Surname
		}
		if name == "" {
			name = string(b) // unreadable: count the body itself
		}
		names[name]++
	}
	pms := map[string]int{}
	for _, p := range fake.resv {
		pms[p]++
	}
	fake.mu.Unlock()
	for _, n := range names {
		r.duplicates += n - 1
	}
	for _, n := range pms {
		r.duplicates += n - 1
	}
	if code != exitOK && r.failed == 0 && r.unfinished == 0 {
		t.Errorf("%+v: exit %d\n%s", c, code, stderr.String())
	}
	return r
}

func perfEnvList(name, def string) []string {
	v := os.Getenv(name)
	if v == "" {
		v = def
	}
	return strings.Split(v, ",")
}

func perfEnvInt(t *testing.T, name string, def int) int {
	v := os.Getenv(name)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return n
}

func TestPostThroughput(t *testing.T) {
	np, nr := perfEnvInt(t, "PERF_PROFILES", 40), perfEnvInt(t, "PERF_RESERVATIONS", 20)
	throttle := perfEnvInt(t, "PERF_THROTTLE", 0)
	dial, err := time.ParseDuration(perfEnvList("PERF_DIAL", "150ms")[0])
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	lines = append(lines, fmt.Sprintf("records %d (%d profiles, %d reservations), new connection %v, throttle %d", np+nr, np, nr, dial, throttle),
		"| audit | latency | idle conns | workers | wall | records/min | calls | calls/s | new conns | p50 call | p95 call | 429 | created | failed | unfinished | duplicates |",
		"|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|")
	defer func(old bool) { auditOff = old }(auditOff)
	for _, a := range perfEnvList("PERF_AUDIT", "on") {
		auditOff = a == "off"
		for _, l := range perfEnvList("PERF_LATENCY", "300ms,1s") {
			latency, err := time.ParseDuration(l)
			if err != nil {
				t.Fatal(err)
			}
			for _, idle := range perfEnvList("PERF_IDLE", "default,workers") {
				for _, ws := range perfEnvList("PERF_WORKERS", "1,4,8,12,16") {
					w, err := strconv.Atoi(ws)
					if err != nil {
						t.Fatal(err)
					}
					if w == 1 && idle == "workers" {
						continue // one worker uses one connection either way
					}
					c := perfCase{workers: w, latency: latency, dial: dial, throttle: throttle, idle: idle}
					r := runPerfCase(t, c, np, nr)
					line := fmt.Sprintf("| %s | %v | %s | %d | %.1f s | %.0f | %d | %.1f | %d | %d ms | %d ms | %d | %d | %d | %d | %d |",
						a, latency, idle, w, r.wall.Seconds(), float64(r.records)/r.wall.Minutes(), r.calls,
						float64(r.calls)/r.wall.Seconds(), r.conns, r.p50.Milliseconds(), r.p95.Milliseconds(),
						r.throttled, r.created, r.failed, r.unfinished, r.duplicates)
					t.Log(line)
					lines = append(lines, line)
					if r.duplicates != 0 {
						t.Errorf("%+v: %d duplicates", c, r.duplicates)
					}
				}
			}
		}
	}
	if out := os.Getenv("PERF_OUT"); out != "" {
		os.WriteFile(out, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
	}
}
