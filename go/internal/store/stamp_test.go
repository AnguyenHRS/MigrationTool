package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// TestStampTypeChange (phase 48): another stamp type is refused while done profiles may carry
// the recorded one; the same type, switching off, no recorded type and no old type are allowed;
// removing the stamps (22c) lifts it.
func TestStampTypeChange(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	done := func(entity, src, step string) {
		j, err := s.Enqueue(ctx, entity, src, step, "f", "h")
		if err == nil {
			j, err = s.Begin(ctx, j)
		}
		if err == nil {
			_, err = s.Done(ctx, j, "900")
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	change := func(old, next string) string {
		t.Helper()
		why, err := s.StampTypeChange(ctx, old, next)
		if err != nil {
			t.Fatal(err)
		}
		return why
	}
	if why := change("", "B"); why != "" {
		t.Errorf("empty store, nothing recorded: %q", why)
	}
	done(EntityProfile, "p1", StepCreate)
	if why := change("A", "B"); !strings.Contains(why, "1 profiles are stamped with A") {
		t.Errorf("old type from the settings: %q", why)
	}
	if err := s.SetStampType(ctx, "A"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.StampType(ctx); got != "A" {
		t.Errorf("recorded %q", got)
	}
	for _, tt := range []struct{ old, next, want string }{
		{"", "B", "stamped with A"}, // the record wins over the settings
		{"B", "B", "stamped with A"},
		{"", "a", ""},
		{"", "", ""},
	} {
		if why := change(tt.old, tt.next); (tt.want == "") != (why == "") || !strings.Contains(why, tt.want) {
			t.Errorf("%q -> %q: %q", tt.old, tt.next, why)
		}
	}
	done(EntityStampRemoval, "p1", StepRemove)
	if why := change("", "B"); why != "" {
		t.Errorf("stamps removed: %q", why)
	}
}
