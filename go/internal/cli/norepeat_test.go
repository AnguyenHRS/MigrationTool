package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"oxi2ohip/internal/ohip"
)

// TestRoutingNotDuplicatedOnTimeout (phase 32l, review H2): OPERA stores the folio routing and
// the answer is a 504. Retry does not send it again, the routing step is unfinished with one
// entry in the cloud; the next run reads the routing first and sends nothing.
func TestRoutingNotDuplicatedOnTimeout(t *testing.T) {
	h, fake := liveFakeHandler()
	var lost atomic.Bool
	front := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PUT" && strings.HasSuffix(r.URL.Path, "/routingInstructions/create") && lost.CompareAndSwap(false, true) {
			h.ServeHTTP(httptest.NewRecorder(), r)   // stored ...
			w.WriteHeader(http.StatusGatewayTimeout) // ... but the answer is lost
			return
		}
		h.ServeHTTP(w, r)
	})
	env := breakerHost(t, front)
	old := retryPolicy
	retryPolicy = ohip.RetryPolicy{Attempts: 4, Base: time.Millisecond, Max: 2 * time.Millisecond, PerAttempt: 10 * time.Second}
	t.Cleanup(func() { retryPolicy = old })

	dir := t.TempDir()
	in := filepath.Join(dir, "in")
	os.MkdirAll(in, 0o755)
	os.WriteFile(filepath.Join(in, "29525401.xml"), mustReadFile(t, "../../../testdata/samples/reservation/29525401.xml"), 0o644)
	tokens := filepath.Join(dir, "tokens.csv")
	os.WriteFile(tokens, []byte("reservationId,last4,expiry,token\n29525401,1799,2027-12,tok_norepeat_1a2b\n"), 0o644)
	settings := filepath.Join(dir, "settings.json")
	os.WriteFile(settings, []byte(`{"createProfileFromReservationXML": true, "hotelTimeZone": "Asia/Bangkok", "defaultLanguage": "E"}`), 0o644)
	args := []string{
		"--env", env, "--settings", settings, "--store", filepath.Join(dir, "runs", "store.db"), "--tokens", tokens,
		"--mapping", "../../../mapping", "--catalogue", "../../../testdata/catalogue",
		"post", in,
	}
	type summary struct {
		Reservations struct{ Created, Skipped int }
		Routing      struct{ Created, Existing, Failed, Unfinished int }
	}
	post := func() (summary, string) {
		var stdout, stderr bytes.Buffer
		run(context.Background(), args, &stdout, &stderr)
		var s summary
		if err := json.Unmarshal(stdout.Bytes(), &s); err != nil {
			t.Fatalf("summary: %v\n%s\n%s", err, stdout.String(), stderr.String())
		}
		return s, stderr.String()
	}
	routingPuts := func() int {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		n := 0
		for _, p := range fake.posts {
			if p == "PUT routingInstructions" {
				n++
			}
		}
		return n
	}
	entries := func() int {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		n := 0
		for _, r := range fake.routing {
			n += len(r)
		}
		return n
	}

	s, out := post()
	if s.Reservations.Created != 1 || s.Routing.Unfinished != 1 {
		t.Fatalf("first run %+v, want the reservation created and its routing unfinished\n%s", s, out)
	}
	if n := routingPuts(); n != 1 {
		t.Errorf("first run sent %d routing PUTs, want 1 (a lost answer is not repeated)", n)
	}
	if n := entries(); n != 1 {
		t.Errorf("first run: %d routing entries in the cloud, want 1", n)
	}

	s, out = post()
	if s.Routing.Existing != 1 || s.Routing.Unfinished != 0 {
		t.Errorf("next run %+v, want the routing found\n%s", s, out)
	}
	if n := routingPuts(); n != 1 {
		t.Errorf("next run sent a routing PUT (%d in all), want none", n)
	}
	if n := entries(); n != 1 {
		t.Errorf("next run: %d routing entries in the cloud, want 1", n)
	}
}
