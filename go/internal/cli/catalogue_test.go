package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/catalogue/catalogtest"
)

// fakeCatalogueOHIP serves the reference lists over TLS (config requires https) and returns
// a .env pointing at it.
func fakeCatalogueOHIP(t *testing.T) (*catalogtest.Server, string) {
	t.Helper()
	fake := &catalogtest.Server{}
	srv := httptest.NewTLSServer(fake.Handler())
	t.Cleanup(srv.Close)
	old := newHTTPClient
	newHTTPClient = srv.Client
	t.Cleanup(func() { newHTTPClient = old })
	// httptest listens on 127.0.0.1, which is not a UAT host.
	return fake, writeEnv(t, srv.URL, "ALLOW_PRODUCTION=true\n")
}

// smallMapping writes a mapping folder with one missing target, one unbound file and a
// preference code that exists in the fake cloud.
func smallMapping(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"MarketCodesMapping.json":      `{"defaultValue":"","migrateAsIs":false,"collection":{"LEI":["LEISURE"],"GONE":["OLD"]}}`,
		"HotelPreferencesMapping.json": `{"defaultValue":"","migrateAsIs":false,"collection":{"NS":["NS"]}}`,
		"BookingMediumMapping.json":    `{"defaultValue":"","migrateAsIs":false,"collection":{"WEB":["WEB"]}}`,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const wantOnlineProblems = `[
  {
    "code": "GONE",
    "file": "MarketCodesMapping.json",
    "problem": "cloud code not in the cloud list marketCodes",
    "severity": "error"
  }
]
`

// TestMappingCheckOnline: acceptance check "mapping check (online) lists targets missing in
// the cloud". Also proves only reads reach the cloud and each list is fetched once.
func TestMappingCheckOnline(t *testing.T) {
	fake, env := fakeCatalogueOHIP(t)
	var stdout, stderr bytes.Buffer
	args := []string{"--env", env, "--settings", filepath.Join(t.TempDir(), "none.json"), "--mapping", smallMapping(t), "mapping", "check"}
	code := run(context.Background(), args, &stdout, &stderr)
	if code != exitProblems {
		t.Fatalf("exit %d, stderr: %s", code, stderr.String())
	}
	if stdout.String() != wantOnlineProblems {
		t.Errorf("stdout =\n%s\nwant\n%s", stdout.String(), wantOnlineProblems)
	}
	if !strings.Contains(stderr.String(), "not checked against the cloud (no cloud list): BookingMediumMapping.json") {
		t.Errorf("stderr = %q", stderr.String())
	}
	for path, n := range fake.Hits() {
		if n > 1 && !strings.HasSuffix(path, "/depositpolicies") {
			t.Errorf("%s called %d times", path, n)
		}
	}
}

// TestCatalogueSnapshotThenOfflineCheck: the snapshot command writes every list, and
// `mapping check --offline --catalogue` gives the same answer with no server.
func TestCatalogueSnapshotThenOfflineCheck(t *testing.T) {
	_, env := fakeCatalogueOHIP(t)
	out := filepath.Join(t.TempDir(), "catalogue")
	mappingDir := smallMapping(t)
	settings := filepath.Join(t.TempDir(), "none.json")

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--env", env, "--mapping", mappingDir, "catalogue", "snapshot", "--out", out}, &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("exit %d, stderr: %s", code, stderr.String())
	}
	var summary struct {
		Coverage []struct {
			File        string
			List        string
			Keys, Found int
		}
		Lists map[string]struct {
			Codes  int
			Source string
		}
		Out string
	}
	if err := json.Unmarshal(stdout.Bytes(), &summary); err != nil {
		t.Fatalf("summary: %v\n%s", err, stdout.String())
	}
	if summary.Lists["marketCodes"].Codes != 2 || summary.Lists["rooms"].Codes != 2 || summary.Lists["rooms"].Source != "cloud" || summary.Out != out {
		t.Errorf("summary = %+v", summary)
	}
	if len(summary.Coverage) != 2 || summary.Coverage[1].File != "MarketCodesMapping.json" || summary.Coverage[1].Found != 1 || summary.Coverage[1].Keys != 2 {
		t.Errorf("coverage = %+v", summary.Coverage)
	}
	if _, err := os.Stat(filepath.Join(out, "marketCodes.json")); err != nil {
		t.Error(err)
	}

	// Offline against the snapshot: no .env needed, same problems as online.
	stdout.Reset()
	stderr.Reset()
	args := []string{"--env", "no-such.env", "--settings", settings, "--mapping", mappingDir, "--catalogue", out, "mapping", "check", "--offline"}
	if code := run(context.Background(), args, &stdout, &stderr); code != exitProblems {
		t.Fatalf("exit %d, stderr: %s", code, stderr.String())
	}
	if stdout.String() != wantOnlineProblems {
		t.Errorf("offline stdout =\n%s", stdout.String())
	}
}

func TestCatalogueSnapshotErrors(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"no subcommand", []string{"catalogue"}, "usage: oxi2ohip catalogue snapshot"},
		{"no out", []string{"catalogue", "snapshot"}, "--out is required"},
		{"from-mapping without base", []string{"catalogue", "from-mapping", "--out", "x"}, "--base is required"},
		{"from-mapping bad base", []string{"catalogue", "from-mapping", "--out", "x", "--base", "no-such-dir", "--mapping", mappingFixture}, "catalogue snapshot no-such-dir"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(context.Background(), tt.args, &stdout, &stderr); code != exitError {
				t.Errorf("exit %d", code)
			}
			if !strings.Contains(stderr.String(), tt.want) {
				t.Errorf("stderr = %q", stderr.String())
			}
		})
	}
}

// TestCatalogueFromMapping: the reference catalogue is built offline from a base snapshot
// and the mapping folder, and the mapping check against it finds no missing cloud codes.
func TestCatalogueFromMapping(t *testing.T) {
	_, env := fakeCatalogueOHIP(t)
	base := filepath.Join(t.TempDir(), "base")
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"--env", env, "--mapping", mappingFixture, "catalogue", "snapshot", "--out", base}, &stdout, &stderr); code != exitOK {
		t.Fatalf("snapshot exit %d: %s", code, stderr.String())
	}

	ref := filepath.Join(t.TempDir(), "ref")
	stdout.Reset()
	stderr.Reset()
	args := []string{"--env", "no-such.env", "--mapping", mappingFixture, "catalogue", "from-mapping", "--base", base, "--out", ref}
	if code := run(context.Background(), args, &stdout, &stderr); code != exitOK {
		t.Fatalf("from-mapping exit %d: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), `"source": "mapping"`) || !strings.Contains(stdout.String(), `"source": "cloud"`) {
		t.Errorf("summary lacks sources:\n%s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	args = []string{"--settings", filepath.Join(t.TempDir(), "none.json"), "--mapping", mappingFixture, "--catalogue", ref, "mapping", "check", "--offline"}
	run(context.Background(), args, &stdout, &stderr)
	if strings.Contains(stdout.String(), "not in the cloud list") || stdout.Len() == 0 {
		t.Errorf("reference catalogue misses cloud codes (stderr %q):\n%s", stderr.String(), stdout.String())
	}
}
