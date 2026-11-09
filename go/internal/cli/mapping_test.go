package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"oxi2ohip/internal/mapping"
)

const mappingFixture = "../mapping/testdata/mapping"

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

	type problem struct{ Code, File, Problem, Severity string }
	var got []problem
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("stdout is not a JSON list: %v\n%s", err, stdout.String())
	}
	const empty = "empty mapping: no cloud codes and no V5 codes"
	const lang = "V5 code under several cloud codes: E, EN"
	want := []problem{
		{"", "CancellationPolicyCodesMapping.json", empty, "warning"},
		{"", "ComissionCodesMapping.json", empty, "warning"},
		{"", "DepositPolicyCodesMapping.json", empty, "warning"},
		{"CS", "LanguageMappings.json", lang, "error"},
		{"CT", "LanguageMappings.json", lang, "error"},
		{"E", "LanguageMappings.json", lang, "error"},
		{"KR", "LanguageMappings.json", lang, "error"},
		{"RU", "LanguageMappings.json", lang, "error"},
		{"", "PackageGroupsMapping.json", empty, "warning"},
		{"", "RevenueBucketCodesMapping.json", empty, "warning"},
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

// TestMappingCheckOnlyWarnings: empty mapping files alone are listed as warnings, exit 0.
func TestMappingCheckOnlyWarnings(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"MarketCodesMapping.json": `{"defaultValue":"","migrateAsIs":false,"collection":{"LEI":["LEISURE"]}}`,
		"AlertsMapping.json":      `{"defaultValue":"","migrateAsIs":false,"collection":{}}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--settings", filepath.Join(dir, "none.json"), "--mapping", dir, "mapping", "check", "--offline"}, &stdout, &stderr)
	want := `[
  {
    "code": "",
    "file": "AlertsMapping.json",
    "problem": "empty mapping: no cloud codes and no V5 codes",
    "severity": "warning"
  }
]
`
	if code != exitOK || stdout.String() != want {
		t.Errorf("code = %d, stdout = %s, stderr = %q", code, stdout.String(), stderr.String())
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

// TestMappingCodes: the codes an export uses are listed per mapping file with their counts and
// what they resolve to now; nothing else of the records is printed.
func TestMappingCodes(t *testing.T) {
	var out, errOut bytes.Buffer
	code := run(context.Background(), []string{"--env", filepath.Join(t.TempDir(), "none.env"),
		"--mapping", "../../../mapping", "--catalogue", "../../../testdata/catalogue",
		"mapping", "codes", "../../../testdata/samples", "--subfolders"}, &out, &errOut)
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	var got map[string][]ExportCode
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	lang := got["LanguageMappings.json"]
	if len(lang) == 0 || got["MarketCodesMapping.json"] == nil || got["RoomTypesMapping.json"] == nil {
		t.Fatalf("files %v", keys(got))
	}
	rules := map[string]bool{}
	for _, e := range lang {
		if e.Code == "" || e.Count < 1 {
			t.Errorf("entry %+v", e)
		}
	}
	for _, list := range got {
		for _, e := range list {
			// The rule says how a code resolves; a code that does not resolve has none.
			if (e.Cloud == "") != (e.Rule == "") {
				t.Errorf("cloud %q with rule %q: %+v", e.Cloud, e.Rule, e)
			}
			rules[e.Rule] = true
		}
	}
	if !rules[string(mapping.RuleExplicit)] {
		t.Errorf("no explicitly mapped code: rules %v", rules)
	}
	if regexp.MustCompile(`\d{13,19}`).Match(out.Bytes()) || strings.Contains(out.String(), "nameSur") {
		t.Error("output holds more than codes")
	}
}

func keys(m map[string][]ExportCode) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}
