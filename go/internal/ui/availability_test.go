package ui

import (
	"path/filepath"
	"slices"
	"testing"
)

// TestAvailability: the screen runs `monitor availability` with absolute paths; the extract
// follows the report and the other V5 reports go as flags; they need the extract; --refresh
// only from Read back again; the chosen files come back on the next start; each dialog asks
// for its kind.
func TestAvailability(t *testing.T) {
	a, f, root := testApp(t)
	if _, err := a.Availability(AvailabilityFiles{}); err == nil {
		t.Error("no report accepted")
	}
	if _, err := a.Availability(AvailabilityFiles{Report: "in/a.txt", RoomTypes: "in/rt.txt"}); err == nil {
		t.Error("room types without the extract accepted")
	}
	if _, err := a.Availability(AvailabilityFiles{Report: "in/a.txt"}); err != nil {
		t.Fatal(err)
	}
	last := f.calls[len(f.calls)-1]
	if !slices.Contains(last, filepath.Join(root, "in", "a.txt")) || slices.Contains(last, "--refresh") || slices.Contains(last, "--room-types") {
		t.Errorf("offline args %v", last)
	}
	full := AvailabilityFiles{Report: "in/a.txt", Extract: "in/x.csv", RoomTypes: "in/rt.txt", RoomStatus: "in/rs.txt", Blocks: "in/blocks"}
	if _, err := a.AvailabilityRefresh(full); err != nil {
		t.Fatal(err)
	}
	last = f.calls[len(f.calls)-1]
	i := slices.Index(last, filepath.Join(root, "in", "a.txt"))
	if i < 0 || last[i+1] != filepath.Join(root, "in", "x.csv") || !slices.Contains(last, "--refresh") ||
		last[slices.Index(last, "--room-types")+1] != filepath.Join(root, "in", "rt.txt") ||
		last[slices.Index(last, "--room-status")+1] != filepath.Join(root, "in", "rs.txt") ||
		last[slices.Index(last, "--blocks")+1] != filepath.Join(root, "in", "blocks") {
		t.Errorf("refresh args %v", last)
	}
	if err := a.SetAvailabilityInputs(full); err != nil {
		t.Fatal(err)
	}
	if got := New(root).AvailabilityInputs(); got != full {
		t.Errorf("remembered %+v", got)
	}
	var kind string
	a.PickOpenFile = func(_, _, k string) (string, error) { kind = k; return "x", nil }
	a.PickFolder = func(_, _ string) (string, error) { kind = "folder"; return "d", nil }
	for in, want := range map[string]string{"report": "avail", "extract": "extract", "roomTypes": "txt", "roomStatus": "txt", "blocks": "folder"} {
		if _, err := a.OpenAvailabilityInput(in, ""); err != nil || kind != want {
			t.Errorf("%s: dialog %q %v", in, kind, err)
		}
	}
}
