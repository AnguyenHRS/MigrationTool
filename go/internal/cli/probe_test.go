package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"oxi2ohip/internal/ohip"
)

func TestProbeVariants(t *testing.T) {
	q := ohip.ProfileQuery{ProfileType: "Company", Name: "Infineon Technologies Asia Pacific", City: "Singapore", PostalCode: "349282", Country: "SG"}
	var names []string
	for _, v := range probeVariants(q, "15478", "V5ID") {
		names = append(names, v.name)
	}
	want := "stamp|A full|B type+name|C first word|D without city|D without postal code|D without country"
	if got := strings.Join(names, "|"); got != want {
		t.Errorf("variants = %s, want %s", got, want)
	}
	// Type and name only: nothing to drop, no B; one word: no C; no stamp setting: no stamp.
	vs := probeVariants(ohip.ProfileQuery{ProfileType: "Company", Name: "Infineon"}, "15478", "")
	if len(vs) != 1 || vs[0].name != "A full" {
		t.Errorf("variants of a type+name search = %+v", vs)
	}
}

// The probe sends each search once (no retries) and reports a timeout as an error of that
// variant, then goes on with the next.
func TestProbeSearchOneTryEach(t *testing.T) {
	var searches atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/v1/tokens", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
	})
	mux.HandleFunc("GET /crm/v1/profiles", func(w http.ResponseWriter, r *http.Request) {
		searches.Add(1)
		if r.URL.Query().Get("city") != "" {
			time.Sleep(300 * time.Millisecond) // slower than --timeout
			return
		}
		fmt.Fprint(w, `{"profileSummaries":{"profileInfo":[{"profileIdList":[{"id":"1","type":"Profile"}]}],"hasMore":false}}`)
	})
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	old := newHTTPClient
	newHTTPClient = srv.Client
	t.Cleanup(func() { newHTTPClient = old })
	env := writeEnv(t, srv.URL, "ALLOW_PRODUCTION=true\n")
	settings := filepath.Join(t.TempDir(), "absent.json")

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"probe", "search", "--env", env, "--settings", settings,
		"--type", "Company", "--name", "Infineon Asia", "--city", "Singapore", "--timeout", "100ms"}, &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("exit %d, stderr: %s", code, stderr.String())
	}
	var out []probeResult
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatal(err, stdout.String())
	}
	// A full (with city: times out), B type+name, C first word, D without city.
	if len(out) != 4 || searches.Load() != 4 {
		t.Fatalf("%d results, %d searches sent, want 4 and 4: %+v", len(out), searches.Load(), out)
	}
	if out[0].Error == "" || out[0].Hits != 0 {
		t.Errorf("full search: want a timeout, got %+v", out[0])
	}
	for _, r := range out[1:] {
		if r.Error != "" || r.Hits != 1 {
			t.Errorf("%s: want 1 hit, got %+v", r.Variant, r)
		}
	}
}

func TestProbeUsage(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"probe", "search"}, &stdout, &stderr); code != exitError {
		t.Errorf("exit %d without --file or --name", code)
	}
}
