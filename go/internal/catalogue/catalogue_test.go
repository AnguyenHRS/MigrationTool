package catalogue

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/catalogue/catalogtest"
	"oxi2ohip/internal/config"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/ohip"
)

type stubTokens struct{}

func (stubTokens) Token(context.Context) (string, error) { return "tok", nil }

func fetchFake(t *testing.T, fake *catalogtest.Server) (*Catalogue, error) {
	t.Helper()
	srv := httptest.NewServer(fake.Handler())
	t.Cleanup(srv.Close)
	hc := &http.Client{Transport: ohip.ReadOnly(nil)}
	c, err := ohip.New(config.Config{OHIPURL: srv.URL, AppKey: "k", HotelID: catalogtest.HotelID}, stubTokens{}, hc)
	if err != nil {
		t.Fatal(err)
	}
	return Fetch(context.Background(), c)
}

func TestFetch(t *testing.T) {
	fake := &catalogtest.Server{}
	cat, err := fetchFake(t, fake)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		list, code string
		want       bool
	}{
		{ListMarketCodes, "LEI", true},
		{ListMarketCodes, catalogtest.InactiveMarketCode, false}, // inactive dropped
		{ListRooms, "101", true},
		{ListSourceGroups, "DIR", true},
		{ListNoteTypesReservation, "RES", true},
		{ListDepositPolicies, "DEP1", true},
		{ListDepositPolicies, "DEP2", true},    // second page
		{ListDepositPolicies, "DEPOLD", false}, // inactive dropped
		{ListCancellationPolicies, "CXL24", true},
		{ListPackages, "BRKF", true},
		{ListPreferences, "NS", true},
		{ListPreferenceGroups, "SMOKING", true},
		{ListPreferenceGroups, "NS", false},
		{ListBlockStatuses, "DEF", true},
		{ListProfileRestrictionReasons, "FRAUD", true},
		{ListBlockRateOverrideReasons, "NEG", true},
		{ListBlockCancellationReasons, "CLI", true}, // phase 59g
		{ListRevenueBucketTypes, "ROOM", true},
		{ListAlertCodes, "VIP", true},
		{ListVIPStatuses, "VIP1", true},
		{ListRatePlans, "BAR1", true},
		{ListRatePlans, "PROMO", false}, // ended: only in the list below (phase 61a)
		{ListRatePlansNotOnSale, "PROMO", true},
		{ListRatePlansNotOnSale, "SUMMER", true},
		{ListRatePlansNotOnSale, "BAR1", false},
	}
	for _, tt := range tests {
		if got := cat.Has(tt.list, tt.code); got != tt.want {
			t.Errorf("Has(%s, %s) = %v, want %v", tt.list, tt.code, got, tt.want)
		}
	}
	if g := cat.PreferenceGroups("NS"); strings.Join(g, ",") != "SMOKING,SPECIALS" {
		t.Errorf("NS groups = %v", g)
	}
	// Global flags come from the template preferences, per group and code; a preference
	// without a template preference has none. They survive a snapshot.
	dir := t.TempDir()
	if err := cat.Write(dir); err != nil {
		t.Fatal(err)
	}
	back, err := Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []*Catalogue{cat, back} {
		for _, tt := range []struct {
			group, code   string
			global, known bool
		}{{"SPECIALS", "NS", true, true}, {"FLOOR", "HF", false, true}, {"SMOKING", "NS", false, false}, {"FLOOR", "XX", false, false}} {
			if g, k := c.PreferenceGlobal(tt.group, tt.code); g != tt.global || k != tt.known {
				t.Errorf("PreferenceGlobal(%s, %s) = %v, %v; want %v, %v", tt.group, tt.code, g, k, tt.global, tt.known)
			}
		}
	}

	// Every list path is called exactly once per run (known bug 7); only the deposit
	// policies path twice, for its two pages.
	for path, n := range fake.Hits() {
		want := 1
		if strings.HasSuffix(path, "/depositpolicies") {
			want = 2
		}
		if n != want {
			t.Errorf("%s called %d times, want %d", path, n, want)
		}
	}
	// One call per fetcher, plus the levels of each membership type, the template preferences
	// (their Global flags, read with the preferences) and the profile note types' second
	// department (CONTACT).
	if got, want := len(fake.Hits()), len(fetchers)+len(catalogtest.Generic["MembershipTypes"])+2; got != want {
		t.Errorf("%d paths called, want %d: %v", got, want, fake.Paths())
	}
}

