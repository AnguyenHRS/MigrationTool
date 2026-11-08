package ui

import (
	"path/filepath"
	"slices"
	"testing"
)

// TestTracking: the screen runs `monitor reservations` with the absolute extract path; --since
// only with an older extract, --refresh only from Refresh; the chosen extracts come back on the
// next start; the dialog asks for an extract.
func TestTracking(t *testing.T) {
	a, f, root := testApp(t)
	if _, err := a.Tracking("", ""); err == nil {
		t.Error("no extract accepted")
	}
	if _, err := a.Tracking("in/futures.xlsx", ""); err != nil {
		t.Fatal(err)
	}
	last := f.calls[len(f.calls)-1]
	if !slices.Contains(last, "monitor") || !slices.Contains(last, filepath.Join(root, "in", "futures.xlsx")) ||
		slices.Contains(last, "--refresh") || slices.Contains(last, "--since") {
		t.Errorf("offline args %v", last)
	}
	if _, err := a.TrackingRefresh("in/futures.xlsx", "in/older.csv"); err != nil {
		t.Fatal(err)
	}
	last = f.calls[len(f.calls)-1]
	if !slices.Contains(last, "--refresh") || !slices.Contains(last, filepath.Join(root, "in", "older.csv")) {
		t.Errorf("refresh args %v", last)
	}

	if err := a.SetTrackingFiles("in/futures.xlsx", "in/older.csv"); err != nil {
		t.Fatal(err)
	}
	b := New(root)
	if got := b.TrackingFiles(); got[0] != "in/futures.xlsx" || got[1] != "in/older.csv" {
		t.Errorf("remembered %v", got)
	}
	var kind string
	a.PickOpenFile = func(_, _, k string) (string, error) { kind = k; return "x.xlsx", nil }
	if p, err := a.OpenExtract("Extract", ""); err != nil || p != "x.xlsx" || kind != "extract" {
		t.Errorf("dialog %q %q %v", p, kind, err)
	}
}
