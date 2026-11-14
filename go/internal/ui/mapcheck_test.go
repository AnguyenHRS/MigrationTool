package ui

import (
	"os"
	"path/filepath"
	"testing"
)

// mapCheckApp is a hotel app (HRSSG-UAT, from the legacy setup) with export folder in/ holding
// one XML file.
func mapCheckApp(t *testing.T) (*App, *fakeCLI, string, string) {
	t.Helper()
	root := legacySetup(t)
	a, f := hotelsApp(t, root)
	if _, err := a.SelectHotel("HRSSG-UAT"); err != nil {
		t.Fatal(err)
	}
	in := hotelIn(t, root, "HRSSG-UAT")
	if err := a.SetExportFolder(in); err != nil {
		t.Fatal(err)
	}
	return a, f, root, in
}

// TestMapCheckHeld (phase 23e): a mapping check without an error is kept for the folder while the
// files and the mapping are unchanged, also after a restart; a file added or a mapping file
// changed closes it, a file sorted out of the folder does not; a check with an error and the end
// of a round forget it; an offline check counts for nothing.
func TestMapCheckHeld(t *testing.T) {
	a, f, root, in := mapCheckApp(t)
	dir := filepath.Join(root, in)
	if s := a.MapCheckState(in); s.Held || s.Key == "" {
		t.Fatalf("before any check: %+v", s)
	}
	f.codes = `[{"file":"RoomTypes.json","code":"X","problem":"p","severity":"warning"}]`
	a.CheckMapping(true)
	if a.MapCheckState(in).Held {
		t.Error("an offline check was kept")
	}
	a.CheckMapping(false)
	s := a.MapCheckState(in)
	if !s.Held {
		t.Fatal("a check with only warnings was not kept")
	}

	again, _ := hotelsApp(t, root) // a restart reads the kept check
	if !again.MapCheckState(in).Held {
		t.Error("the kept check did not survive a restart")
	}

	os.WriteFile(filepath.Join(dir, "b.xml"), []byte("<y/>"), 0o644)
	if s2 := a.MapCheckState(in); s2.Held || s2.Key == s.Key {
		t.Errorf("a file added: %+v (was %+v)", s2, s)
	}
	a.CheckMapping(false)
	os.Remove(filepath.Join(dir, "b.xml")) // sorted out of the folder by a post
	if !a.MapCheckState(in).Held {
		t.Error("a file sorted out closed the kept check")
	}
	mapping := filepath.Join(a.abs(a.paths.Mapping), "RoomTypes.json")
	os.WriteFile(mapping, []byte(`{"defaultValue":"","migrateAsIs":false,"collection":{"KING":["K","Q"]}}`), 0o644)
	if a.MapCheckState(in).Held {
		t.Error("a changed mapping file kept the check")
	}

	a.CheckMapping(false)
	f.codes = `[{"file":"RoomTypes.json","code":"X","problem":"not in the cloud","severity":"error"}]`
	a.CheckMapping(false)
	if a.MapCheckState(in).Held {
		t.Error("a check with an error left the earlier one kept")
	}
	f.codes = `[]`
	a.CheckMapping(false)
	a.mu.Lock()
	a.endRound(a.abs(in))
	a.mu.Unlock()
	if a.MapCheckState(in).Held {
		t.Error("the end of the round kept the check")
	}
}

// TestMapLoadLists: the Step 3 check box is saved per hotel.
func TestMapLoadLists(t *testing.T) {
	a, _, root, _ := mapCheckApp(t)
	if a.MapLoadLists() {
		t.Fatal("on by default")
	}
	if err := a.SetMapLoadLists(true); err != nil {
		t.Fatal(err)
	}
	again, _ := hotelsApp(t, root)
	if !again.MapLoadLists() {
		t.Error("not saved")
	}
	if _, err := again.AddHotel(AddHotelRequest{HotelID: "OTHER", MappingFrom: "HRSSG-UAT"}); err != nil {
		t.Fatal(err)
	}
	if _, err := again.SelectHotel("OTHER-UAT"); err != nil {
		t.Fatal(err)
	}
	if again.MapLoadLists() {
		t.Error("another hotel took the box")
	}
}
