package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestUtilityPostGate: the post of a CSV file is refused until a check of that file found no
// error; a check with errors or a changed file closes it again. The commands get the kind and
// the absolute file path.
func TestUtilityPostGate(t *testing.T) {
	a, f, root := testApp(t)
	csv := filepath.Join(root, "in", "Room_Status.csv")
	os.WriteFile(csv, []byte("RESORT,ROOM,ROOM_STATUS\nH,0101,DI\n"), 0o644)

	if _, err := a.UtilityPost("room-status", "in/Room_Status.csv"); err == nil || !strings.Contains(err.Error(), "check the file first") {
		t.Errorf("post before check: %v", err)
	}
	f.checkErr = true
	if r, err := a.UtilityCheck("room-status", "in/Room_Status.csv"); err != nil || r.ExitCode != 1 || a.UtilityPostReady("room-status", "in/Room_Status.csv") {
		t.Errorf("check with errors: %+v %v", r, err)
	}
	f.checkErr = false
	if _, err := a.UtilityCheck("room-status", "in/Room_Status.csv"); err != nil || !a.UtilityPostReady("room-status", "in/Room_Status.csv") {
		t.Errorf("clean check: %v", err)
	}
	if _, err := a.UtilityPost("room-status", "in/Room_Status.csv"); err != nil {
		t.Errorf("post: %v", err)
	}
	last := f.calls[len(f.calls)-1]
	if !slices.Contains(last, "utility") || !slices.Contains(last, "room-status") || !slices.Contains(last, csv) || slices.Contains(last, "--dry-run") {
		t.Errorf("post args %v", last)
	}

	os.WriteFile(csv, []byte("RESORT,ROOM,ROOM_STATUS\nH,0101,CL\n"), 0o644)
	if a.UtilityPostReady("room-status", "in/Room_Status.csv") {
		t.Error("changed file still ready")
	}
	if _, err := a.UtilityDryRun("room-status", "in/Room_Status.csv"); err != nil || !slices.Contains(f.calls[len(f.calls)-1], "--dry-run") {
		t.Errorf("dry run: %v %v", err, f.calls[len(f.calls)-1])
	}
}

// TestUtilityRemembered: the menu tab and each utility's CSV file come back on the next start.
func TestUtilityRemembered(t *testing.T) {
	a, _, root := testApp(t)
	if a.Group() != "oxi2ohip" {
		t.Errorf("default tab %q", a.Group())
	}
	if err := a.SetGroup("utilities"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetGroup("other"); err == nil {
		t.Error("unknown tab accepted")
	}
	if err := a.SetUtilityFile("room-status", "in/Room_Status.csv"); err != nil {
		t.Fatal(err)
	}
	b := New(root)
	if b.Group() != "utilities" || b.UtilityFile("room-status") != "in/Room_Status.csv" {
		t.Errorf("not remembered: %q %q", b.Group(), b.UtilityFile("room-status"))
	}
}
