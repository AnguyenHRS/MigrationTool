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

const mappingFixture = "../../internal/mapping/testdata/mapping"

// TestMappingCheckOffline: acceptance check for phase 3a. On the frozen fixture copy the
// offline check flags exactly the LanguageMappings duplicates and the empty files, the
// commission mapping among them.
func TestMappingCheckOffline(t *testing.T) {
	var stdout, stderr bytes.Buffer
	args := []string{"--settings", filepath.Join(t.TempDir(), "none.json"), "mapping", "check", "--offline", "--mapping", mappingFixture}
	code := run(context.Background(), args, &stdout, &stderr)
	if code != exitProblems {
		t.Fatalf("exit code = %d, want %d; stderr: %s", code, exitProblems, stderr.String())
	}

	type problem struct{ Code, File, Problem string }
	var got []problem
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("stdout is not a JSON list: %v\n%s", err, stdout.String())
	}
	const empty = "empty mapping: no cloud codes and no V5 codes"
	const lang = "V5 code under several cloud codes: E, EN"
	want := []problem{
		{"", "CancellationPolicyCodesMapping.json", empty},
		{"", "ComissionCodesMapping.json", empty},
		{"", "DepositPolicyCodesMapping.json", empty},
		{"CS", "LanguageMappings.json", lang},
		{"CT", "LanguageMappings.json", lang},
		{"E", "LanguageMappings.json", lang},
		{"KR", "LanguageMappings.json", lang},
		{"RU", "LanguageMappings.json", lang},
		{"", "PackageGroupsMapping.json", empty},
		{"", "RevenueBucketCodesMapping.json", empty},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d problems, want %d:\n%s", len(got), len(want), stdout.String())
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("problem %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	// Contract format: sorted keys, 2-space indent, trailing newline.
	if !strings.HasPrefix(stdout.String(), "[\n  {\n    \"code\": ") || !strings.HasSuffix(stdout.String(), "]\n") {
		t.Errorf("output not in contract format:\n%s", stdout.String())
	}
}

func TestMappingCheckClean(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "MarketCodesMapping.json"), []byte(`{"defaultValue":"","migrateAsIs":false,"collection":{"LEI":["LEISURE"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--settings", filepath.Join(dir, "none.json"), "--mapping", dir, "mapping", "check", "--offline"}, &stdout, &stderr)
	if code != exitOK || stdout.String() != "[]\n" {
		t.Errorf("code = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
	}
}

func TestMappingCheckErrors(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantStderr string
	}{
		{"no subcommand", []string{"mapping"}, "usage: oxi2ohip mapping check"},
		{"online without .env", []string{"mapping", "check", "--env", "no-such.env", "--mapping", mappingFixture}, "no-such.env"},
		{"bad snapshot folder", []string{"mapping", "check", "--offline", "--catalogue", "no-such-dir", "--mapping", mappingFixture}, "catalogue snapshot no-such-dir"},
		{"missing folder", []string{"mapping", "check", "--offline", "--mapping", "does-not-exist"}, "mapping folder"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			args := append([]string{"--settings", filepath.Join(t.TempDir(), "none.json")}, tt.args...)
			if code := run(context.Background(), args, &stdout, &stderr); code != exitError {
				t.Errorf("exit code = %d, want %d", code, exitError)
			}
			if !strings.Contains(stderr.String(), tt.wantStderr) {
				t.Errorf("stderr = %q, want %q", stderr.String(), tt.wantStderr)
			}
		})
	}
}
