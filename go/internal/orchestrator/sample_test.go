package orchestrator

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The app's dry run writes a few request files, taken in turn from each operation, while the
// summary keeps the counts of the whole plan.
func TestWriteDryRunSample(t *testing.T) {
	var reqs []Request
	for i := 0; i < 10; i++ {
		reqs = append(reqs, Request{Entity: "profile", SrcID: "p", Operation: "postProfile", Method: "POST"})
	}
	reqs = append(reqs, Request{Entity: "reservation", SrcID: "r", Operation: "postReservation", Method: "POST"})
	for i := range reqs {
		reqs[i].Seq = i + 1
	}
	p := &Plan{Requests: reqs}

	s, err := WriteDryRunSample(p, t.TempDir(), time.Now(), 3)
	if err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(s.Out, "requests", "*.json"))
	want := []string{"0001-profile-p.json", "0002-profile-p.json", "0011-reservation-r.json"}
	if len(files) != len(want) {
		t.Fatalf("files %v, want %v", files, want)
	}
	for i, f := range files {
		if filepath.Base(f) != want[i] {
			t.Errorf("file %d = %s, want %s", i, filepath.Base(f), want[i])
		}
	}
	if s.Requests != 11 || s.RequestFiles != 3 {
		t.Errorf("requests %d, requestFiles %d; want 11 and 3", s.Requests, s.RequestFiles)
	}

	// No sample (or one larger than the plan): every request, and no requestFiles in the summary.
	all, err := WriteDryRunSample(p, t.TempDir(), time.Now(), 100)
	if err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(filepath.Join(all.Out, "requests"))
	if len(entries) != 11 || all.RequestFiles != 0 {
		t.Errorf("%d files, requestFiles %d; want 11 and 0", len(entries), all.RequestFiles)
	}
}
