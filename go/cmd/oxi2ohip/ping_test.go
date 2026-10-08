package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

const pingSecret = "s3cr3t-value-xyz"

// fakeOHIP serves the token and businessDate endpoints over TLS, because config requires https.
func fakeOHIP(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/v1/tokens", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
	})
	mux.HandleFunc("GET /bof/v1/hotels/AJM/businessDate", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		fmt.Fprint(w, `{"hotels":[{"hotelId":"AJM","businessDate":"2026-10-07"}]}`)
	})
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	old := newHTTPClient
	newHTTPClient = srv.Client
	t.Cleanup(func() { newHTTPClient = old })
	return srv, &hits
}

func writeEnv(t *testing.T, url string, extra string) string {
	t.Helper()
	content := "OHIP_URL=" + url + "\nOHIP_CLIENT_ID=client\nOHIP_CLIENT_SECRET=" + pingSecret +
		"\nOHIP_APP_KEY=appkey\nOHIP_ENTERPRISE_ID=ENT123\nOHIP_HOTEL_ID=AJM\n" + extra
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPing(t *testing.T) {
	srv, _ := fakeOHIP(t)
	// httptest listens on 127.0.0.1, which is not a UAT host.
	env := writeEnv(t, srv.URL, "ALLOW_PRODUCTION=true\nWORKERS=4\n")
	settings := filepath.Join(t.TempDir(), "absent.json")

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"ping", "--env", env, "--settings", settings}, &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("exit %d, stderr: %s", code, stderr.String())
	}
	want := "{\n  \"businessDate\": \"2026-10-07\",\n  \"hotelId\": \"AJM\",\n  \"tokenOk\": true\n}\n"
	if stdout.String() != want {
		t.Errorf("stdout = %q, want %q", stdout.String(), want)
	}
	if !strings.Contains(stderr.String(), "warning: ignored .env keys") {
		t.Errorf("expected a warning for WORKERS, stderr: %q", stderr.String())
	}
}

func TestPingRefusesNonUATHostBeforeAnyCall(t *testing.T) {
	_, hits := fakeOHIP(t)
	env := writeEnv(t, "https://tenant.hospitality-api.eu.ocs.oraclecloud.com", "")

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"ping", "--env", env}, &stdout, &stderr)
	if code != exitError {
		t.Fatalf("exit %d, want %d", code, exitError)
	}
	if !strings.Contains(stderr.String(), "not a UAT host") {
		t.Errorf("stderr = %q", stderr.String())
	}
	if strings.Contains(stderr.String(), pingSecret) || stdout.Len() != 0 {
		t.Errorf("unexpected output; stdout %q stderr %q", stdout.String(), stderr.String())
	}
	if hits.Load() != 0 {
		t.Errorf("%d HTTP calls made to a refused host", hits.Load())
	}
}

func TestPingBadSettings(t *testing.T) {
	srv, hits := fakeOHIP(t)
	env := writeEnv(t, srv.URL, "ALLOW_PRODUCTION=true\n")
	settings := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(settings, []byte(`{"raiseSellLimits": true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"--settings", settings, "ping", "--env", env}, &stdout, &stderr); code != exitError {
		t.Fatalf("exit %d, want %d", code, exitError)
	}
	if hits.Load() != 0 {
		t.Errorf("%d HTTP calls made despite invalid settings", hits.Load())
	}
}
