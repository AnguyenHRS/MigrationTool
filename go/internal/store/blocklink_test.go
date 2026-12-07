package store

import (
	"context"
	"testing"
)

// TestDoneNotNeeded: phase 59c. A block link job is closed as not needed from every open status
// (failed and waiting go through pending, then inflight); the mark goes away when the job is
// opened again for a new block (Requeue, Reopen) and when a later link is done.
func TestDoneNotNeeded(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	closeIt := func(t *testing.T, j Job) Job {
		t.Helper()
		var err error
		switch j.Status {
		case Failed:
			if j, err = s.Retry(ctx, j); err != nil {
				t.Fatal(err)
			}
		case Waiting:
			if j, err = s.Release(ctx, j); err != nil {
				t.Fatal(err)
			}
		}
		if j.Status == Pending {
			if j, err = s.Begin(ctx, j); err != nil {
				t.Fatal(err)
			}
		}
		if j, err = s.DoneNotNeeded(ctx, j, "900"); err != nil {
			t.Fatal(err)
		}
		if !j.NotNeeded() || j.DstID != "900" {
			t.Fatalf("closed: %+v", j)
		}
		return j
	}
	open := func(t *testing.T, rid string) Job {
		t.Helper()
		j, err := s.Enqueue(ctx, EntityReservation, rid, StepBlockLink, "r.xml", "A|h1")
		if err != nil {
			t.Fatal(err)
		}
		return j
	}

	t.Run("pending", func(t *testing.T) { closeIt(t, open(t, "r1")) })
	t.Run("waiting", func(t *testing.T) {
		j, _ := s.Wait(ctx, open(t, "r2"), []string{"block:A"})
		closeIt(t, j)
	})
	t.Run("failed", func(t *testing.T) {
		j, _ := s.Begin(ctx, open(t, "r3"))
		j, _ = s.Fail(ctx, j, "refused")
		closeIt(t, j)
	})
	t.Run("inflight", func(t *testing.T) {
		j, _ := s.Begin(ctx, open(t, "r4"))
		closeIt(t, j)
	})

	t.Run("requeue for a new block clears the mark", func(t *testing.T) {
		j, _, _ := s.Get(ctx, EntityReservation, "r1", StepBlockLink)
		if j, _ = s.Requeue(ctx, EntityReservation, "r1", StepBlockLink, "r.xml", "A|h1", 0); !j.NotNeeded() {
			t.Fatalf("same hash: still closed: %+v", j)
		}
		if j, _ = s.Requeue(ctx, EntityReservation, "r1", StepBlockLink, "r.xml", "C|h2", 0); j.Status != Pending || j.Mark != "" {
			t.Fatalf("new block: %+v", j)
		}
		j, _ = s.Begin(ctx, j)
		if j, _ = s.Done(ctx, j, "900"); j.Status != Done || j.Mark != "" || j.NotNeeded() {
			t.Fatalf("linked: %+v", j)
		}
	})
	t.Run("reopen clears the mark", func(t *testing.T) {
		j, _, _ := s.Get(ctx, EntityReservation, "r2", StepBlockLink)
		if j, _ = s.Reopen(ctx, j, "taken out of block A"); j.Status != Pending || j.Mark != "" {
			t.Fatalf("reopened: %+v", j)
		}
	})
	t.Run("done clears the mark", func(t *testing.T) {
		// A closed job that is inflight again cannot happen through the store's moves; the
		// doneSet rule is checked on a job marked by hand.
		j := open(t, "r5")
		if err := s.SetMark(ctx, EntityReservation, "r5", StepBlockLink, MarkNotNeeded); err != nil {
			t.Fatal(err)
		}
		j, _ = s.Begin(ctx, j)
		if j, _ = s.Done(ctx, j, "900"); j.Mark != "" {
			t.Fatalf("done: %+v", j)
		}
	})
}
