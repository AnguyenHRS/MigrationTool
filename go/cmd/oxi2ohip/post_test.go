package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPostDryRun: acceptance check "post --dry-run <folder> writes the planned requests to
// a run folder". The Agoda agent's unmapped commission 18% is only a warning; the 5
// rebooked reservations wait on routing payee 4052972, so the exit code is 1.
func TestPostDryRun(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "runs", "store.db")
	settings := filepath.Join(dir, "settings.json")
	os.WriteFile(settings, []byte(`{"hotelTimeZone": "Asia/Bangkok", "workers": 2}`), 0o644)
	args := []string{
		"--env", filepath.Join(dir, "missing.env"), "--settings", settings, "--store", storePath,
		"--mapping", "../../../mapping", "--catalogue", "../../../testdata/catalogue",
		"post", "--dry-run", "../../../testdata/samples",
	}
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), args, &stdout, &stderr)
	if code != exitProblems {
		t.Fatalf("exit %d; stderr %s", code, stderr.String())
	}
	var s struct {
		Mode     string
		Out      string
		Requests int
		Problems struct{ Errors int }
		Profiles struct{ Planned, Invalid int }
		Blocks   struct{ Planned, Invalid int }
		Waiting  []struct {
			SrcID   string
			Missing []string
		}
	}
	if err := json.Unmarshal(stdout.Bytes(), &s); err != nil {
		t.Fatalf("summary: %v\n%s", err, stdout.String())
	}
	if s.Mode != "dry-run" || filepath.Dir(s.Out) != filepath.Dir(storePath) || s.Requests != 154 || s.Profiles.Planned != 75 || s.Blocks.Planned != 3 || s.Profiles.Invalid != 0 || len(s.Waiting) != 5 || s.Problems.Errors != 0 {
		t.Errorf("summary = %+v", s)
	}
	reqs, _ := filepath.Glob(filepath.Join(s.Out, "requests", "*.json"))
	if len(reqs) != 154 { // 139 for profiles and reservations + 6 block profiles + 3 blocks with their grid and status change
		t.Errorf("%d request files", len(reqs))
	}
	for _, f := range []string{"summary.json", "problems.json"} {
		if _, err := os.Stat(filepath.Join(s.Out, f)); err != nil {
			t.Error(err)
		}
	}
	if p := string(mustReadFile(t, filepath.Join(s.Out, "problems.json"))); !strings.Contains(p, `"code": "18%"`) || !strings.Contains(p, `"severity": "warning"`) {
		t.Error("commission warning not reported")
	}
	if _, err := os.Stat(storePath); !os.IsNotExist(err) {
		t.Error("dry run created the job store")
	}

	// A live post needs the connection; without .env it stops before touching the store.
	stderr.Reset()
	live := []string{"--env", filepath.Join(dir, "missing.env"), "--store", storePath, "post", "../../../testdata/samples"}
	if code := run(context.Background(), live, &stdout, &stderr); code != exitError || !strings.Contains(stderr.String(), "env") {
		t.Errorf("post without .env: exit %d, %s", code, stderr.String())
	}
	if _, err := os.Stat(storePath); !os.IsNotExist(err) {
		t.Error("failed live post created the job store")
	}
}

func mustReadFile(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
