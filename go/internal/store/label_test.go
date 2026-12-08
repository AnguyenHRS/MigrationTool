package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// doneWithSeed makes a create job of src done with seed (nil: no version).
func doneWithSeed(t *testing.T, s *Store, src string, seed *VersionSeed) {
	t.Helper()
	ctx := context.Background()
	j, err := s.Enqueue(ctx, EntityReservation, src, StepCreate, src+".xml", "f"+src)
	if err != nil {
		t.Fatal(err)
	}
	if j, err = s.Begin(ctx, j); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DoneSeed(ctx, j, "C"+src, seed); err != nil {
		t.Fatal(err)
	}
}

// TestLabelRecorded: phase 59b. A create records the OXI label of its export on the create job
// and on the version seeded with it; an update keeps the highest label it was given, so an export
// without one (0) never lowers it; Label is the highest of the create and the update, whatever
// the update's status (a refused newer export still counts).
func TestLabelRecorded(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	doneWithSeed(t, s, "r1", &VersionSeed{File: "r1.xml", Hash: "b200", Label: 200})
	c, _, _ := s.Get(ctx, EntityReservation, "r1", StepCreate)
	u, _, _ := s.Get(ctx, EntityReservation, "r1", StepUpdate)
	if c.Label != 200 || u.Label != 200 || u.Status != Done || u.FileHash != "b200" {
		t.Fatalf("create %+v update %+v", c, u)
	}
	if n, err := s.Label(ctx, EntityReservation, "r1"); err != nil || n != 200 {
		t.Errorf("label %d %v", n, err)
	}

	u, _ = s.Requeue(ctx, EntityReservation, "r1", StepUpdate, "r1.xml", "b300", 300)
	u, _ = s.Begin(ctx, u)
	if u, _ = s.Fail(ctx, u, "refused"); u.Label != 300 {
		t.Errorf("refused update %+v", u)
	}
	if n, _ := s.Label(ctx, EntityReservation, "r1"); n != 300 {
		t.Errorf("a refused newer export counts: label %d", n)
	}
	if u, _ = s.Requeue(ctx, EntityReservation, "r1", StepUpdate, "r1.xml", "b0", 0); u.Label != 300 || u.FileHash != "b0" {
		t.Errorf("an export without a label lowered it: %+v", u)
	}
	if u, _ = s.Requeue(ctx, EntityReservation, "r1", StepUpdate, "r1.xml", "b400", 400); u.Label != 400 {
		t.Errorf("newer export %+v", u)
	}

	// No seed (a match, phase 48) records no label; no job at all is 0.
	doneWithSeed(t, s, "r2", nil)
	if n, err := s.Label(ctx, EntityReservation, "r2"); err != nil || n != 0 {
		t.Errorf("match: label %d %v", n, err)
	}
	if n, err := s.Label(ctx, EntityReservation, "none"); err != nil || n != 0 {
		t.Errorf("no job: label %d %v", n, err)
	}
	// Seed (a step that is no version) writes 0.
	if err := s.Seed(ctx, EntityProfile, "p1", StepARAccount, "p1.xml", "", "A1"); err != nil {
		t.Fatal(err)
	}
	if j, _, _ := s.Get(ctx, EntityProfile, "p1", StepARAccount); j.Label != 0 {
		t.Errorf("seed %+v", j)
	}
}

