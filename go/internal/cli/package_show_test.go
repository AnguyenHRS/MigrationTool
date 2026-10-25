package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
)

// TestPackageShow: `package show` reads a package with its schedules as OPERA returns them,
// reports an unknown code as not found (exit 1) and sends nothing but reads.
func TestPackageShow(t *testing.T) {
	var writes atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/v1/tokens", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
	})
	mux.HandleFunc("GET /rtp/v1/hotels/AJM/packages/BENARAS", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"packageCode":{"code":"BENARAS","header":{"postingAttributes":{"priceCalculationRule":"FlatRate"}},
			"schedules":[{"start":"2025-11-20","end":"2033-07-26","schedulePrices":[{"unitPrice":3.02}]}]}}`)
	})
	mux.HandleFunc("GET /rtp/v1/hotels/AJM/packages/NONE", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writes.Add(1)
		}
		w.WriteHeader(http.StatusNotFound)
	})
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	old := newHTTPClient
	newHTTPClient = srv.Client
	t.Cleanup(func() { newHTTPClient = old })
	env := writeEnv(t, srv.URL, "ALLOW_PRODUCTION=true\n")

	var stdout, stderr bytes.Buffer
	args := []string{"--env", env, "--settings", filepath.Join(t.TempDir(), "none.json"), "package", "show", "BENARAS", "NONE"}
	if code := run(context.Background(), args, &stdout, &stderr); code != exitProblems {
		t.Fatalf("exit %d; stderr %s", code, stderr.String())
	}
	var got []struct {
		Code    string
		Found   bool
		Package *struct {
			Code      string
			Schedules []struct{ Start, End string }
		}
	}
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("%v\n%s", err, stdout.String())
	}
	if len(got) != 2 || !got[0].Found || got[0].Package.Code != "BENARAS" || len(got[0].Package.Schedules) != 1 ||
		got[0].Package.Schedules[0].End != "2033-07-26" || got[1].Found || got[1].Package != nil {
		t.Errorf("got %s", stdout.String())
	}
	if writes.Load() != 0 {
		t.Errorf("%d writes", writes.Load())
	}
}
