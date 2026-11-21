package store

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func inflightJob(t *testing.T, s *Store, src string) Job {
	t.Helper()
	ctx := context.Background()
	j, err := s.Enqueue(ctx, EntityProfile, src, StepCreate, src+".xml", "h1")
	if err != nil {
		t.Fatal(err)
	}
	if j, err = s.Begin(ctx, j); err != nil {
		t.Fatal(err)
	}
	return j
}

// TestMoveReturning: a move returns the job as the UPDATE left it; a refused move names the
// current status and is ErrTransition; a missing job is not.
func TestMoveReturning(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	j := inflightJob(t, s, "p1")
	if j.Status != Inflight || j.Attempt != 1 || j.File != "p1.xml" || j.FileHash != "h1" {
		t.Errorf("after Begin %+v", j)
	}
	if j, _ = s.Begin(ctx, j); j.Attempt != 2 {
		t.Errorf("second Begin attempt %d", j.Attempt)
	}
	done, err := s.Done(ctx, j, "900")
	if err != nil || done.Status != Done || done.DstID != "900" || done.Attempt != 2 {
		t.Fatalf("Done %+v, %v", done, err)
	}
	if _, err := s.Fail(ctx, done, "x"); !errors.Is(err, ErrTransition) || !strings.Contains(err.Error(), "done -> failed") {
		t.Errorf("Fail of a done job: %v", err)
	}
	_, err = s.Begin(ctx, Job{Entity: EntityProfile, SrcID: "none", Step: StepCreate})
	if err == nil || errors.Is(err, ErrTransition) || !strings.Contains(err.Error(), "no such job") {
		t.Errorf("Begin of a missing job: %v", err)
	}
}

// TestDoneSeedOneTransaction: the cloud ID and the version are written together. A store that
// refuses the version leaves the job inflight (verified next run, never half done); the result
// is tried again, then kept in results.jsonl and the run told.
func TestDoneSeedOneTransaction(t *testing.T) {
	ctx := context.Background()
	s, path := openTemp(t)
	old := resultRetries
	resultRetries = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	t.Cleanup(func() { resultRetries = old })
	journal := filepath.Join(filepath.Dir(path), "20261121-120000", "results.jsonl")
	s.SetResultJournal(journal, "20261121-120000")
	var told []error
	s.OnWriteError(func(err error) { told = append(told, err) })

	if _, err := s.db.Exec(`CREATE TRIGGER no_seed BEFORE INSERT ON jobs WHEN NEW.step = 'update'
		BEGIN SELECT RAISE(ABORT, 'disk I/O error'); END`); err != nil {
		t.Fatal(err)
	}
	j := inflightJob(t, s, "p1")
	_, err := s.DoneSeed(ctx, j, "900", &VersionSeed{File: "p1.xml", Hash: "body1"})
	if err == nil || !strings.Contains(err.Error(), "kept in results.jsonl") {
		t.Fatalf("DoneSeed with the seed refused: %v", err)
	}
	if got, _, _ := s.Get(ctx, EntityProfile, "p1", StepCreate); got.Status != Inflight || got.DstID != "" {
		t.Errorf("job after the refused transaction %+v: want inflight, no cloud ID", got)
	}
	if len(told) != 1 {
		t.Errorf("run told %d times, want once (after the retries)", len(told))
	}
	b, err := os.ReadFile(journal)
	if err != nil {
		t.Fatal(err)
	}
	var line ResultLine
	if err := json.Unmarshal(b, &line); err != nil {
		t.Fatalf("journal %q: %v", b, err)
	}
	if line.Run != "20261121-120000" || line.Entity != EntityProfile || line.SrcID != "p1" || line.Status != Done ||
		line.DstID != "900" || line.SeedHash != "body1" || !strings.Contains(line.StoreError, "disk I/O error") {
		t.Errorf("journal line %+v", line)
	}

	if _, err := s.db.Exec(`DROP TRIGGER no_seed`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DoneSeed(ctx, j, "900", &VersionSeed{File: "p1.xml", Hash: "body1"}); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := s.Get(ctx, EntityProfile, "p1", StepUpdate); !ok || v.Status != Done || v.FileHash != "body1" || v.DstID != "900" {
		t.Errorf("version %+v, %v", v, ok)
	}
}

// TestResultAfterCancel: the result of a call already sent is written even when the run's
// context is cancelled (a second Ctrl+C right after OHIP answered).
func TestResultAfterCancel(t *testing.T) {
	s, _ := openTemp(t)
	ctx, cancel := context.WithCancel(context.Background())
	j := inflightJob(t, s, "p1")
	k := inflightJob(t, s, "p2")
	cancel()
	if d, err := s.DoneSeed(ctx, j, "900", &VersionSeed{File: "p1.xml", Hash: "b"}); err != nil || d.Status != Done {
		t.Errorf("Done after cancel: %+v, %v", d, err)
	}
	if f, err := s.Fail(ctx, k, "400 refused"); err != nil || f.Status != Failed {
		t.Errorf("Fail after cancel: %+v, %v", f, err)
	}
	// A move before a send is not a result: a cancelled run does not start it.
	if _, err := s.Enqueue(context.Background(), EntityProfile, "p3", StepCreate, "p3.xml", "h"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Begin(ctx, Job{Entity: EntityProfile, SrcID: "p3", Step: StepCreate}); err == nil {
		t.Error("Begin with a cancelled context went through")
	}
}

// TestCallRowBeforeSend: a write's row exists before it is sent (-1) and gets its answer after.
func TestCallRowBeforeSend(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	c := Call{RunID: "r1", Job: JobRef{Entity: EntityProfile, SrcID: "p1", Step: StepCreate}, Time: time.Now(),
		Method: "POST", Path: "/crm/v1/profiles"}
	id, err := s.StartCall(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	code := func() (n int) {
		s.db.QueryRow(`SELECT HttpResponseCode FROM HttpRequest WHERE Id = ?`, id).Scan(&n)
		return n
	}
	if got := code(); got != CallPending {
		t.Errorf("before the answer %d, want %d", got, CallPending)
	}
	c.Status, c.Duration = 201, 40*time.Millisecond
	if err := s.FinishCall(ctx, id, c); err != nil {
		t.Fatal(err)
	}
	if got := code(); got != 201 {
		t.Errorf("after the answer %d", got)
	}
}

// TestWriteErrorHook: a failed write tells the run; a refused move does not.
func TestWriteErrorHook(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	var told []error
	s.OnWriteError(func(err error) { told = append(told, err) })
	j := inflightJob(t, s, "p1")
	if _, err := s.Release(ctx, j); !errors.Is(err, ErrTransition) || len(told) != 0 {
		t.Errorf("refused move: %v, told %v", err, told)
	}
	s.db.Exec(`CREATE TRIGGER no_insert BEFORE INSERT ON jobs BEGIN SELECT RAISE(ABORT, 'disk full'); END`)
	if _, err := s.Enqueue(ctx, EntityProfile, "p2", StepCreate, "p2.xml", "h"); err == nil || len(told) != 1 {
		t.Errorf("failed insert: %v, told %v", err, told)
	}
}
