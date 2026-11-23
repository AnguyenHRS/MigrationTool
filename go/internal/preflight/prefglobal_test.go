package preflight

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/oxi"
)

// TestPreferenceGlobalIssues (decisions.md 2026-11-23): cloud lists without Global flags are
// reported once when a profile has preferences; override keys that are no cloud preference, or
// not under Y or N, are reported; a catalogue with flags and a clean override gives nothing.
func TestPreferenceGlobalIssues(t *testing.T) {
	opt := testOptions(t).Profile // its preference list has no flags
	withPrefs := []*oxi.Profile{{SpecialRequests: []oxi.ProfileRequest{{Type: "PRS", RequestCode: "NS"}}}}
	if is := preferenceGlobalIssues(withPrefs, opt); len(is) != 1 || !strings.Contains(is[0].Problem, "no preference Global flags") {
		t.Errorf("no flags: %+v", is)
	}
	if is := preferenceGlobalIssues([]*oxi.Profile{{}}, opt); len(is) != 0 {
		t.Errorf("no preferences in the files: %+v", is)
	}

	dir := t.TempDir()
	files, _ := filepath.Glob(filepath.Join(testdataDir, "catalogue", "*.json"))
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(dir, filepath.Base(f)), string(data))
	}
	var err error
	writeFile(t, filepath.Join(dir, "preferences.json"), `{"items": [
	  {"code": "NS", "description": "", "global": true, "group": "SMOKING"}
	], "list": "preferences", "source": "cloud"}`)
	if opt.Resolver.Catalogue, err = catalogue.Read(dir); err != nil {
		t.Fatal(err)
	}
	mdir := t.TempDir()
	os.WriteFile(filepath.Join(mdir, mapping.PreferenceGlobalFile+".json"),
		[]byte(`{"defaultValue": "", "migrateAsIs": false, "collection": {"N": ["SMOKING|NS", "FLOOR|XX"], "YES": ["SMOKING|HF"]}}`), 0o644)
	set, err := mapping.Load(mdir)
	if err != nil || len(set.Problems) > 0 {
		t.Fatal(err, set.Problems)
	}
	opt.Resolver.Mapping = set
	is := preferenceGlobalIssues(withPrefs, opt)
	var got []string
	for _, i := range is {
		got = append(got, i.Severity+" "+i.Code)
	}
	if want := "warning FLOOR|XX, error SMOKING|HF"; strings.Join(got, ", ") != want {
		t.Errorf("override: %s, want %s; %+v", strings.Join(got, ", "), want, is)
	}
}
