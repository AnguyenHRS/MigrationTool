package ui

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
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

// TestOneExtract (phase 20o): Reservation tracking and Availability balance save one extract;
// a hotel that saved only the balance's extract before 20o keeps it on both screens and in
// Verify; clearing it on one screen clears it for both and the old key does not bring it back.
func TestOneExtract(t *testing.T) {
	a, f, root := testApp(t)
	if err := a.SetTrackingFiles("in/futures.xlsx", ""); err != nil {
		t.Fatal(err)
	}
	if got := a.AvailabilityInputs().Extract; got != "in/futures.xlsx" {
		t.Errorf("balance after tracking %q", got)
	}
	if err := a.SetAvailabilityInputs(AvailabilityFiles{Report: "in/a.txt", Extract: "in/newer.csv"}); err != nil {
		t.Fatal(err)
	}
	if got := New(root).TrackingFiles()[0]; got != "in/newer.csv" {
		t.Errorf("tracking after balance, restarted: %q", got)
	}

	// Saved before 20o: only the balance's own key.
	if err := a.SetUtilityFile(trackingKind, ""); err != nil {
		t.Fatal(err)
	}
	if err := a.SetUtilityFile(oldExtractKind, "in/old.xlsx"); err != nil {
		t.Fatal(err)
	}
	b := New(root)
	b.run = f.run
	if b.TrackingFiles()[0] != "in/old.xlsx" || b.AvailabilityInputs().Extract != "in/old.xlsx" {
		t.Errorf("old value: tracking %q balance %q", b.TrackingFiles()[0], b.AvailabilityInputs().Extract)
	}
	r, err := b.Verify()
	if err != nil {
		t.Fatal(err)
	}
	if r.Extract != "in/old.xlsx" {
		t.Errorf("verify extract %q", r.Extract)
	}
	// Saving the balance's other files keeps the old value where it is.
	if err := b.SetAvailabilityInputs(AvailabilityFiles{Report: "in/a.txt", Extract: "in/old.xlsx", RoomTypes: "in/rt.txt"}); err != nil {
		t.Fatal(err)
	}
	if got := New(root).TrackingFiles()[0]; got != "in/old.xlsx" {
		t.Errorf("old value after saving the balance %q", got)
	}

	// Cleared on one screen: gone on both, also after a restart.
	if err := b.SetAvailabilityInputs(AvailabilityFiles{Report: "in/a.txt"}); err != nil {
		t.Fatal(err)
	}
	c := New(root)
	if c.TrackingFiles()[0] != "" || c.AvailabilityInputs().Extract != "" {
		t.Errorf("cleared: tracking %q balance %q", c.TrackingFiles()[0], c.AvailabilityInputs().Extract)
	}
}

// TestFileTimes: a saved file gives its modified time, a missing or empty path gives "".
func TestFileTimes(t *testing.T) {
	a, _, root := testApp(t)
	p := filepath.Join(root, "report.txt")
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	when := time.Date(2026, 11, 10, 7, 30, 0, 0, time.UTC)
	if err := os.Chtimes(p, when, when); err != nil {
		t.Fatal(err)
	}
	got := a.FileTimes([]string{p, "", filepath.Join(root, "none.txt")})
	at, err := time.Parse(time.RFC3339, got[0])
	if err != nil || !at.Equal(when) || got[1] != "" || got[2] != "" {
		t.Errorf("FileTimes = %q", got)
	}
}
