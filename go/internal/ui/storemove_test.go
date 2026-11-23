package ui

import (
	"os"
	"path/filepath"
	"testing"

	"oxi2ohip/internal/store"
)

// Phase 34a: a hotel whose store is still in runs/ gets it moved to store/ when the hotel is
// listed or selected; run folders stay in runs/ and go on landing there.
func TestHotelStoreMoved(t *testing.T) {
	root := legacySetup(t)
	a, _ := hotelsApp(t, root)
	if _, err := a.AddHotel(AddHotelRequest{HotelID: "OTHER", MappingFrom: "HRSSG-UAT"}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, hotelsDir, "OTHER-UAT")
	old := filepath.Join(dir, "runs", "store.db")
	makeStore(t, old) // a store from before 34a
	bak := filepath.Join(dir, "runs", "backup", "store-20261123-150029-before-v14.db")
	os.MkdirAll(filepath.Dir(bak), 0o755)
	os.WriteFile(bak, []byte("bak"), 0o644)
	run := filepath.Join(dir, "runs", "20261123-155450", "summary.json")
	os.MkdirAll(filepath.Dir(run), 0o755)
	os.WriteFile(run, []byte("{}"), 0o644)

	if _, err := a.Hotels(); err != nil { // Home lists every hotel: the move happens here
		t.Fatal(err)
	}
	newStore := filepath.Join(dir, "store", "store.db")
	for _, p := range []string{newStore, filepath.Join(dir, "store", "backup", filepath.Base(bak)), run} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
	for _, p := range []string{old, bak} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s still in runs/", p)
		}
	}
	if _, err := a.SelectHotel("OTHER-UAT"); err != nil {
		t.Fatal(err)
	}
	if got := a.Paths().Store; got != newStore {
		t.Errorf("store path %s, want %s", got, newStore)
	}
	if got := a.runsDir(); got != filepath.Join(dir, "runs") {
		t.Errorf("runs folder %s", got)
	}
	if got := a.aiDir(); got != filepath.Join(dir, "runs", "ai") {
		t.Errorf("ai folder %s", got)
	}
}

// A store held by a run is not moved; the gate says why, and the move happens once it is free.
func TestHotelStoreMoveRetried(t *testing.T) {
	root := legacySetup(t)
	a, _ := hotelsApp(t, root)
	if _, err := a.AddHotel(AddHotelRequest{HotelID: "OTHER", MappingFrom: "HRSSG-UAT"}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, hotelsDir, "OTHER-UAT")
	old := filepath.Join(dir, "runs", "store.db")
	held, err := store.Open(old) // a CLI post running on the old place
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.SelectHotel("OTHER-UAT"); err != nil {
		held.Close()
		t.Fatal(err)
	}
	in := hotelIn(t, root, "OTHER-UAT")
	if g := a.PostGate(in); g.Store != storeMove {
		t.Errorf("gate while held: %+v", g)
	}
	if _, err := os.Stat(old); err != nil {
		t.Errorf("held store moved: %v", err)
	}
	held.Close()
	if g := a.PostGate(in); g.Store == storeMove {
		t.Errorf("gate after release: %+v", g)
	}
	if _, err := os.Stat(filepath.Join(dir, "store", "store.db")); err != nil {
		t.Errorf("store not moved after release: %v", err)
	}
}
