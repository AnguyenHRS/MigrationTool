package cli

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
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestPoolTransport (phase 32j): the post's transport keeps workers + 4 idle connections and
// is a clone, so the shared transport handed out by newHTTPClient is never changed.
func TestPoolTransport(t *testing.T) {
	if rt, _ := poolTransport(nil, 0); rt != nil {
		t.Errorf("workers 0 must leave the base alone, got %T", rt)
	}

	rt, closeIdle := poolTransport(nil, 12)
	tr, ok := rt.(*http.Transport)
	if !ok || tr == http.DefaultTransport {
		t.Fatalf("nil base must become a clone of the default transport, got %T", rt)
	}
	if tr.MaxIdleConnsPerHost != 16 || tr.IdleConnTimeout != 90*time.Second || tr.Proxy == nil {
		t.Errorf("default clone: per host %d, idle timeout %v, proxy kept %v", tr.MaxIdleConnsPerHost, tr.IdleConnTimeout, tr.Proxy != nil)
	}
	closeIdle()

	dialled := false
	base := &http.Transport{MaxIdleConns: 5, DialContext: func(context.Context, string, string) (net.Conn, error) {
		dialled = true
		return nil, fmt.Errorf("no network")
	}}
	rt, _ = poolTransport(base, 8)
	tr = rt.(*http.Transport)
	if tr == base || base.MaxIdleConnsPerHost != 0 || base.IdleConnTimeout != 0 {
		t.Errorf("the base transport was changed: %+v", base)
	}
	if tr.MaxIdleConnsPerHost != 12 || tr.MaxIdleConns != 12 {
		t.Errorf("clone: per host %d, total %d; want 12, 12", tr.MaxIdleConnsPerHost, tr.MaxIdleConns)
	}
	tr.DialContext(context.Background(), "tcp", "x:443")
	if !dialled {
		t.Error("the base's dialler was not kept")
	}

	fake := noNetwork{t}
	if rt, _ := poolTransport(fake, 8); rt != fake {
		t.Errorf("a RoundTripper that is not an *http.Transport must be left alone, got %T", rt)
	}
}

// slowCloud is liveFake behind a network delay: every call but the token waits latency, so the
// workers' calls overlap; the profile search answers by name like OPERA (liveFake's returns every
// profile). It counts the calls under way at once.
type slowCloud struct {
	next     http.Handler
	fake     *liveFake
	latency  time.Duration
	inFlight atomic.Int64
	peak     atomic.Int64
}

func (s *slowCloud) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/oauth/v1/tokens" {
		s.next.ServeHTTP(w, r)
		return
	}
	n := s.inFlight.Add(1)
	defer s.inFlight.Add(-1)
	for p := s.peak.Load(); n > p && !s.peak.CompareAndSwap(p, n); p = s.peak.Load() {
	}
	time.Sleep(s.latency)
	if r.Method != http.MethodGet || r.URL.Path != "/crm/v1/profiles" {
		s.next.ServeHTTP(w, r)
		return
	}
	want := r.URL.Query().Get("profileName")
	if want == "" {
		want = r.URL.Query().Get("keyword")
	}
	s.fake.mu.Lock()
	defer s.fake.mu.Unlock()
	var info []string
	for id, body := range s.fake.profiles {
		if want != "" && bytes.Contains(bytes.ToLower(body), []byte(`"`+strings.ToLower(want)+`"`)) {
			info = append(info, `{"profileIdList":[{"type":"Profile","id":"`+id+`"}]}`)
		}
	}
	fmt.Fprint(w, `{"profileSummaries":{"profileInfo":[`+strings.Join(info, ",")+`]}}`)
}

// TestTransportReusesConnections (phase 32j): 12 workers post 36 profiles through a client
// whose transport keeps Go's default 2 idle connections per host, as newHTTPClient gives; the
// post's own pool keeps one connection per worker, so at most workers + 1 are opened (the +1
// for the token request racing the first calls). Before 32j about one call in three opened one.
func TestTransportReusesConnections(t *testing.T) {
	const workers, profiles = 12, 36
	mux, fake := liveFakeHandler()
	cloud := &slowCloud{next: mux, fake: fake, latency: 40 * time.Millisecond}
	srv := httptest.NewUnstartedServer(cloud)
	var conns atomic.Int64
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			conns.Add(1)
		}
	}
	srv.StartTLS()
	t.Cleanup(srv.Close)

	var shared *http.Transport
	var once sync.Once
	old := newHTTPClient
	newHTTPClient = func() *http.Client {
		once.Do(func() {
			shared = srv.Client().Transport.(*http.Transport).Clone()
			addr := srv.Listener.Addr().String()
			dialer := &net.Dialer{Timeout: 5 * time.Second}
			shared.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, network, addr)
			}
			shared.TLSClientConfig = &tls.Config{RootCAs: shared.TLSClientConfig.RootCAs, ServerName: "example.com"}
			shared.MaxIdleConnsPerHost = 0 // Go's default: 2 per host
		})
		return &http.Client{Transport: shared}
	}
	t.Cleanup(func() { newHTTPClient = old })
	ownStateDir(t) // the fake is an OPERA Cloud of its own (phase 32m)
	env := writeEnv(t, "https://pool.oc-test.com", "")

	dir := t.TempDir()
	in := filepath.Join(dir, "in")
	os.MkdirAll(in, 0o755)
	sample := string(mustReadFile(t, "../../../testdata/samples/profile/49463.xml"))
	for i := 0; i < profiles; i++ {
		id := strconv.Itoa(610000 + i)
		x := strings.ReplaceAll(sample, "49463", id)
		x = strings.ReplaceAll(x, "Phua", "Phua"+string(rune('a'+i/26))+string(rune('a'+i%26)))
		os.WriteFile(filepath.Join(in, id+".xml"), []byte(x), 0o644)
	}
	settings := filepath.Join(dir, "settings.json")
	os.WriteFile(settings, []byte(fmt.Sprintf(`{"hotelTimeZone": "Asia/Bangkok", "workers": %d}`, workers)), 0o644)
	args := []string{"--env", env, "--settings", settings, "--store", filepath.Join(dir, "runs", "store.db"),
		"--mapping", "../../../mapping", "--catalogue", "../../../testdata/catalogue", "post", in}
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), args, &stdout, &stderr)
	var s struct {
		Profiles struct{ Created, Failed, Unfinished int }
	}
	if err := json.Unmarshal(stdout.Bytes(), &s); err != nil {
		t.Fatalf("exit %d, no summary: %v\nstderr %s", code, err, stderr.String())
	}
	if s.Profiles.Created != profiles {
		t.Fatalf("created %d of %d profiles (failed %d, unfinished %d), exit %d\n%s",
			s.Profiles.Created, profiles, s.Profiles.Failed, s.Profiles.Unfinished, code, stderr.String())
	}
	if p := cloud.peak.Load(); p < workers/2 {
		t.Fatalf("only %d calls at once: the workers did not overlap, the test proves nothing", p)
	}
	if n := conns.Load(); n > workers+1 {
		t.Errorf("%d new connections for %d workers; want at most %d", n, workers, workers+1)
	}
	if shared.MaxIdleConnsPerHost != 0 {
		t.Errorf("the shared transport was changed: MaxIdleConnsPerHost %d", shared.MaxIdleConnsPerHost)
	}
}
