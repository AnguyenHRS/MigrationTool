package store

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRecoverReplaysResults: results the store refused during a killed run (results.jsonl,
// phase 32c) are written at the next start onto the jobs still inflight, credited to that
// run; the journal is renamed so it is never replayed twice, and a line cut off by the crash
// is skipped.
func TestRecoverReplaysResults(t *testing.T) {
	ctx := context.Background()
	runs := t.TempDir()
	s, err := Open(filepath.Join(runs, "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	inflight := func(src string) Job {
		j, err := s.Enqueue(ctx, EntityProfile, src, StepCreate, src+".xml", "h"+src)
		if err != nil {
			t.Fatal(err)
		}
		if j, err = s.Begin(ctx, j); err != nil {
			t.Fatal(err)
		}
		return j
	}
	inflight("p1")
	inflight("p2")
	inflight("p3")
	later := inflight("p4")
	if _, err := s.Done(ctx, later, "C4"); err != nil { // verified by a later run already
		t.Fatal(err)
	}

	dir := filepath.Join(runs, "20261121-100000")
	os.MkdirAll(dir, 0o755)
	var lines []string
	for _, l := range []ResultLine{
		{Run: "20261121-100000", Entity: EntityProfile, SrcID: "p1", Step: StepCreate, Status: Done, DstID: "C1", SeedFile: "p1.xml", SeedHash: "hp1"},
		{Run: "20261121-100000", Entity: EntityProfile, SrcID: "p2", Step: StepCreate, Status: Failed, LastError: "HTTP 400 refused"},
		{Run: "20261121-100000", Entity: EntityProfile, SrcID: "p4", Step: StepCreate, Status: Failed, LastError: "old news"},
	} {
		b, _ := json.Marshal(l)
		lines = append(lines, string(b))
	}
	lines = append(lines, `{"run":"20261121-100000","entity":"profile","srcId":"p3","st`) // cut off by the crash
	os.WriteFile(filepath.Join(dir, ResultsFile), []byte(strings.Join(lines, "\n")), 0o644)

	rep, err := s.Recover(ctx, runs)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Replayed != 2 {
		t.Errorf("replayed %d, want 2 (p1 done, p2 failed; p4 is done already, p3 cut off)", rep.Replayed)
	}
	want := map[string]Status{"p1": Done, "p2": Failed, "p3": Inflight, "p4": Done}
	for src, st := range want {
		j, _, _ := s.Get(ctx, EntityProfile, src, StepCreate)
		if j.Status != st {
			t.Errorf("%s: %s, want %s", src, j.Status, st)
		}
	}
	if j, _, _ := s.Get(ctx, EntityProfile, "p1", StepCreate); j.DstID != "C1" {
		t.Errorf("p1 cloud ID %q, want C1", j.DstID)
	}
	if j, ok, _ := s.Get(ctx, EntityProfile, "p1", StepUpdate); !ok || j.Status != Done || j.FileHash != "hp1" {
		t.Errorf("p1 version seed not replayed: %+v", j)
	}
	var run string
	s.db.QueryRow(`SELECT run_id FROM jobs WHERE src_id = 'p2' AND step = 'create'`).Scan(&run)
	if run != "20261121-100000" {
		t.Errorf("p2 credited to run %q, want the killed run", run)
	}
	if _, err := os.Stat(filepath.Join(dir, ResultsFile)); !os.IsNotExist(err) {
		t.Error("results.jsonl still there after the replay")
	}
	if _, err := os.Stat(filepath.Join(dir, ReplayedFile)); err != nil {
		t.Errorf("no %s: %v", ReplayedFile, err)
	}
	if s.currentRun() != "" {
		t.Errorf("the store kept the replayed run as its current run: %q", s.currentRun())
	}
	// A second start finds nothing to replay.
	if rep, err := s.Recover(ctx, runs); err != nil || rep.Replayed != 0 {
		t.Errorf("second recovery: %+v %v", rep, err)
	}
}

// TestMigrateV13: an older store gets jobs.run_id; a store set back to an older version that
// has the column already (tests do that) migrates as well.
func TestMigrateV13(t *testing.T) {
	path := filepath.Join(t.TempDir(), "store.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.db.Exec(`PRAGMA user_version = 12`)
	s.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.version != schemaVersion || schemaVersion != 13 {
		t.Fatalf("version %d, schema %d", s.version, schemaVersion)
	}
	tx, _ := s.db.Begin()
	defer tx.Rollback()
	if !hasColumn(tx, "jobs", "run_id") {
		t.Error("no jobs.run_id")
	}
}
