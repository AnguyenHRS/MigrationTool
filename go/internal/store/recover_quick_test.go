package store

import (
	"context"
	"path/filepath"
	"testing"
)

// TestRecoverNothingLeavesStatuses: a start with nothing to recover does not refresh the file
// statuses; an unfinished post does, before its files are read.
func TestRecoverNothingLeavesStatuses(t *testing.T) {
	ctx, runs := context.Background(), t.TempDir()
	s, err := Open(filepath.Join(runs, "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const old = "2000-01-01"
	if _, err := s.db.Exec(`INSERT INTO RawFile (ID, Filename, ContentHash, Version, CreateDateTime, UpdateDateTime) VALUES ('1', 'a.xml', 'h', 1, ?, ?)`, old, old); err != nil {
		t.Fatal(err)
	}
	updated := func() (u string) {
		if err := s.db.QueryRow(`SELECT UpdateDateTime FROM RawFile`).Scan(&u); err != nil {
			t.Fatal(err)
		}
		return u
	}
	if _, err := s.Recover(ctx, runs); err != nil || updated() != old {
		t.Errorf("refreshed with nothing to recover: %s %v", updated(), err)
	}
	if err := s.StartRun(ctx, "r1", "post"); err != nil {
		t.Fatal(err)
	}
	rep, err := s.Recover(ctx, runs)
	if err != nil || len(rep.Interrupted) != 1 || updated() == old {
		t.Errorf("unfinished post: %+v, updated %s, %v", rep, updated(), err)
	}
}
