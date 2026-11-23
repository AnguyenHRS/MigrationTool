package cli

import (
	"bytes"
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"oxi2ohip/internal/ohip"
)

// outage is a fake OPERA Cloud (liveFake) that goes down mid-run (phase 32f): the downAt-th
// profile or company create is stored and then answered 503 (the record exists, the tool never
// learns its ID), and from then on every call but the token gets 503 until the business date
// (the CLI's probe) was asked backAfter times while down (0: never back by itself).
type outage struct {
	mu        sync.Mutex
	next      http.Handler
	downAt    int
	backAfter int
	creates   int
	down      bool
	probes    int // business date calls while down
	refused   int // calls answered 503
}

func (o *outage) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	o.mu.Lock()
	if r.URL.Path == "/oauth/v1/tokens" {
		o.mu.Unlock()
		o.next.ServeHTTP(w, r)
		return
	}
	if o.down {
		if strings.HasSuffix(r.URL.Path, "/businessDate") {
			o.probes++
			if o.backAfter > 0 && o.probes >= o.backAfter {
				o.down = false
				o.mu.Unlock()
				o.next.ServeHTTP(w, r)
				return
			}
		}
		o.refused++
		o.mu.Unlock()
		http.Error(w, "service unavailable", http.StatusServiceUnavailable)
		return
	}
	create := r.Method == http.MethodPost && (r.URL.Path == "/crm/v1/profiles" || r.URL.Path == "/crm/v1/companies")
	if create {
		o.creates++
	}
	if create && o.creates == o.downAt {
		o.down = true
		o.mu.Unlock()
		o.next.ServeHTTP(httptest.NewRecorder(), r) // stored, answer lost
		http.Error(w, "service unavailable", http.StatusServiceUnavailable)
		return
	}
	o.mu.Unlock()
	o.next.ServeHTTP(w, r)
}

func (o *outage) up() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.down = false
}

// breakerHost serves h as a UAT-shaped host: the .env names breaker.oc-test.com and every call
// is dialled to the fake, so no production switch is needed (as the crash-test harness does).
func breakerHost(t *testing.T, h http.Handler) string {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	old := newHTTPClient
	newHTTPClient = func() *http.Client {
		tr := srv.Client().Transport.(*http.Transport).Clone()
		addr := srv.Listener.Addr().String()
		dialer := &net.Dialer{Timeout: 5 * time.Second}
		tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, addr)
		}
		tr.TLSClientConfig = &tls.Config{RootCAs: tr.TLSClientConfig.RootCAs, ServerName: "example.com"}
		return &http.Client{Transport: tr}
	}
	t.Cleanup(func() { newHTTPClient = old })
	ownStateDir(t) // each fake is an OPERA Cloud of its own: its own hotel records (phase 32m)
	return writeEnv(t, "https://breaker.oc-test.com", "")
}

// fastBreakerTimings shortens the retries, the verify waits and the probe for a test.
func fastBreakerTimings(t *testing.T, tries int) {
	oldR, oldV, oldE, oldT := retryPolicy, verifyDelays, probeEvery, probeTries
	retryPolicy = ohip.RetryPolicy{Attempts: 2, Base: time.Millisecond, Max: 2 * time.Millisecond, PerAttempt: 10 * time.Second}
	verifyDelays = []time.Duration{20 * time.Millisecond, 20 * time.Millisecond}
	probeEvery, probeTries = 50*time.Millisecond, tries
	t.Cleanup(func() { retryPolicy, verifyDelays, probeEvery, probeTries = oldR, oldV, oldE, oldT })
}

type breakerRun struct {
	Out      string
	Stopped  bool
	NotSent  map[string]int
	Profiles struct{ Created, Matched, Skipped, Failed, Invalid, Unfinished int }
}

// breakerPost runs `post` on in and returns its exit code, summary and stderr.
func breakerPost(t *testing.T, env, dir, in string, pauseAfter int) (int, breakerRun, string) {
	t.Helper()
	settings := filepath.Join(dir, "settings.json")
	os.WriteFile(settings, []byte(fmt.Sprintf(`{"hotelTimeZone": "Asia/Bangkok", "workers": 2, "pauseAfterErrors": %d}`, pauseAfter)), 0o644)
	args := []string{"--env", env, "--settings", settings, "--store", filepath.Join(dir, "runs", "store.db"),
		"--mapping", "../../../mapping", "--catalogue", "../../../testdata/catalogue", "post", in}
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), args, &stdout, &stderr)
	var s breakerRun
	if err := json.Unmarshal(stdout.Bytes(), &s); err != nil {
		t.Fatalf("exit %d, no summary: %v\nstderr %s", code, err, stderr.String())
	}
	return code, s, stderr.String()
}

// breakerFolder copies 12 profile samples into a new folder.
func breakerFolder(t *testing.T) (dir, in string) {
	t.Helper()
	dir = t.TempDir()
	in = filepath.Join(dir, "in")
	os.MkdirAll(in, 0o755)
	names, _ := filepath.Glob("../../../testdata/samples/profile/*.xml")
	sort.Strings(names)
	for _, n := range names[:12] {
		os.WriteFile(filepath.Join(in, filepath.Base(n)), mustReadFile(t, n), 0o644)
	}
	return dir, in
}

