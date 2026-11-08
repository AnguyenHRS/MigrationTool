package ui

import (
	"path/filepath"
	"slices"
	"testing"
)

// TestAvailability: the screen runs `monitor availability` with the absolute report path;
// --refresh only from Read back again; the chosen report comes back on the next start; the
// dialog asks for an availability report.
func TestAvailability(t *testing.T) {
	a, f, root := testApp(t)
	if _, err := a.Availability(""); err == nil {
		t.Error("no report accepted")
	}
	if _, err := a.Availability("in/detail_avail.txt"); err != nil {
		t.Fatal(err)
	}
	last := f.calls[len(f.calls)-1]
	if !slices.Contains(last, "availability") || !slices.Contains(last, filepath.Join(root, "in", "detail_avail.txt")) || slices.Contains(last, "--refresh") {
		t.Errorf("offline args %v", last)
	}
	if _, err := a.AvailabilityRefresh("in/detail_avail.txt"); err != nil {
		t.Fatal(err)
	}
	if last = f.calls[len(f.calls)-1]; !slices.Contains(last, "--refresh") {
		t.Errorf("refresh args %v", last)
	}
	if err := a.SetAvailabilityFile("in/detail_avail.txt"); err != nil {
		t.Fatal(err)
	}
	if got := New(root).AvailabilityFile(); got != "in/detail_avail.txt" {
		t.Errorf("remembered %q", got)
	}
	var kind string
	a.PickOpenFile = func(_, _, k string) (string, error) { kind = k; return "x.txt", nil }
	if p, err := a.OpenAvailabilityReport(""); err != nil || p != "x.txt" || kind != "avail" {
		t.Errorf("dialog %q %q %v", p, kind, err)
	}
}
