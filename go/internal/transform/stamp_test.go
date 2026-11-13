package transform

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/oxi"
)

// withKeywordTypes returns opt with a copy of the test catalogue that also lists these
// keyword types (the shared test catalogue has none, so the type is not checked there).
func withKeywordTypes(t *testing.T, opt ProfileOptions, types ...string) ProfileOptions {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(testdataDir, "catalogue")
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(dir, e.Name()), b, 0o644)
	}
	items := `{"list": "` + catalogue.ListKeywordTypes + `", "source": "cloud", "items": [`
	for i, typ := range types {
		if i > 0 {
			items += ","
		}
		items += `{"code": "` + typ + `", "description": ""}`
	}
	os.WriteFile(filepath.Join(dir, catalogue.ListKeywordTypes+".json"), []byte(items+"]}"), 0o644)
	cat, err := catalogue.Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	opt.Resolver.Catalogue = cat
	return opt
}

// TestProfileStamp (phase 22b): with v5IdKeywordType set, the keyword {type, V5 profile ID}
// is added to the keywords once (not in the create body); off, nothing is added.
func TestProfileStamp(t *testing.T) {
	p := guest()
	p.ResortProfileID = " 49463 "
	off, _ := Profile(p, goldenOptions(t))
	if len(off.Keywords) != 0 {
		t.Fatalf("stamp off: keywords %+v", off.Keywords)
	}
	opt := withKeywordTypes(t, goldenOptions(t), "V5ID", "MASTER_ACCOUNT")
	opt.V5IDKeywordType = "V5ID"
	b, ps := Profile(p, opt)
	if HasErrors(ps) || !reflect.DeepEqual(b.Keywords, []ProfileKeyword{{Type: "V5ID", Value: "49463"}}) {
		t.Errorf("keywords %+v, problems %+v", b.Keywords, ps)
	}
	if string(encode(t, b)) != string(encode(t, off)) {
		t.Error("the stamp must not be in the create body")
	}
	// Already a V5 keyword of that type and value: not added twice.
	p.Keywords = []oxi.Keyword{{Type: "V5ID", Value: "49463"}}
	opt = withFile(t, opt, "KeywordTypesMapping", "DEFAULT", `{"V5ID": ["V5ID"]}`)
	if b, _ := Profile(p, opt); len(b.Keywords) != 1 {
		t.Errorf("stamp doubled: %+v", b.Keywords)
	}
}

// TestStampTypeMissingFailsPreflight (phase 22b): a stamp type OPERA Cloud does not list is
// an error, so the profile is not posted without its stamp (Check, validate, dry run, post).
func TestStampTypeMissingFailsPreflight(t *testing.T) {
	p := guest()
	p.ResortProfileID = "49463"
	opt := withKeywordTypes(t, goldenOptions(t), "MASTER_ACCOUNT")
	opt.V5IDKeywordType = "V5ID"
	b, ps := Profile(p, opt)
	pr := findProblem(ps, "mfResortProfileID")
	if !HasErrors(ps) || pr == nil || pr.Severity != SeverityError || pr.Code != "V5ID" || len(b.Keywords) != 0 {
		t.Errorf("want an error for V5ID: %+v, keywords %+v", ps, b.Keywords)
	}
}
