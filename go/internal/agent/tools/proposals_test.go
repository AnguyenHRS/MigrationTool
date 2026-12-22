package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/catalogue"
)

// TestProposeMapping: a suggestion is stored per mapping folder without touching the mapping
// file; a newer one for the same V5 code replaces it; an unknown file or a code missing from the
// cloud list is refused; accepted or rejected ones are removed.
func TestProposeMapping(t *testing.T) {
	env := testEnv(t)
	before, _ := os.ReadFile(filepath.Join(env.MappingDir, "MarketCodesMapping.json"))

	if out, err := call(t, env, "propose_mapping", `{"file":"MarketCodesMapping","v5":"DPRO","cloud":"PROMO","reason":"promotion segment"}`); err != nil || !strings.Contains(out, "DPRO -> PROMO") {
		t.Fatalf("propose: %s %v", out, err)
	}
	call(t, env, "propose_mapping", `{"file":"MarketCodesMapping.json","v5":"DPRO","cloud":"PKG","reason":"better"}`)
	call(t, env, "propose_mapping", `{"file":"LanguageMappings.json","v5":"E","cloud":"E","reason":"same"}`)
	got, err := LoadProposals(env.RunsDir, env.MappingDir)
	if err != nil || len(got) != 2 || got[0].V5 != "DPRO" || got[0].Cloud != "PKG" || got[0].File != "MarketCodesMapping.json" {
		t.Fatalf("proposals %+v %v", got, err)
	}
	if after, _ := os.ReadFile(filepath.Join(env.MappingDir, "MarketCodesMapping.json")); string(after) != string(before) {
		t.Error("the mapping file changed")
	}
	if other, _ := LoadProposals(env.RunsDir, t.TempDir()); len(other) != 0 {
		t.Errorf("another mapping folder sees %+v", other)
	}
	if _, err := call(t, env, "propose_mapping", `{"file":"NoSuchMapping.json","v5":"A","cloud":"B","reason":"x"}`); err == nil {
		t.Error("an unknown mapping file was accepted")
	}

	if err := RemoveProposals(env.RunsDir, env.MappingDir, "MarketCodesMapping.json", []string{"DPRO"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := LoadProposals(env.RunsDir, env.MappingDir); len(got) != 1 || got[0].File != "LanguageMappings.json" {
		t.Errorf("after remove %+v", got)
	}
}

// TestProposeNotInCloud: with a catalogue snapshot that holds the file's list, a code outside
// it is refused.
func TestProposeNotInCloud(t *testing.T) {
	env := testEnv(t)
	env.CatalogueDir = filepath.Join(repo, "testdata", "catalogue")
	cat, err := catalogue.Read(env.CatalogueDir)
	if err != nil || !cat.KnowsList("MarketCodesMapping") {
		t.Skip("reference catalogue has no market code list")
	}
	if _, err := call(t, env, "propose_mapping", `{"file":"MarketCodesMapping.json","v5":"DPRO","cloud":"NO_SUCH_CODE_X","reason":"x"}`); err == nil || !strings.Contains(err.Error(), "cloud_list") {
		t.Errorf("a code outside the cloud list: %v", err)
	}

	// A rate that exists but is not on sale may be proposed: reservations can use it (phase 61a).
	env.CatalogueDir = t.TempDir()
	if err := os.CopyFS(env.CatalogueDir, os.DirFS(filepath.Join(repo, "testdata", "catalogue"))); err != nil {
		t.Fatal(err)
	}
	env.MappingDir = t.TempDir()
	if err := os.WriteFile(filepath.Join(env.MappingDir, "RatePlanMapping.json"), []byte(`{"defaultValue":"","migrateAsIs":false,"collection":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	rate := `{"file":"RatePlanMapping.json","v5":"OLD","cloud":"ZZPROMO","reason":"x"}`
	if _, err := call(t, env, "propose_mapping", rate); err == nil || !strings.Contains(err.Error(), "cloud_list") {
		t.Errorf("a rate the cloud lists do not have: %v", err)
	}
	if err := os.WriteFile(filepath.Join(env.CatalogueDir, "ratePlansNotOnSale.json"), []byte(`{"items":[{"code":"ZZPROMO","description":"Old promotion","sellEnd":"2025-03-31","sellStart":"2025-03-01"}],"list":"ratePlansNotOnSale","source":"cloud"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := call(t, env, "propose_mapping", rate); err != nil {
		t.Errorf("a rate not on sale: %v", err)
	}
}
