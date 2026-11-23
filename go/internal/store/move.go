package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ErrBothStores: a store file is in the old runs/ place and in the new store/ place. Which one
// holds the hotel's history is the user's call, so nothing is moved.
var ErrBothStores = errors.New("a job store is in both places")

// MoveStore moves the job store at from, with its own files, to the store at to (phase 34a:
// <hotel>/runs/store.db -> <hotel>/store/store.db). Moved: the store and its -wal/-shm (the
// WAL holds committed rows, so it must travel with the file), audit.db with its side files and
// set-aside copies, and the backup/ folder. Run folders and everything else stay.
//
// It does nothing when from does not exist. It refuses when to already exists (ErrBothStores)
// and when a run holds the store (ErrLocked). A failed rename moves back what was moved, so
// the store is never split between the two folders.
func MoveStore(from, to string) (moved bool, err error) {
	if _, err := os.Stat(from); errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if _, err := os.Stat(to); err == nil {
		return false, fmt.Errorf("%w: %s and %s; keep the one with the hotel's posts and move the other away", ErrBothStores, from, to)
	}
	release, err := runLock(from)
	if err != nil {
		return false, err
	}
	fromDir, toDir := filepath.Dir(from), filepath.Dir(to)
	if err := os.MkdirAll(toDir, 0o755); err != nil {
		release()
		return false, err
	}
	type pair struct{ from, to string }
	var items []pair
	for _, ext := range []string{"", "-wal", "-shm"} {
		items = append(items, pair{from + ext, to + ext})
	}
	audits, _ := filepath.Glob(filepath.Join(fromDir, "audit.db*"))
	for _, p := range audits {
		items = append(items, pair{p, filepath.Join(toDir, filepath.Base(p))})
	}
	items = append(items, pair{BackupDir(from), BackupDir(to)})

	var done []pair
	undo := func() {
		for i := len(done) - 1; i >= 0; i-- {
			os.Rename(done[i].to, done[i].from)
		}
	}
	for _, it := range items {
		if _, err := os.Stat(it.from); errors.Is(err, os.ErrNotExist) {
			continue
		}
		if _, err := os.Stat(it.to); err == nil {
			undo()
			release()
			return false, fmt.Errorf("move job store: %s already exists", it.to)
		}
		if err := os.Rename(it.from, it.to); err != nil {
			undo()
			release()
			return false, fmt.Errorf("move job store (nothing moved): %w", err)
		}
		done = append(done, it)
	}
	release()
	// The lock file is empty and only a name to lock; the old one goes, the next Open makes it.
	// A failure leaves a stale empty file in runs/, which is harmless.
	os.Remove(lockPath(from))
	return true, nil
}
