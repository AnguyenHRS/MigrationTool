package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestPostDryRunSampleRequests: the app's dry run (--sample-requests) writes only that many
// request files, while the summary counts every planned request; without --dry-run the flag
// is refused.
func TestPostDryRunSampleRequests(t *testing.T) {
	dir := t.TempDir()
	flat := flatSamples(t)
	settings := filepath.Join(dir, "settings.json")
	os.WriteFile(settings, []byte(`{"createProfileFromReservationXML": true, "hotelTimeZone": "Asia/Bangkok", "defaultLanguage": "E", "workers": 2}`), 0o644)
	base := []string{
		"--env", filepath.Join(dir, "missing.env"), "--settings", settings, "--store", filepath.Join(dir, "runs", "store.db"),
		"--mapping", "../../../mapping", "--catalogue", "../../../testdata/catalogue",
	}
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), append(base, "post", "--dry-run", "--sample-requests", "20", flat), &stdout, &stderr); code != exitProblems {
		t.Fatalf("exit %d; stderr %s", code, stderr.String())
	}
	var s struct {
		Out          string
		Requests     int
		RequestFiles int
	}
	if err := json.Unmarshal(stdout.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	reqs, _ := filepath.Glob(filepath.Join(s.Out, "requests", "*.json"))
	if s.Requests != 159 || s.RequestFiles != 20 || len(reqs) != 20 {
		t.Errorf("requests %d, requestFiles %d, %d files; want 159, 20, 20", s.Requests, s.RequestFiles, len(reqs))
	}

	stderr.Reset()
	if code := run(context.Background(), append(base, "post", "--sample-requests", "20", flat), &bytes.Buffer{}, &stderr); code != exitError {
		t.Errorf("live post with --sample-requests: exit %d, want %d", code, exitError)
	}
}