// TestMembershipLevelsPerType: levels carry their membership type, a level no type returned
// is kept without one, and the lookup says which levels a type has.
func TestMembershipLevelsPerType(t *testing.T) {
	oldTypes, oldLevels, oldOf := catalogtest.Generic["MembershipTypes"], catalogtest.Generic["MembershipLevels"], catalogtest.LevelsOf
	t.Cleanup(func() {
		catalogtest.Generic["MembershipTypes"], catalogtest.Generic["MembershipLevels"], catalogtest.LevelsOf = oldTypes, oldLevels, oldOf
	})
	catalogtest.Generic["MembershipTypes"] = []string{"HRSRWD", "ONYXRWD", "TNG"}
	catalogtest.Generic["MembershipLevels"] = []string{"GLD", "GOLD", "LOOSE", "SILVER"}
	catalogtest.LevelsOf = map[string][]string{"HRSRWD": {"GLD", "SLV"}, "ONYXRWD": {"GOLD", "SILVER"}}
	cat, err := fetchFake(t, &catalogtest.Server{})
	if err != nil {
		t.Fatal(err)
	}
	for typ, want := range map[string]string{"HRSRWD": "GLD,SLV", "ONYXRWD": "GOLD,SILVER", "TNG": "", "NONE": ""} {
		got, known := cat.MembershipLevels(typ)
		if !known || strings.Join(got, ",") != want {
			t.Errorf("%s: levels %v known %v, want %s", typ, got, known, want)
		}
	}
	for _, code := range []string{"SILVER", "SLV", "LOOSE"} {
		if !cat.Has(ListMembershipLevels, code) {
			t.Errorf("%s missing from the level list", code)
		}
	}
	// Written and read back, the types are kept.
	dir := t.TempDir()
	if err := cat.Write(dir); err != nil {
		t.Fatal(err)
	}
	back, err := Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := back.MembershipLevels("HRSRWD"); strings.Join(got, ",") != "GLD,SLV" {
		t.Errorf("after snapshot: %v", got)
	}
	// A catalogue without types (older snapshot, reference catalogue) checks nothing.
	if _, known := build(map[string][]Item{ListMembershipLevels: {{Code: "GOLD"}}}, nil).MembershipLevels("HRSRWD"); known {
		t.Error("levels known without types")
	}
}

// TestDepartmentsOfTheHotel: departments are read with HotelCode = the run's hotel. Without it
// OPERA Cloud answers another property's list (ORS on UAT HRSSG, 2026-11-29), which hid the
// hotel's own codes and let the other property's pass.
func TestDepartmentsOfTheHotel(t *testing.T) {
	fake := &catalogtest.Server{}
	cat, err := fetchFake(t, fake)
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range catalogtest.Generic["Departments"] {
		if !cat.Has(ListDepartments, code) {
			t.Errorf("hotel department %s missing", code)
		}
	}
	for _, code := range catalogtest.OtherPropertyDepartments {
		if cat.Has(ListDepartments, code) {
			t.Errorf("other property's department %s in the catalogue", code)
		}
	}
	if n := fake.Hits()["/lov/v1/listOfValues/Departments?parameterValue="+catalogtest.HotelID]; n != 1 {
		t.Errorf("Departments read %d times with the hotel parameter, want 1: %v", n, fake.Paths())
	}
}

func TestFetchFailsOnAnyList(t *testing.T) {
	fake := &catalogtest.Server{FailPath: "/lov/v1/listOfValues/hotels/AJM/rooms"}
	_, err := fetchFake(t, fake)
	if err == nil || !strings.Contains(err.Error(), "catalogue rooms") || !strings.Contains(err.Error(), "HTTP 500") {
		t.Errorf("err = %v", err)
	}
}

