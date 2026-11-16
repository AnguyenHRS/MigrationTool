package orchestrator

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// TestPostKeepsChildAgeNotes (phase 26b, docs/child-ages.md rule 5): the post that creates a
// reservation keeps its child ages adjusted or assumed in the job store; a re-post that skips it
// (nothing sent, nothing transformed) keeps them, so Step 6 Verify still lists them.
func TestPostKeepsChildAgeNotes(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := copyReservations(t, "30081652") // 1 child in V5 bucket 1, no age
	check := func(when string) {
		t.Helper()
		notes, err := st.ChildAgeNotes(ctx)
		if err != nil || len(notes) != 1 || notes[0].SrcID != "30081652" || notes[0].File != files[0] ||
			!strings.Contains(notes[0].Note, "1 child in V5 bucket 1 without an age: age 9 assumed") {
			t.Fatalf("%s: notes %+v %v", when, notes, err)
		}
	}
	res, err := Post(ctx, files, postOptions(t, st, cloud))
	if err != nil || res.Reservations.Created != 1 {
		t.Fatalf("%v %+v %v", err, res.Reservations, errorsOf(res.Problems))
	}
	check("after the create")
	again, err := Post(ctx, files, postOptions(t, st, cloud))
	if err != nil || again.Reservations.Skipped != 1 || cloud.resCreates != 1 {
		t.Fatalf("re-post %v %+v", err, again.Reservations)
	}
	check("after a re-post that skips it")
}

// TestPostUpdateReplacesChildAgeNotes: an update sends a new version, so its notes replace the
// old ones; a version with no adjusted or assumed age removes them.
func TestPostUpdateReplacesChildAgeNotes(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files, _ := changedReservation(t, st, cloud) // 29525401: no children
	if err := st.SetChildAgeNotes(ctx, "29525401", files[0], []string{"age 12 assumed"}); err != nil {
		t.Fatal(err)
	}
	res, _ := Post(ctx, files, updateOptions(t, st, cloud))
	if res.Reservations.Updated != 1 {
		t.Fatalf("update: %+v %v", res.Reservations, errorsOf(res.Problems))
	}
	if notes, err := st.ChildAgeNotes(ctx); err != nil || len(notes) != 0 {
		t.Errorf("notes after the update %+v %v", notes, err)
	}
}