// TestCancelLabel (phase 59f): the cancel job keeps the label of the cancellation it sent, read
// by CancelLabel only once it is done; Label leaves the cancel out (it is no active version) and
// counts a reinstate; a newer cancellation re-opens the done cancel job.
func TestCancelLabel(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	doneWithSeed(t, s, "r1", &VersionSeed{File: "r1.xml", Hash: "b200", Label: 200})
	cancel := func(hash string, label int64) Job {
		j, err := s.Requeue(ctx, EntityReservation, "r1", StepCancel, "c.xml", hash, label)
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	j := cancel("c250", 250)
	if n, _ := s.CancelLabel(ctx, EntityReservation, "r1"); n != 0 {
		t.Errorf("pending cancel: label %d", n)
	}
	j, _ = s.Begin(ctx, j)
	if _, err := s.Done(ctx, j, "CXL1"); err != nil {
		t.Fatal(err)
	}
	if n, err := s.CancelLabel(ctx, EntityReservation, "r1"); err != nil || n != 250 {
		t.Errorf("done cancel: label %d %v", n, err)
	}
	if n, _ := s.Label(ctx, EntityReservation, "r1"); n != 200 {
		t.Errorf("Label counted the cancel: %d", n)
	}
	if j = cancel("c250", 250); j.Status != Done {
		t.Errorf("the same cancellation again re-opened the job: %+v", j)
	}
	r, _ := s.Requeue(ctx, EntityReservation, "r1", StepReinstate, "r.xml", "r300", 300)
	r, _ = s.Begin(ctx, r)
	if _, err := s.Done(ctx, r, "1001"); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.Label(ctx, EntityReservation, "r1"); n != 300 {
		t.Errorf("Label left out the reinstate: %d", n)
	}
	if j = cancel("c400", 400); j.Status != Pending || j.Label != 400 {
		t.Errorf("a newer cancellation did not re-open the done cancel: %+v", j)
	}
	if n, _ := s.CancelLabel(ctx, EntityReservation, "r1"); n != 0 {
		t.Errorf("re-opened cancel: label %d", n)
	}
	if n, err := s.CancelLabel(ctx, EntityReservation, "none"); err != nil || n != 0 {
		t.Errorf("no job: label %d %v", n, err)
	}
}

// TestLabelReplayed: a create result the store refused during a killed run (results.jsonl)
// keeps its label when it is replayed at the next start.
func TestLabelReplayed(t *testing.T) {
	ctx := context.Background()
	runs := t.TempDir()
	s, err := Open(filepath.Join(runs, "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	j, _ := s.Enqueue(ctx, EntityBlock, "B1", StepCreate, "b.xml", "hb")
	if _, err := s.Begin(ctx, j); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(runs, "20261206-100000")
	os.MkdirAll(dir, 0o755)
	line, _ := json.Marshal(ResultLine{Run: "20261206-100000", Entity: EntityBlock, SrcID: "B1", Step: StepCreate, Status: Done,
		DstID: "900", SeedFile: "b.xml", SeedHash: "v1", SeedLabel: 4711})
	os.WriteFile(filepath.Join(dir, ResultsFile), line, 0o644)
	if rep, err := s.Recover(ctx, runs); err != nil || rep.Replayed != 1 {
		t.Fatalf("replay %+v %v", rep, err)
	}
	c, _, _ := s.Get(ctx, EntityBlock, "B1", StepCreate)
	u, _, _ := s.Get(ctx, EntityBlock, "B1", StepUpdate)
	if c.Status != Done || c.Label != 4711 || u.Label != 4711 || u.FileHash != "v1" {
		t.Errorf("replayed create %+v update %+v", c, u)
	}
}

// TestMigrateV16: a version 15 store (no jobs.label) is copied, then upgraded; every job and run
// is kept, with label 0 (unknown: today's behaviour). Opened read-only, a version 15 store is read
// as it is, with label 0.
func TestMigrateV16(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "runs", "store.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	doneWithSeed(t, s, "r1", &VersionSeed{File: "r1.xml", Hash: "v1", Label: 200})
	enqueueOnly, _ := s.Enqueue(ctx, EntityProfile, "p1", StepCreate, "p1.xml", "hp")
	if err := s.StartRun(ctx, "20261206-090000", "post"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`ALTER TABLE jobs DROP COLUMN label; PRAGMA user_version = 15`); err != nil {
		t.Fatal(err)
	}
	s.Close()

	// Read-only first: nothing changes, the label reads 0.
	ro, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	if j, ok, err := ro.Get(ctx, EntityReservation, "r1", StepCreate); err != nil || !ok || j.Label != 0 || j.DstID != "Cr1" {
		t.Errorf("v15 read-only: %+v %v %v", j, ok, err)
	}
	if n, err := ro.Label(ctx, EntityReservation, "r1"); err != nil || n != 0 {
		t.Errorf("v15 label %d %v", n, err)
	}
	if jobs, err := ro.Jobs(ctx, time.Time{}, time.Time{}); err != nil || len(jobs) != 3 {
		t.Errorf("v15 jobs %d %v", len(jobs), err)
	}
	ro.Close()
	db, _ := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	var v int
	db.QueryRow(`PRAGMA user_version`).Scan(&v)
	db.Close()
	if v != 15 {
		t.Fatalf("read-only open changed the version: %d", v)
	}

	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.version != schemaVersion || schemaVersion != 16 {
		t.Fatalf("version %d, schema %d", s.version, schemaVersion)
	}
	if b := Backups(path); len(b) != 1 || !strings.Contains(b[0], fmt.Sprintf("before-v%d", schemaVersion)) {
		t.Errorf("backups %v", b)
	}
	jobs, err := s.Jobs(ctx, time.Time{}, time.Time{})
	if err != nil || len(jobs) != 3 {
		t.Fatalf("jobs after the upgrade: %d %v", len(jobs), err)
	}
	for _, j := range jobs {
		if j.Label != 0 {
			t.Errorf("job %s %s %s: label %d, want 0", j.Entity, j.SrcID, j.Step, j.Label)
		}
	}
	if j, _, _ := s.Get(ctx, EntityReservation, "r1", StepUpdate); j.Status != Done || j.FileHash != "v1" {
		t.Errorf("version job %+v", j)
	}
	if j, _, _ := s.Get(ctx, EntityProfile, "p1", StepCreate); j.Status != enqueueOnly.Status || j.FileHash != "hp" {
		t.Errorf("pending job %+v", j)
	}
	if _, err := s.GetRun(ctx, "20261206-090000"); err != nil {
		t.Errorf("run lost: %v", err)
	}
	// The upgraded store records labels.
	if u, _ := s.Requeue(ctx, EntityReservation, "r1", StepUpdate, "r1.xml", "v2", 300); u.Label != 300 {
		t.Errorf("label after the upgrade %+v", u)
	}

	// A store set back to version 15 that still has the column (tests do that) migrates too.
	if _, err := s.db.Exec(`PRAGMA user_version = 15`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if s, err = Open(path); err != nil {
		t.Fatalf("set back to 15 with the column: %v", err)
	}
	defer s.Close()
	if n, _ := s.Label(ctx, EntityReservation, "r1"); n != 300 {
		t.Errorf("label kept %d", n)
	}
}
