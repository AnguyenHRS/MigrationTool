package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRunsDir(t *testing.T) {
	for _, tc := range []struct{ store, want string }{
		{filepath.Join("h", "store", "store.db"), filepath.Join("h", "runs")},
		{filepath.Join("h", "runs", "store.db"), filepath.Join("h", "runs")},
		{filepath.Join("h", "runs", "uat-33e", "store.db"), filepath.Join("h", "runs", "uat-33e")},
		{"store.db", "."},
	} {
		if got := RunsDir(tc.store); got != tc.want {
			t.Errorf("RunsDir(%s) = %s, want %s", tc.store, got, tc.want)
		}
	}
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestMoveStore(t *testing.T) {
	hotel := t.TempDir()
	runs, dst := filepath.Join(hotel, "runs"), filepath.Join(hotel, "store")
	from, to := filepath.Join(runs, "store.db"), filepath.Join(dst, "store.db")
	files := map[string]string{
		"store.db": "db", "store.db-wal": "wal", "store.db-shm": "shm",
		"audit.db": "audit", "audit.db-wal": "awal", "audit.db.aside-20261123-150000": "aside",
		"backup/store-20261123-150029-before-v14.db": "bak",
	}
	for name, body := range files {
		writeFile(t, filepath.Join(runs, name), body)
	}
	stay := map[string]string{"20261123-155450/summary.json": "{}", "ai/xmlchanges.json": "[]", "oxi2ohip-ui.json": "{}"}
	for name, body := range stay {
		writeFile(t, filepath.Join(runs, name), body)
	}

	moved, err := MoveStore(from, to)
	if err != nil || !moved {
		t.Fatalf("MoveStore: %v %v", moved, err)
	}
	for name, body := range files {
		if b, err := os.ReadFile(filepath.Join(dst, name)); err != nil || string(b) != body {
			t.Errorf("store/%s: %q %v", name, b, err)
		}
		if _, err := os.Stat(filepath.Join(runs, name)); err == nil {
			t.Errorf("runs/%s still there", name)
		}
	}
	for name := range stay {
		if _, err := os.Stat(filepath.Join(runs, name)); err != nil {
			t.Errorf("runs/%s moved: %v", name, err)
		}
	}
	if _, err := os.Stat(from + ".lock"); err == nil {
		t.Error("old lock file left in runs/")
	}

	// Moved already: nothing to do.
	if moved, err := MoveStore(from, to); err != nil || moved {
		t.Errorf("second MoveStore: %v %v", moved, err)
	}

	// The runs folder of the moved store is still the hotel's.
	if RunsDir(to) != runs {
		t.Errorf("RunsDir(%s) = %s", to, RunsDir(to))
	}
}

func TestMoveStoreBothPlaces(t *testing.T) {
	hotel := t.TempDir()
	from, to := filepath.Join(hotel, "runs", "store.db"), filepath.Join(hotel, "store", "store.db")
	writeFile(t, from, "old")
	writeFile(t, from+"-wal", "oldwal")
	writeFile(t, to, "new")
	if _, err := MoveStore(from, to); !errors.Is(err, ErrBothStores) {
		t.Fatalf("err = %v, want ErrBothStores", err)
	}
	for path, want := range map[string]string{from: "old", from + "-wal": "oldwal", to: "new"} {
		if b, _ := os.ReadFile(path); string(b) != want {
			t.Errorf("%s = %q, want %q (nothing may move)", path, b, want)
		}
	}
}

func TestMoveStoreLocked(t *testing.T) {
	hotel := t.TempDir()
	from, to := filepath.Join(hotel, "runs", "store.db"), filepath.Join(hotel, "store", "store.db")
	st, err := Open(from) // a run holds the store
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := MoveStore(from, to); !errors.Is(err, ErrLocked) {
		t.Fatalf("err = %v, want ErrLocked", err)
	}
	if _, err := os.Stat(from); err != nil {
		t.Errorf("store moved while held: %v", err)
	}
	if _, err := os.Stat(to); err == nil {
		t.Error("store/store.db made while the store was held")
	}
}

func TestOpenMovedStoreMissingSeesRunsHistory(t *testing.T) {
	hotel := t.TempDir()
	writeFile(t, filepath.Join(hotel, "runs", "20261123-155450", "post.log"), "posted")
	_, err := Open(filepath.Join(hotel, "store", "store.db"))
	if !errors.Is(err, ErrMissing) {
		t.Fatalf("err = %v, want ErrMissing (post history is in runs/)", err)
	}
}
