package store

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func countJobs(t *testing.T, dsn string) int {
	t.Helper()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM jobs`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestCheckpointOnClose (phase 32e): Checkpoint empties the write-ahead log into the store
// file; Close copies the log into the file too, also while a reader is open (then SQLite's
// own checkpoint at the last close does not run). The file is read with immutable=1, which
// ignores the log, so only what reached the file counts.
func TestCheckpointOnClose(t *testing.T) {
	s, path := openTemp(t)
	for i := 0; i < 20; i++ {
		enqueue(t, s, fmt.Sprintf("P%d", i))
	}
	if err := s.Checkpoint(); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path + "-wal"); err == nil && info.Size() != 0 {
		t.Errorf("log is %d bytes after the checkpoint", info.Size())
	}
	enqueue(t, s, "P99")
	reader, err := OpenReadOnly(path) // keeps the store open after the writer's Close
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if n := countJobs(t, "file:"+filepath.ToSlash(path)+"?immutable=1"); n != 21 {
		t.Errorf("%d jobs in the store file after Close, want 21", n)
	}
}

// TestBackupKeepsFive: each backup passes its own check, holds the jobs, and only the newest
// five stay, plus the newest one taken before a schema upgrade; a temporary file left by a
// killed backup is removed.
func TestBackupKeepsFive(t *testing.T) {
	s, path := openTemp(t)
	enqueue(t, s, "P1")
	base := time.Now().Add(-time.Hour)
	stamp := func(b string, i int) {
		os.Chtimes(b, base.Add(time.Duration(i)*time.Minute), base.Add(time.Duration(i)*time.Minute))
	}
	up, err := s.Backup("store-20261101-before-v13")
	if err != nil {
		t.Fatal(err)
	}
	stamp(up, 0)
	os.WriteFile(filepath.Join(BackupDir(path), ".store-killed.tmp"), []byte("half"), 0o644)
	var names []string
	for i := 1; i <= 7; i++ {
		b, err := s.Backup(fmt.Sprintf("store-run%d", i))
		if err != nil {
			t.Fatal(err)
		}
		if err := checkFile(b); err != nil {
			t.Fatalf("backup %s: %v", b, err)
		}
		stamp(b, i) // a minute apart, so "newest" does not depend on the clock's resolution
		names = append(names, filepath.Base(b))
	}
	s.Backup("store-run8") // prunes with every time set
	got := Backups(path)
	if len(got) != 6 {
		t.Fatalf("%d backups kept, want 5 and the upgrade one: %v", len(got), got)
	}
	if _, err := os.Stat(up); err != nil {
		t.Errorf("the backup before the upgrade was pruned")
	}
	if _, err := os.Stat(filepath.Join(BackupDir(path), ".store-killed.tmp")); err == nil {
		t.Errorf("the temporary file of a killed backup is still there")
	}
	if filepath.Base(LatestBackup(path)) != "store-run8.db" {
		t.Errorf("latest %s", LatestBackup(path))
	}
	if n := countJobs(t, "file:"+filepath.ToSlash(LatestBackup(path))+"?mode=ro"); n != 1 {
		t.Errorf("backup holds %d jobs, want 1", n)
	}
}

// damage overwrites the pages after the header of a closed store.
func damage(t *testing.T, path string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := 4096; i < len(raw) && i < 4096*4; i++ {
		raw[i] = 0xFF
	}
	os.Remove(path + "-wal")
	os.Remove(path + "-shm")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestQuickCheckRefuses: a damaged store gives ErrCorrupt naming the newest backup, from Open
// or from QuickCheck; a file that is no database too.
func TestQuickCheckRefuses(t *testing.T) {
	s, path := openTemp(t)
	for i := 0; i < 200; i++ {
		enqueue(t, s, fmt.Sprintf("P%d", i))
	}
	if err := s.QuickCheck(ctx); err != nil {
		t.Fatalf("a good store: %v", err)
	}
	backup, err := s.Backup("store-good")
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	damage(t, path)
	st, err := Open(path)
	if err == nil {
		err = st.QuickCheck(ctx)
		st.Close()
	}
	if !errors.Is(err, ErrCorrupt) || !strings.Contains(err.Error(), backup) {
		t.Errorf("damaged store: %v", err)
	}
	notDB := filepath.Join(t.TempDir(), "x.db")
	os.WriteFile(notDB, []byte("this is not a database, just text, long enough to have a header....."), 0o644)
	if _, err := Open(notDB); !errors.Is(err, ErrCorrupt) || !strings.Contains(err.Error(), "no backup") {
		t.Errorf("not a database: %v", err)
	}
}

// TestQuickCheckNoFalseCorrupt: a store copied with its log but without the -shm (a folder
// copy, a sync, a crash) still has writes only in the log; it opens, its log is applied and
// it passes the check. It is never called damaged.
func TestQuickCheckNoFalseCorrupt(t *testing.T) {
	s, path := openTemp(t)
	for i := 0; i < 50; i++ {
		enqueue(t, s, fmt.Sprintf("P%d", i))
	}
	copyTo := filepath.Join(t.TempDir(), "runs", "store.db")
	os.MkdirAll(filepath.Dir(copyTo), 0o755)
	for _, ext := range []string{"", "-wal"} { // copied while open: the writes are in the log
		in, err := os.Open(path + ext)
		if err != nil {
			t.Fatal(err)
		}
		out, _ := os.Create(copyTo + ext)
		io.Copy(out, in)
		in.Close()
		out.Close()
	}
	if info, _ := os.Stat(copyTo + "-wal"); info == nil || info.Size() == 0 {
		t.Fatal("the copy has no log: the test proves nothing")
	}
	st, err := Open(copyTo)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := st.QuickCheck(ctx); err != nil {
		t.Fatalf("a store with an unapplied log: %v", err)
	}
	var n int
	st.db.QueryRow(`SELECT COUNT(*) FROM jobs`).Scan(&n)
	if n != 50 {
		t.Errorf("%d jobs after the log was applied, want 50", n)
	}
}

// TestOpenRefusesMissingWithHistory: every writable Open (post, monitor, resolve, utility,
// update, import) refuses to create an empty store where a hotel has posted; a new hotel gets one.
func TestOpenRefusesMissingWithHistory(t *testing.T) {
	runs := filepath.Join(t.TempDir(), "runs")
	path := filepath.Join(runs, "store.db")
	st, err := Open(path)
	if err != nil {
		t.Fatalf("a new hotel: %v", err)
	}
	st.Close()
	os.MkdirAll(filepath.Join(runs, "20261101-100000"), 0o755)
	os.WriteFile(filepath.Join(runs, "20261101-100000", "post.log"), []byte("post started\n"), 0o644)
	for _, f := range []string{path, path + "-wal", path + "-shm"} {
		os.Remove(f)
	}
	if _, err := Open(path); !errors.Is(err, ErrMissing) {
		t.Fatalf("missing store with a post: %v", err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("the refused Open created a store")
	}
	if err := StartNew(path); err != nil {
		t.Fatal(err)
	}
}

// TestRestoreAndStartNew: Restore puts the newest backup in place (the damaged file and its
// stray log are set aside, not applied to the restored one); StartNew makes an empty store.
func TestRestoreAndStartNew(t *testing.T) {
	s, path := openTemp(t)
	enqueue(t, s, "P1")
	if _, err := s.Backup("store-one"); err != nil {
		t.Fatal(err)
	}
	enqueue(t, s, "P2")
	s.Close()
	os.WriteFile(path, []byte("damaged damaged damaged damaged damaged damaged damaged damaged"), 0o644)
	os.WriteFile(path+"-wal", []byte("stray log"), 0o644)

	b, err := Restore(path)
	if err != nil || filepath.Base(b) != "store-one.db" {
		t.Fatalf("restore: %s %v", b, err)
	}
	if aside, _ := filepath.Glob(path + ".aside-*"); len(aside) != 2 {
		t.Errorf("set aside: %v, want the store and its log", aside)
	}
	if _, err := os.Stat(path + "-wal"); err == nil {
		t.Errorf("the old log is next to the restored store")
	}
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	st.db.QueryRow(`SELECT COUNT(*) FROM jobs`).Scan(&n)
	st.Close()
	if n != 1 {
		t.Errorf("restored store holds %d jobs, want the backup's 1", n)
	}

	os.Remove(path)
	if err := StartNew(path); err != nil {
		t.Fatal(err)
	}
	st, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if blank, _ := st.Blank(ctx); !blank {
		t.Errorf("a new store is not blank")
	}
	if _, err := Restore(filepath.Join(t.TempDir(), "runs", "store.db")); err == nil {
		t.Errorf("Restore without a backup succeeded")
	}
}

// TestRestoreRefusesHeldSidecar: when the old store's log is held by another process, Restore
// changes nothing (no store without its log, no restored file next to an old log).
func TestRestoreRefusesHeldSidecar(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("an open file blocks a rename on Windows only")
	}
	s, path := openTemp(t)
	enqueue(t, s, "P1")
	if _, err := s.Backup("store-one"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	os.WriteFile(path+"-wal", []byte("log held by another process"), 0o644)
	held, err := os.Open(path + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	before, _ := os.ReadFile(path)
	if _, err := Restore(path); err == nil || !strings.Contains(err.Error(), "nothing was changed") {
		t.Fatalf("restore with a held log: %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(before) {
		t.Errorf("the store was changed: %v", err)
	}
	if aside, _ := filepath.Glob(path + ".aside-*"); len(aside) != 0 {
		t.Errorf("half moved: %v", aside)
	}
}

// TestBackupBeforeUpgrade: a store of an older schema is copied before it is upgraded.
func TestBackupBeforeUpgrade(t *testing.T) {
	s, path := openTemp(t)
	enqueue(t, s, "P1")
	if _, err := s.db.Exec(`PRAGMA user_version = 12`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	got := Backups(path)
	if len(got) != 1 || !strings.Contains(got[0], fmt.Sprintf("before-v%d", schemaVersion)) {
		t.Fatalf("backups after an upgrade: %v", got)
	}
	ro, err := OpenReadOnly(got[0])
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	if ro.version != 12 {
		t.Errorf("the backup is version %d, want the old 12", ro.version)
	}
}

// TestHasPostHistory: only a live post counts (post.log, or a summary.json with mode post),
// not a dry run or other folders.
func TestHasPostHistory(t *testing.T) {
	runs := t.TempDir()
	write := func(dir, name, body string) {
		os.MkdirAll(filepath.Join(runs, dir), 0o755)
		os.WriteFile(filepath.Join(runs, dir, name), []byte(body), 0o644)
	}
	if HasPostHistory(runs) {
		t.Fatal("an empty runs folder has no history")
	}
	write("20261101-100000", "summary.json", `{"blocks":{"planned":3},"mode":"dry-run","operations":{}}`)
	write("report-1", "summary.json", `{"kind":"x"}`)
	write("broken", "summary.json", `{not json`)
	if HasPostHistory(runs) {
		t.Fatal("a dry run is not a post")
	}
	write("20261102-100000", "summary.json", `{"arAccounts":{"created":1},"interrupted":true,"mode":"post"}`)
	if !HasPostHistory(runs) {
		t.Fatal("a post before 32d (summary only) is history")
	}
	runs = t.TempDir()
	write("20261103-100000", "post.log", "post started\n")
	if !HasPostHistory(runs) {
		t.Fatal("a folder with post.log is history")
	}
}
