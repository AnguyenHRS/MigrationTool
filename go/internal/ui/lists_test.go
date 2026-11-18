package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"oxi2ohip/internal/catalogue"
)

// writeEmptySnapshot writes a valid catalogue snapshot with no items into dir.
func writeEmptySnapshot(dir string) {
	os.MkdirAll(dir, 0o755)
	for _, name := range catalogue.ListNames() {
		os.WriteFile(filepath.Join(dir, name+".json"), []byte(`{"items":[],"list":"`+name+`","source":"cloud"}`), 0o644)
	}
}

func callsOf(f *fakeCLI, cmd, sub string) int {
	n := 0
	for _, c := range f.calls {
		if strings.Contains(strings.Join(c, " "), cmd+" "+sub) {
			n++
		}
	}
	return n
}

// TestListsLoadedOnce (phase: lists once): the first online Check downloads the lists and saves
// them with a load stamp; the next one reads the saved copy; one older than 24 h is loaded again;
// the offline Check never loads them.
func TestListsLoadedOnce(t *testing.T) {
	a, f, root := testApp(t)
	a.Validate("in", true, false, false)
	if n := callsOf(f, "catalogue", "snapshot"); n != 0 {
		t.Fatalf("an offline check loaded the lists %d times", n)
	}
	a.Validate("in", false, false, false)
	if n := callsOf(f, "catalogue", "snapshot"); n != 1 {
		t.Fatalf("first online check: lists loaded %d times, want 1", n)
	}
	if i := a.ListsAge(); !i.Set || i.LoadedAt == "" || i.Stale {
		t.Fatalf("after the load: %+v", i)
	}
	a.Validate("in", false, false, false)
	if n := callsOf(f, "catalogue", "snapshot"); n != 1 {
		t.Errorf("second online check loaded the lists again (%d)", n)
	}
	// 25 hours old: loaded again.
	if err := stampLists(a.abs(a.paths.Catalogue), time.Now().Add(-25*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if i := a.ListsAge(); !i.Stale || i.AgeMinutes < 25*60-1 {
		t.Fatalf("25 h old: %+v", i)
	}
	a.Validate("in", false, false, false)
	if n := callsOf(f, "catalogue", "snapshot"); n != 2 {
		t.Errorf("a copy older than 24 h: lists loaded %d times, want 2", n)
	}
	_ = root
}

// TestListsStampClosesGate: loading the lists again changes the fingerprint, so the Post gate
// closes; a stamped copy older than 24 h refuses the post with its own reason.
func TestListsStampClosesGate(t *testing.T) {
	a, _, _ := testApp(t)
	writeEmptySnapshot(a.abs("lists"))
	a.paths.Catalogue = "lists"
	if err := stampLists(a.abs("lists"), time.Now()); err != nil {
		t.Fatal(err)
	}
	a.Validate("in", false, false, false)
	fp1, _ := a.fingerprint("in")
	if err := stampLists(a.abs("lists"), time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	fp2, _ := a.fingerprint("in")
	if covers(fp1, fp2) {
		t.Error("the lists were loaded again and the fingerprint still covers")
	}
	if err := stampLists(a.abs("lists"), time.Now().Add(-30*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if !a.listsOld() {
		t.Error("a stamped copy of 30 h is not old")
	}
	os.Remove(filepath.Join(a.abs("lists"), listsStamp))
	if a.listsOld() {
		t.Error("a copy with no stamp must not refuse the post by itself (Check loads it again)")
	}
}
