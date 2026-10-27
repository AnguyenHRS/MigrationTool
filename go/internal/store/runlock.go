package store

import (
	"errors"
	"fmt"
)

// ErrLocked: another process (or another Open in this one) holds the job store for writing.
// Two runs on one store could both take an inflight job for a lost answer and create a
// duplicate in OPERA Cloud, so a writable store is held by one run at a time.
var ErrLocked = errors.New("another run is using this job store")

// lockPath is the run lock next to the store. The OS frees the lock when the process ends,
// also after a crash, so a stale lock file never blocks the next run.
func lockPath(storePath string) string { return storePath + ".lock" }

// runLock takes the run lock of storePath; release frees it.
func runLock(storePath string) (release func() error, err error) {
	f, err := lockFile(lockPath(storePath))
	if errors.Is(err, errHeld) {
		return nil, fmt.Errorf("job store %s: %w (lock %s): wait for it to finish", storePath, ErrLocked, lockPath(storePath))
	}
	if err != nil {
		return nil, fmt.Errorf("job store run lock %s: %w", lockPath(storePath), err)
	}
	return f.Close, nil
}

// errHeld is returned by lockFile when the lock is held elsewhere.
var errHeld = errors.New("lock held")
