package store

import "testing"

// TestNoteV5Resort (phase 50): the first post's resort is recorded and a later one does not
// replace it; a new store has none.
func TestNoteV5Resort(t *testing.T) {
	s, _ := openTemp(t)
	if r, err := s.V5Resort(ctx); err != nil || r != "" {
		t.Fatalf("new store: %q, %v", r, err)
	}
	if err := s.NoteV5Resort(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.V5Resort(ctx); r != "" {
		t.Fatalf("empty resort recorded as %q", r)
	}
	for _, r := range []string{" AJM ", "OGP"} {
		if err := s.NoteV5Resort(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	if r, err := s.V5Resort(ctx); err != nil || r != "AJM" {
		t.Errorf("recorded %q, %v; want the first post's AJM", r, err)
	}
}
