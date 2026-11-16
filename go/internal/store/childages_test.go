package store

import (
	"context"
	"path/filepath"
	"testing"
)

// TestChildAgeNotes: notes are replaced per reservation, none removes them, and a read-only
// open of the same store reads them.
func TestChildAgeNotes(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "store.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetChildAgeNotes(ctx, "2", "b.xml", []string{"x", "y"}); err != nil {
		t.Fatal(err)
	}
	st.SetChildAgeNotes(ctx, "1", "a.xml", []string{"old"})
	st.SetChildAgeNotes(ctx, "1", "a2.xml", []string{"new"})
	st.SetChildAgeNotes(ctx, "3", "c.xml", []string{"gone"})
	st.SetChildAgeNotes(ctx, "3", "c.xml", nil)
	st.Close()

	ro, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	got, err := ro.ChildAgeNotes(ctx)
	want := []ChildAgeNote{{"1", "a2.xml", "new"}, {"2", "b.xml", "x"}, {"2", "b.xml", "y"}}
	if err != nil || len(got) != len(want) {
		t.Fatalf("%+v %v", got, err)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: %+v, want %+v", i, got[i], want[i])
		}
	}
	if err := ro.SetChildAgeNotes(ctx, "1", "", nil); err == nil {
		t.Error("read-only store written")
	}
}