// cloudProfiles is the profiles a run never interrupted leaves in the cloud: the baseline.
func cloudProfiles(t *testing.T) int {
	t.Helper()
	h, f := liveFakeHandler()
	env := breakerHost(t, h)
	dir, in := breakerFolder(t)
	breakerPost(t, env, dir, in, 5)
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.profiles) < 8 {
		t.Fatalf("baseline has %d profiles: too few to test", len(f.profiles))
	}
	return len(f.profiles)
}

func inflightJobs(t *testing.T, dir string) int {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, "runs", "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM jobs WHERE status = 'inflight'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestBreakerPausesOnOutage (phase 32f): OPERA Cloud goes down after the 3rd create (whose
// answer is lost although it was stored) and comes back at the CLI's 6th probe. The breaker
// pauses the post instead of failing the folder, the probe resumes it, the rest of the folder
// is posted in the same run, and a re-post leaves exactly the profiles of a run never
// interrupted, with nothing inflight.
func TestBreakerPausesOnOutage(t *testing.T) {
	fastBreakerTimings(t, 10)
	want := cloudProfiles(t)
	// The verify of the lost create waits longer than the breaker takes to trip, so it is held
	// and runs once OPERA Cloud answers again: found, not created twice, not left unfinished.
	verifyDelays = []time.Duration{100 * time.Millisecond, 100 * time.Millisecond}

	h, f := liveFakeHandler()
	// Back at the 6th probe (each failed probe is 2 tries), about 300 ms after the trip: longer
	// than both verify waits, so without the hold the lost create would end unfinished.
	o := &outage{next: h, downAt: 3, backAfter: 11}
	env := breakerHost(t, o)
	dir, in := breakerFolder(t)
	_, s, stderr := breakerPost(t, env, dir, in, 2)
	for _, line := range []string{"paused: OPERA Cloud did not answer 2 calls in a row", "try 1 of 10", "OPERA Cloud answers again; the post goes on"} {
		if !strings.Contains(stderr, line) {
			t.Errorf("stderr lacks %q:\n%s", line, stderr)
		}
	}
	log, _ := os.ReadFile(filepath.Join(s.Out, "post.log"))
	if !strings.Contains(string(log), "paused: OPERA Cloud") || !strings.Contains(string(log), "the post goes on") {
		t.Errorf("post.log lacks the pause:\n%s", log)
	}
	// Only the other worker's record, whose call tripped the breaker, ends unfinished; the lost
	// create was verified after the outage, none failed, none was kept back, the rest were
	// posted after the outage.
	p := s.Profiles
	if s.Stopped || len(s.NotSent) > 0 || p.Failed > 0 || p.Unfinished > 1 || p.Created+p.Matched < want-1 {
		t.Errorf("first run: %+v", s)
	}
	f.mu.Lock()
	after1 := len(f.profiles)
	f.mu.Unlock()
	if after1 > want {
		t.Fatalf("first run: %d profiles in the cloud, a run never interrupted has %d", after1, want)
	}

	// The re-post verifies the unfinished records: nothing twice, nothing left inflight.
	breakerPost(t, env, dir, in, 2)
	f.mu.Lock()
	got := len(f.profiles)
	f.mu.Unlock()
	if got != want {
		t.Errorf("%d profiles in the cloud after the re-post, want %d (none twice)", got, want)
	}
	if n := inflightJobs(t, dir); n != 0 {
		t.Errorf("%d jobs inflight after the re-post", n)
	}
}

// TestBreakerStopsAfterTries: OPERA Cloud does not come back; after probeTries failed probes the
// CLI stops the post gracefully, the run ends with its summary (stopped, the rest not sent), and
// once OPERA Cloud is back a re-post completes the folder with nothing twice and nothing inflight.
func TestBreakerStopsAfterTries(t *testing.T) {
	fastBreakerTimings(t, 3)
	want := cloudProfiles(t)

	h, f := liveFakeHandler()
	o := &outage{next: h, downAt: 3} // never back by itself
	env := breakerHost(t, o)
	dir, in := breakerFolder(t)
	code, s, stderr := breakerPost(t, env, dir, in, 5)
	if !strings.Contains(stderr, "stopped: OPERA Cloud did not answer after 3 tries") {
		t.Errorf("stderr lacks the stop:\n%s", stderr)
	}
	if code != exitProblems || !s.Stopped || s.NotSent["profiles"] == 0 {
		t.Errorf("exit %d, summary %+v: want stopped with records not sent", code, s)
	}

	o.up()
	breakerPost(t, env, dir, in, 5)
	f.mu.Lock()
	got := len(f.profiles)
	f.mu.Unlock()
	if got != want {
		t.Errorf("%d profiles after the re-post, want %d", got, want)
	}
	if n := inflightJobs(t, dir); n != 0 {
		t.Errorf("%d jobs inflight after the re-post", n)
	}
}
