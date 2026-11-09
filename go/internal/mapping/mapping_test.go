package mapping

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestLoadRealMappingFolder: acceptance check "loads all mapping/*.json".
func TestLoadRealMappingFolder(t *testing.T) {
	set, err := Load("../../../mapping")
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Problems) > 0 {
		t.Errorf("load problems: %+v", set.Problems)
	}
	// 44 from the original tool, plus RoutingCodesMapping added in phase 5b and
	// OutOfOrderReasonsMapping (user decision 2026-10-26, for phase 16b).
	if len(set.Files) != 47 {
		t.Errorf("loaded %d files, want 47", len(set.Files))
	}
	if f := set.File(OutOfOrderReasonFile); f == nil || len(f.byV5) != 0 {
		t.Error("OutOfOrderReasonsMapping not loaded, or not empty")
	}
	if f := set.File("PackageGroupsMapping.json"); f == nil {
		t.Error("PackageGroupsMapping (starts with a BOM) not loaded")
	}
	if f := set.File("MembershipTypesMapping"); f == nil || f.byV5["ONYXREWARDS"][0] != "ONYXRWD" {
		t.Error("MembershipTypesMapping ONYXREWARDS -> ONYXRWD not loaded")
	}
}

func TestLoadProblems(t *testing.T) {
	tests := []struct{ name, content, wantProblem string }{
		{"not json", `{"collection": `, "invalid mapping file"},
		{"unknown key", `{"collection":{},"comment":"x"}`, `unknown field "comment"`},
		{"collection missing", `{"defaultValue":"X"}`, "collection missing"},
		{"collection null", `{"collection":null}`, "collection missing"},
		{"collection list", `{"collection":["A"]}`, "must be a JSON object"},
		{"codes not a list", `{"collection":{"A":"B"}}`, "lists of V5 codes"},
		{"cloud code twice", `{"collection":{"A":["X"],"A":["Y"]}}`, `cloud code "A" appears twice`},
		{"trailing data", `{"collection":{}} {}`, "data after the JSON object"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "Bad.json"), []byte(tt.content), 0o600); err != nil {
				t.Fatal(err)
			}
			set, err := Load(dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(set.Problems) != 1 || set.Problems[0].File != "Bad.json" || !strings.Contains(set.Problems[0].Problem, tt.wantProblem) {
				t.Errorf("problems = %+v, want one containing %q", set.Problems, tt.wantProblem)
			}
			if set.File("Bad") != nil {
				t.Error("a broken file must not be usable")
			}
		})
	}
}

