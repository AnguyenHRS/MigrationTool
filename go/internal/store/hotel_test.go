package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBlankIgnoresMonitorRuns (H5): runs that post nothing (monitor, resolve, import) leave a
// store blank; a post, utility post or update post run makes it used.
func TestBlankIgnoresMonitorRuns(t *testing.T) {
	s, _ := openTemp(t)
	for _, mode := range []string{"monitor reservations", "monitor availability", "import-legacy", "resolve"} {
		if err := s.StartRun(ctx, "r-"+mode, mode); err != nil {
			t.Fatal(err)
		}
	}
	if blank, err := s.Blank(ctx); err != nil || !blank {
		t.Fatalf("store with monitor runs only: blank %v, %v", blank, err)
	}
	for _, mode := range []string{"post", "utility room-status", "update profile-email"} {
		s2, _ := openTemp(t)
		s2.StartRun(ctx, "r1", mode)
		if blank, err := s2.Blank(ctx); err != nil || blank {
			t.Errorf("store with a %q run: blank %v, %v", mode, blank, err)
		}
	}
}

// TestMigrateV14: a version 13 store is copied first, keeps its jobs, gets the meta table, and
// has no ID until its first post.
func TestMigrateV14(t *testing.T) {
	s, path := openTemp(t)
	enqueue(t, s, "P1")
	if _, err := s.db.Exec(`DROP TABLE meta; PRAGMA user_version = 13`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if st.version != schemaVersion {
		t.Fatalf("version %d", st.version)
	}
	if b := Backups(path); len(b) != 1 || !strings.Contains(b[0], fmt.Sprintf("before-v%d", schemaVersion)) {
		t.Errorf("backups: %v", b)
	}
	if _, found, err := st.Get(ctx, EntityProfile, "P1", StepCreate); err != nil || !found {
		t.Errorf("job lost in the upgrade: %v %v", found, err)
	}
	if id, err := st.ID(ctx); err != nil || id != "" {
		t.Errorf("ID before the first post: %q %v", id, err)
	}
	id, err := st.EnsureID(ctx)
	if err != nil || len(id) != 32 {
		t.Fatalf("EnsureID: %q %v", id, err)
	}
	if again, _ := st.EnsureID(ctx); again != id {
		t.Errorf("the ID changed: %q -> %q", id, again)
	}
}

// TestCheckIdentity: the decisions of the hotel record, store by store.
func TestCheckIdentity(t *testing.T) {
	t.Setenv(StateDirEnv, t.TempDir())
	k := HotelKey{Host: "a.oc-test.com", Hotel: "AJM"}
	own, ownPath := openTemp(t)
	// No record: anything goes (a hotel's first post with this build).
	if err := CheckIdentity(ctx, nil, ownPath, k, false); err != nil {
		t.Fatalf("no record, no store: %v", err)
	}
	if err := own.StartPostRun(ctx, k, "run1", "post"); err != nil {
		t.Fatal(err)
	}
	if err := CheckIdentity(ctx, own, ownPath, k, false); err != nil {
		t.Errorf("the hotel's store: %v", err)
	}
	// Another hotel on the same host has no record.
	if err := CheckIdentity(ctx, nil, ownPath, HotelKey{Host: "a.oc-test.com", Hotel: "BKK"}, false); err != nil {
		t.Errorf("another hotel: %v", err)
	}
	if err := CheckIdentity(ctx, nil, "x.db", k, false); !errors.Is(err, ErrMissing) {
		t.Errorf("missing store: %v", err)
	}
	if err := CheckIdentity(ctx, nil, "x.db", k, true); !errors.Is(err, ErrMissing) {
		t.Errorf("a missing store is never adopted: %v", err)
	}
	blank, blankPath := openTemp(t)
	blank.StartRun(ctx, "m1", "monitor reservations")
	if err := CheckIdentity(ctx, blank, blankPath, k, true); !errors.Is(err, ErrMissing) {
		t.Errorf("blank store (monitor run only): %v", err)
	}
	other, otherPath := openTemp(t)
	enqueue(t, other, "P1")
	if err := CheckIdentity(ctx, other, otherPath, k, false); !errors.Is(err, ErrOtherStore) {
		t.Errorf("other store: %v", err)
	}
	if err := CheckIdentity(ctx, other, otherPath, k, true); err != nil {
		t.Errorf("other store adopted: %v", err)
	}
	// A new store started on purpose (Adopt) passes blank.
	fresh := filepath.Join(t.TempDir(), "runs", "store.db")
	if err := StartNew(fresh); err != nil {
		t.Fatal(err)
	}
	if err := Adopt(ctx, fresh, k); err != nil {
		t.Fatal(err)
	}
	f, err := Open(fresh)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := CheckIdentity(ctx, f, fresh, k, false); err != nil {
		t.Errorf("adopted new store: %v", err)
	}
	if err := CheckIdentity(ctx, own, ownPath, k, false); !errors.Is(err, ErrOtherStore) {
		t.Errorf("the old store after a new one was adopted: %v", err)
	}
}

// TestHotelLockAndRecord: the lock is per hotel, and the record is kept outside the store.
func TestHotelLockAndRecord(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(StateDirEnv, dir)
	k := HotelKey{Host: "127.0.0.1:443", Hotel: "ajm"}
	rel, err := HotelLock(k)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := HotelLock(HotelKey{Host: "127.0.0.1:443", Hotel: "AJM"}); !errors.Is(err, ErrHotelBusy) {
		t.Errorf("second lock of the hotel: %v", err)
	}
	rel()
	if rel, err = HotelLock(k); err != nil {
		t.Errorf("lock after release: %v", err)
	} else {
		rel()
	}
	if err := SaveHotel(k, HotelRecord{StoreID: "x", Store: "s", Run: "r"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "hotels", "127.0.0.1_443", "AJM.json")); err != nil {
		t.Errorf("record file: %v", err)
	}
	if rec, ok, err := LoadHotel(k); !ok || err != nil || rec.StoreID != "x" {
		t.Errorf("record: %+v %v %v", rec, ok, err)
	}
}
