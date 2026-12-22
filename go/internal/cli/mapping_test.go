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
// offline check flags exactly the LanguageMappings duplicates; its empty files (the commission
// mapping among them) are no problem.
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
	const lang = "V5 code under several cloud codes: E, EN"
	want := []problem{
		{"CS", "LanguageMappings.json", lang, "error"},
		{"CT", "LanguageMappings.json", lang, "error"},
		{"E", "LanguageMappings.json", lang, "error"},
		{"KR", "LanguageMappings.json", lang, "error"},
		{"RU", "LanguageMappings.json", lang, "error"},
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

// TestMappingCheckEmptyFile: an empty mapping file is not listed at all, exit 0.
func TestMappingCheckEmptyFile(t *testing.T) {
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
	if code != exitOK || stdout.String() != "[]\n" {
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

// TestMappingCodesExcluded: an excluded code (mapping.Excluded, phase 29f) is never listed for
// mapping, so the Mapping screen, Add export codes and the Excel template never offer it.
func TestMappingCodesExcluded(t *testing.T) {
	data, err := os.ReadFile("../../../testdata/samples/reservation/28486651.xml")
	if err != nil {
		t.Fatal(err)
	}
	x := strings.Replace(string(data), "<mfGuaranteeType>DPPD</mfGuaranteeType>", "<mfGuaranteeType>CHECKED IN</mfGuaranteeType>", 1)
	x = strings.Replace(x, `reservationActionType="SYNC" reservationStatusType="RESERVED"`, `reservationActionType="SYNC" reservationStatusType="INHOUSE"`, 1)
	if !strings.Contains(x, "CHECKED IN") || !strings.Contains(x, `reservationStatusType="INHOUSE"`) {
		t.Fatal("sample changed: the test no longer sets CHECKED IN in house")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "28486651.xml"), []byte(x), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	code := run(context.Background(), []string{"--env", filepath.Join(t.TempDir(), "none.env"),
		"--mapping", "../../../mapping", "--catalogue", "../../../testdata/catalogue",
		"mapping", "codes", dir}, &out, &errOut)
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	var got map[string][]ExportCode
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["MarketCodesMapping.json"] == nil {
		t.Fatalf("export not read: files %v", keys(got))
	}
	for _, e := range got["GuaranteeCodesMapping.json"] {
		if strings.EqualFold(e.Code, "CHECKED IN") {
			t.Errorf("CHECKED IN listed: %+v", got["GuaranteeCodesMapping.json"])
		}
	}
}

// TestMappingCodesRateNotOnSale (phase 61a): a rate that OPERA Cloud has but does not sell on the
// business date resolves, so the Mapping screen does not ask for a mapping that solves nothing.
func TestMappingCodesRateNotOnSale(t *testing.T) {
	data := string(mustReadFile(t, "../../../testdata/samples/reservation/28486651.xml"))
	m := regexp.MustCompile(`<ratePlanCode>([^<]+)</ratePlanCode>`).FindStringSubmatch(data)
	if m == nil {
		t.Fatal("sample changed: no rate code")
	}
	in, cat := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(in, "28486651.xml"), []byte(strings.ReplaceAll(data, m[0], "<ratePlanCode>ZZPROMO</ratePlanCode>")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(cat, os.DirFS("../../../testdata/catalogue")); err != nil {
		t.Fatal(err)
	}
	rate := func() ExportCode {
		t.Helper()
		var out, errOut bytes.Buffer
		if code := run(context.Background(), []string{"--env", filepath.Join(t.TempDir(), "none.env"),
			"--mapping", "../../../mapping", "--catalogue", cat, "mapping", "codes", in}, &out, &errOut); code != exitOK {
			t.Fatalf("exit %d: %s", code, errOut.String())
		}
		var got map[string][]ExportCode
		if err := json.Unmarshal(out.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		for _, e := range got["RatePlanMapping.json"] {
			if e.Code == "ZZPROMO" {
				return e
			}
		}
		t.Fatalf("ZZPROMO not listed: %+v", got["RatePlanMapping.json"])
		return ExportCode{}
	}
	if e := rate(); e.Cloud != "" || e.Rule != "" {
		t.Errorf("without the list: %+v", e)
	}
	list := `{"items":[{"code":"ZZPROMO","description":"","sellEnd":"2025-03-31","sellStart":"2025-03-01"}],"list":"ratePlansNotOnSale","source":"cloud"}`
	if err := os.WriteFile(filepath.Join(cat, "ratePlansNotOnSale.json"), []byte(list), 0o600); err != nil {
		t.Fatal(err)
	}
	if e := rate(); e.Cloud != "ZZPROMO" || e.Rule != string(mapping.RuleSameCode) {
		t.Errorf("with the list: %+v", e)
	}
}

func keys(m map[string][]ExportCode) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// TestMappingCodesCache: with a CodesCache in the context, a second read of unchanged files
// reuses the first (a file changed without a new size or time still shows the old code), a
// changed file is read again, and Forget makes the next command read the files.
func TestMappingCodesCache(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in")
	os.MkdirAll(in, 0o755)
	p := filepath.Join(in, "11214.xml")
	if err := os.WriteFile(p, mustReadFile(t, "../../../testdata/samples/profile/11214.xml"), 0o644); err != nil {
		t.Fatal(err)
	}
	var cache CodesCache
	ctx := WithCodesCache(context.Background(), &cache)
	langs := func() map[string]bool {
		t.Helper()
		var out, errOut bytes.Buffer
		code := run(ctx, []string{"--env", filepath.Join(dir, "none.env"), "--settings", filepath.Join(dir, "none.json"),
			"--mapping", "../../../mapping", "mapping", "codes", in}, &out, &errOut)
		var got map[string][]ExportCode
		if code != exitOK || json.Unmarshal(out.Bytes(), &got) != nil {
			t.Fatalf("exit %d: %s", code, errOut.String())
		}
		m := map[string]bool{}
		for _, e := range got["LanguageMappings.json"] {
			m[e.Code] = true
		}
		return m
	}
	if l := langs(); !l["E"] {
		t.Fatalf("first read: %v", l)
	}
	// Same size and time, other language: only a read of the file would see it.
	st, _ := os.Stat(p)
	b := bytes.ReplaceAll(mustReadFile(t, p), []byte(">E</"), []byte(">Q</"))
	os.WriteFile(p, b, 0o644)
	os.Chtimes(p, st.ModTime(), st.ModTime())
	if l := langs(); !l["E"] || l["Q"] {
		t.Errorf("unchanged files not reused: %v", l)
	}
	cache.Forget()
	if l := langs(); l["E"] || !l["Q"] {
		t.Errorf("Forget did not read again: %v", l)
	}
	os.WriteFile(p, bytes.ReplaceAll(b, []byte(">Q</"), []byte(">EN</")), 0o644)
	if l := langs(); !l["EN"] {
		t.Errorf("changed file not read again: %v", l)
	}
}