func TestLoadAcceptsBOMAndMissingMigrateAsIs(t *testing.T) {
	f, err := parseFile("X.json", []byte("\xef\xbb\xbf"+`{"collection":{"A":["a"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if f.MigrateAsIs || f.DefaultValue != "" {
		t.Errorf("defaults wrong: %+v", f)
	}
}

func mustParse(t *testing.T, content string) *File {
	t.Helper()
	f, err := parseFile("Test.json", []byte(content))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// TestResolveRules covers each step of hard rule 4 plus migrateAsIs.
func TestResolveRules(t *testing.T) {
	const content = `{"defaultValue":"DFLT","migrateAsIs":false,"collection":{
		"ONYXRWD":["ONYXREWARDS"], "E":["E","CS"], "EN":["CS","EN"], "DFLT":[], "LEI":[" LEISURE "]}}`
	f := mustParse(t, content)
	inCloud := func(code string) bool { return code == "GOLD" || code == "ONYXREWARDS" }

	tests := []struct {
		name       string
		v5         string
		inCloud    func(string) bool
		useDefault bool
		want       Result
		wantErr    error
	}{
		{"explicit", "ONYXREWARDS", inCloud, false, Result{"ONYXRWD", RuleExplicit}, nil},
		{"explicit wins over same code in cloud", "ONYXREWARDS", func(string) bool { return true }, false, Result{"ONYXRWD", RuleExplicit}, nil},
		{"explicit, spaces trimmed in file and input", " LEISURE", nil, false, Result{"LEI", RuleExplicit}, nil},
		{"same code in cloud", "GOLD", inCloud, false, Result{"GOLD", RuleSameCode}, nil},
		{"same code needs a catalogue", "GOLD", nil, false, Result{}, ErrUnmapped},
		{"default when allowed", "PLATINUM", inCloud, true, Result{"DFLT", RuleDefault}, nil},
		{"no default when not allowed", "PLATINUM", inCloud, false, Result{}, ErrUnmapped},
		{"ambiguous even if mapped", "CS", inCloud, true, Result{}, ErrAmbiguous},
		{"empty", "", inCloud, true, Result{}, ErrEmptyCode},
		{"blank", "   ", inCloud, true, Result{}, ErrEmptyCode},
		{"case sensitive", "onyxrewards", nil, false, Result{}, ErrUnmapped},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := f.Resolve(tt.v5, tt.inCloud, tt.useDefault)
			if !errors.Is(err, tt.wantErr) || got != tt.want {
				t.Errorf("Resolve(%q) = %+v, %v; want %+v, %v", tt.v5, got, err, tt.want, tt.wantErr)
			}
			if err == nil && got.Code == "" {
				t.Error("empty code without an error (hard rule 1)")
			}
			if err != nil && !strings.Contains(err.Error(), "Test.json") {
				t.Errorf("error does not name the file: %v", err)
			}
		})
	}
}

func TestResolveMigrateAsIs(t *testing.T) {
	f := mustParse(t, `{"defaultValue":"DFLT","migrateAsIs":true,"collection":{"X":["A"]}}`)
	got, err := f.Resolve("A", func(string) bool { return false }, true)
	if err != nil || got != (Result{"A", RuleAsIs}) {
		t.Errorf("got %+v, %v; want the V5 code unchanged", got, err)
	}
	if _, err := f.Resolve("", nil, true); !errors.Is(err, ErrEmptyCode) {
		t.Errorf("empty code with migrateAsIs: err = %v", err)
	}
}

func TestResolveEmptyDefault(t *testing.T) {
	f := mustParse(t, `{"defaultValue":" ","collection":{}}`)
	if _, err := f.Resolve("A", nil, true); !errors.Is(err, ErrUnmapped) {
		t.Errorf("blank defaultValue must not be used: err = %v", err)
	}
}

func TestCheckOfflineProblems(t *testing.T) {
	f := mustParse(t, `{"defaultValue":"NOPE","collection":{"":["Q"],"A":["X","X",""],"B":["X"]}}`)
	set := &Set{Files: map[string]*File{"Test": f}, Problems: []Problem{{File: "Broken.json", Problem: "invalid mapping file: x", Severity: SeverityError}}}

	got := CheckOffline(set, true)
	want := []Problem{
		{"", "Broken.json", "invalid mapping file: x", SeverityError},
		{"", "Test.json", `empty V5 code under cloud code "A"`, SeverityError},
		{"", "Test.json", "empty cloud code in collection", SeverityError},
		{"NOPE", "Test.json", "defaultValue is not a cloud code of this file", SeverityError},
		{"X", "Test.json", "V5 code listed twice under cloud code \"A\"", SeverityError},
		{"X", "Test.json", "V5 code under several cloud codes: A, B", SeverityError},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("problem %d = %+v, want %+v", i, got[i], want[i])
		}
	}

	// The defaultValue check only runs when defaults are allowed.
	for _, p := range CheckOffline(set, false) {
		if strings.Contains(p.Problem, "defaultValue") {
			t.Errorf("defaultValue reported with useDefault off: %+v", p)
		}
	}
	empty := mustParse(t, `{"defaultValue":"","collection":{"A":[]}}`)
	ps := CheckOffline(&Set{Files: map[string]*File{"E": empty}}, true)
	if len(ps) != 1 || !strings.Contains(ps[0].Problem, "defaultValue is empty") {
		t.Errorf("empty defaultValue with useDefault on: %+v", ps)
	}
}

// TestEmptyMappingIsWarning: an empty mapping file is a warning (its codes still resolve by the
// same code in the cloud or the default value); HasErrors ignores warnings only.
func TestEmptyMappingIsWarning(t *testing.T) {
	set := &Set{Files: map[string]*File{"Empty": mustParse(t, `{"defaultValue":"","collection":{}}`)}}
	got := CheckOffline(set, false)
	want := Problem{File: "Test.json", Problem: "empty mapping: no cloud codes and no V5 codes", Severity: SeverityWarning}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if HasErrors(got) {
		t.Error("a warning counted as an error")
	}
	if !HasErrors(append(got, Problem{File: "X.json", Problem: "x", Severity: SeverityError})) {
		t.Error("an error not counted")
	}
}
