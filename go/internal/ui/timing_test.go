package ui

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"oxi2ohip/internal/report"
	"oxi2ohip/internal/store"
)

// TestTimingAfterPost times the reads Step 5 makes after a post (phase 32a), on a real hotel's
// export folder and a copy of its job store. Opt-in and read-only: it never calls OHIP and never
// writes to the hotel folder.
//
//	OXI2OHIP_TIMING_DIR=<hotel folder> OXI2OHIP_TIMING_STORE=<copy of store.db> go test ./internal/ui -run TestTimingAfterPost -v
func TestTimingAfterPost(t *testing.T) {
	hotel, storeCopy := os.Getenv("OXI2OHIP_TIMING_DIR"), os.Getenv("OXI2OHIP_TIMING_STORE")
	if hotel == "" || storeCopy == "" {
		t.Skip("set OXI2OHIP_TIMING_DIR and OXI2OHIP_TIMING_STORE")
	}
	a := New(hotel)
	// No .env: the timing does not need it, and the test never reads it.
	a.paths = Paths{Mapping: "mapping", Settings: "settings.json", Catalogue: "catalogue", Store: storeCopy}
	for i := 1; i <= 3; i++ {
		start := time.Now()
		fp, err := a.fingerprint("Migration")
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("fingerprint #%d: %d files, %v", i, xmlCount(fp), time.Since(start))
	}
	start := time.Now()
	steps, _, err := openStepsIn(storeCopy, a.abs)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("open steps: %d rows, %v", len(steps), time.Since(start))
	// What `report --run <latest post>` does, without the licence gate: read its jobs, build
	// the counts and error classes, write the CSV (to a temp folder).
	start = time.Now()
	st, err := store.OpenReadOnly(storeCopy)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	r, err := st.LatestRun(ctx, "post")
	if err == nil {
		to := r.Finished
		if to.IsZero() {
			to = time.Now()
		}
		jobs, err := st.Jobs(ctx, r.Started, to)
		if err != nil {
			t.Fatal(err)
		}
		report.Build(jobs)
		f, _ := os.Create(filepath.Join(t.TempDir(), "report.csv"))
		report.WriteCSV(f, jobs)
		f.Close()
		t.Logf("report of run %s: %d jobs, %v", r.ID, len(jobs), time.Since(start))
	}
	runs, _ := filepath.Glob(filepath.Join(hotel, "runs", "2026*"))
	if len(runs) > 0 {
		last := runs[len(runs)-1]
		start = time.Now()
		b, _ := os.ReadFile(filepath.Join(last, "files.json"))
		t.Logf("files.json of %s: %d bytes, %v", filepath.Base(last), len(b), time.Since(start))
	}
}