func TestSnapshotRoundTrip(t *testing.T) {
	cat, err := fetchFake(t, &catalogtest.Server{})
	if err != nil {
		t.Fatal(err)
	}
	dir1, dir2 := t.TempDir(), t.TempDir()
	if err := cat.Write(dir1); err != nil {
		t.Fatal(err)
	}
	back, err := Read(dir1)
	if err != nil {
		t.Fatal(err)
	}
	if err := back.Write(dir2); err != nil {
		t.Fatal(err)
	}
	for _, name := range ListNames() {
		a, _ := os.ReadFile(filepath.Join(dir1, name+".json"))
		b, _ := os.ReadFile(filepath.Join(dir2, name+".json"))
		if !bytes.Equal(a, b) || len(a) == 0 {
			t.Errorf("%s.json differs after read/write", name)
		}
	}
	if !back.Has(ListPreferenceGroups, "FLOOR") || len(back.PreferenceGroups("NS")) != 2 {
		t.Error("preference groups not rebuilt from the snapshot")
	}
}

func TestReadRefusesIncompleteSnapshot(t *testing.T) {
	cat, err := fetchFake(t, &catalogtest.Server{})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := cat.Write(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "rooms.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(dir); err == nil || !strings.Contains(err.Error(), "rooms.json") {
		t.Errorf("err = %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "rooms.json"), []byte(`{"list":"roomTypes","items":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(dir); err == nil || !strings.Contains(err.Error(), `want "rooms"`) {
		t.Errorf("err = %v", err)
	}
}

// TestBindingsCoverAllMappingFiles: each file in mapping/ has a binding (possibly "no cloud
// list") and every bound list is one the catalogue loads. Uses the real folder, not the
// frozen phase-3a fixture, so a newly added mapping file needs its binding.
func TestBindingsCoverAllMappingFiles(t *testing.T) {
	set, err := mapping.Load("../../../mapping")
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Files) < 44 || len(set.Problems) > 0 {
		t.Fatalf("mapping/ has %d files, problems %v", len(set.Files), set.Problems)
	}
	known := map[string]bool{ListPreferenceGroups: true, ListPreferencePairs: true, ListRelationships: true}
	for _, n := range ListNames() {
		known[n] = true
	}
	for name := range set.Files {
		list, ok := Bindings[name]
		if !ok {
			t.Errorf("%s has no binding", name)
		} else if list != "" && !known[list] {
			t.Errorf("%s bound to unknown list %q", name, list)
		}
	}
	want := len(set.Files)
	for name := range mapping.Optional {
		if _, ok := Bindings[name]; !ok {
			t.Errorf("optional %s has no binding", name)
		}
		if set.Files[name] == nil {
			want++ // an optional file mapping/ does not have still has its binding
		}
	}
	if len(Bindings) != want {
		t.Errorf("%d bindings for %d files", len(Bindings), len(set.Files))
	}
}

// TestOfflineResolutionUsesSnapshot: acceptance check "offline resolution uses it".
func TestOfflineResolutionUsesSnapshot(t *testing.T) {
	cat, err := fetchFake(t, &catalogtest.Server{})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := cat.Write(dir); err != nil {
		t.Fatal(err)
	}
	snap, err := Read(dir) // from here on, no server is involved
	if err != nil {
		t.Fatal(err)
	}
	set, err := mapping.Load("../mapping/testdata/mapping")
	if err != nil {
		t.Fatal(err)
	}
	rooms := set.File("RoomsMapping")
	got, err := rooms.Resolve("101", snap.InCloud("RoomsMapping.json"), false)
	if err != nil || got != (mapping.Result{Code: "101", Rule: mapping.RuleSameCode}) {
		t.Errorf("room 101: %+v, %v; want same code from the snapshot", got, err)
	}
	if _, err := rooms.Resolve("999", snap.InCloud("RoomsMapping"), false); err == nil {
		t.Error("room 999 is in no list and must not resolve")
	}
	if snap.InCloud("BookingMediumMapping") != nil {
		t.Error("an unbound file must have no same-code lookup")
	}
}

