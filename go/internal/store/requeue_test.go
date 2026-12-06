package store

import (
	"context"
	"testing"
)

// TestRequeueAndSeed: phase 19. A seeded update job holds the body hash of the create; the same
// version again stays done, a new version becomes pending, an inflight job (lost answer) is
// left for the caller to read back.
func TestRequeueAndSeed(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	if err := s.Seed(ctx, EntityProfile, "p1", StepUpdate, "a.xml", "h1", "900"); err != nil {
		t.Fatal(err)
	}
	if err := s.Seed(ctx, EntityProfile, "p1", StepUpdate, "a.xml", "other", "901"); err != nil {
		t.Fatal(err)
	}
	j, _, _ := s.Get(ctx, EntityProfile, "p1", StepUpdate)
	if j.Status != Done || j.FileHash != "h1" || j.DstID != "900" {
		t.Fatalf("seed: %+v", j)
	}
	if j, _ = s.Requeue(ctx, EntityProfile, "p1", StepUpdate, "b.xml", "h1", 0); j.Status != Done || j.FileHash != "h1" {
		t.Errorf("same version: %+v", j)
	}
	if j, _ = s.Requeue(ctx, EntityProfile, "p1", StepUpdate, "b.xml", "h2", 0); j.Status != Pending || j.FileHash != "h2" || j.File != "b.xml" {
		t.Errorf("new version: %+v", j)
	}
	j, _ = s.Begin(ctx, j)
	if j, _ = s.Requeue(ctx, EntityProfile, "p1", StepUpdate, "c.xml", "h3", 0); j.Status != Inflight || j.FileHash != "h2" {
		t.Errorf("inflight: %+v", j)
	}
	j, _ = s.Fail(ctx, j, "refused")
	if j, _ = s.Requeue(ctx, EntityProfile, "p1", StepUpdate, "c.xml", "h3", 0); j.Status != Pending || j.FileHash != "h3" || j.LastError != "" {
		t.Errorf("failed then new version: %+v", j)
	}
	if j, _ = s.Requeue(ctx, EntityProfile, "p2", StepUpdate, "d.xml", "h1", 0); j.Status != Pending {
		t.Errorf("new job: %+v", j)
	}
}
