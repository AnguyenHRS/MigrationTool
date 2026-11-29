package store

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestDoneMatch (phase 48): a match is done with the mark matched and no version; a result the
// store refused is replayed with its mark.
func TestDoneMatch(t *testing.T) {
	ctx := context.Background()
	runs := t.TempDir()
	s, err := Open(filepath.Join(runs, "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	inflight := func(src string) Job {
		j, err := s.Enqueue(ctx, EntityProfile, src, StepCreate, src+".xml", "h"+src)
		if err == nil {
			j, err = s.Begin(ctx, j)
		}
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	j, err := s.DoneMatch(ctx, inflight("p1"), "C1")
	if err != nil || j.Status != Done || j.DstID != "C1" || j.Mark != MarkMatched {
		t.Fatalf("%+v %v", j, err)
	}
	if _, ok, _ := s.Get(ctx, EntityProfile, "p1", StepUpdate); ok {
		t.Error("a match seeds no version")
	}
	// A done that carries no mark keeps the one there (doneSet).
	if j, _, _ = s.Get(ctx, EntityProfile, "p1", StepCreate); j.Mark != MarkMatched {
		t.Errorf("mark %q", j.Mark)
	}

	inflight("p2")
	dir := filepath.Join(runs, "20261129-100000")
	os.MkdirAll(dir, 0o755)
	b, _ := json.Marshal(ResultLine{Run: "20261129-100000", Entity: EntityProfile, SrcID: "p2", Step: StepCreate, Status: Done, DstID: "C2", Mark: MarkMatched})
	os.WriteFile(filepath.Join(dir, ResultsFile), b, 0o644)
	if rep, err := s.Recover(ctx, runs); err != nil || rep.Replayed != 1 {
		t.Fatalf("%+v %v", rep, err)
	}
	if j, _, _ := s.Get(ctx, EntityProfile, "p2", StepCreate); j.Status != Done || j.DstID != "C2" || j.Mark != MarkMatched {
		t.Errorf("replayed %+v", j)
	}
}