// TestCheckMappingExcluded: a row holding only excluded codes (mapping.Excluded, phase 29f) is
// never a problem, whatever its cloud key; a row with another V5 code next to it still is.
func TestCheckMappingExcluded(t *testing.T) {
	cat, err := fetchFake(t, &catalogtest.Server{})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	content := `{"defaultValue":"","migrateAsIs":false,"collection":{"CHECKED IN":["CHECKED IN"],"BADKEY":["checked in","XX"]}}`
	if err := os.WriteFile(filepath.Join(dir, "GuaranteeCodesMapping.json"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	set, err := mapping.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	problems, _ := CheckMapping(set, cat, false)
	if len(problems) != 1 || problems[0].Code != "BADKEY" {
		t.Errorf("problems = %+v, want only BADKEY", problems)
	}
}

func TestCheckMapping(t *testing.T) {
	cat, err := fetchFake(t, &catalogtest.Server{})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("MarketCodesMapping.json", `{"defaultValue":"DFLT","migrateAsIs":false,"collection":{"LEI":["LEISURE"],"GONE":["OLD"],"CORP":[],"ALSOGONE":[]}}`)
	write("HotelPreferencesMapping.json", `{"defaultValue":"","migrateAsIs":false,"collection":{"NS":["NS"]}}`)
	write("BookingMediumMapping.json", `{"defaultValue":"","migrateAsIs":false,"collection":{"XX":["YY"]}}`)
	set, err := mapping.Load(dir)
	if err != nil {
		t.Fatal(err)
	}

	problems, unchecked := CheckMapping(set, cat, true)
	want := []mapping.Problem{
		{Code: "", File: "BookingMediumMapping.json", Problem: "defaultValue is empty but useDefaultMappingValue is on", Severity: mapping.SeverityError},
		{Code: "", File: "HotelPreferencesMapping.json", Problem: "defaultValue is empty but useDefaultMappingValue is on", Severity: mapping.SeverityError},
		{Code: "DFLT", File: "MarketCodesMapping.json", Problem: "defaultValue is not a cloud code of this file", Severity: mapping.SeverityError},
		{Code: "DFLT", File: "MarketCodesMapping.json", Problem: "defaultValue not in the cloud list marketCodes", Severity: mapping.SeverityError},
		{Code: "GONE", File: "MarketCodesMapping.json", Problem: "cloud code not in the cloud list marketCodes", Severity: mapping.SeverityError},
	}
	if len(problems) != len(want) {
		t.Fatalf("problems = %+v", problems)
	}
	for i := range want {
		if problems[i] != want[i] {
			t.Errorf("problem %d = %+v, want %+v", i, problems[i], want[i])
		}
	}
	if strings.Join(unchecked, ",") != "BookingMediumMapping.json" {
		t.Errorf("unchecked = %v", unchecked)
	}

	cov := MappingCoverage(set, cat)
	if len(cov) != 2 || cov[1] != (Coverage{File: "MarketCodesMapping.json", List: ListMarketCodes, Keys: 4, Found: 2}) {
		t.Errorf("coverage = %+v", cov)
	}
}

// TestBlockStatusFlow: the flow of a snapshot is the next statuses of its block statuses; a
// snapshot without any (taken before phase 28a) has none, so no path is searched.
func TestBlockStatusFlow(t *testing.T) {
	c := build(map[string][]Item{ListBlockStatuses: {
		{Code: "INQ", Next: []string{"PRO"}}, {Code: "PRO", Next: []string{"DEF"}}, {Code: "DEF"},
	}}, map[string]string{})
	flow := c.BlockStatusFlow()
	if len(flow) != 3 || flow["INQ"][0] != "PRO" || flow["PRO"][0] != "DEF" || len(flow["DEF"]) != 0 {
		t.Errorf("flow %v", flow)
	}
	old := build(map[string][]Item{ListBlockStatuses: {{Code: "INQ"}, {Code: "DEF"}}}, map[string]string{})
	if f := old.BlockStatusFlow(); f != nil {
		t.Errorf("flow of a snapshot without one: %v", f)
	}
}
