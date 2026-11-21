// Package fsutil holds file helpers shared by the CLI and the app.
package fsutil

import (
	"fmt"
	"os"
	"path/filepath"
)

// WriteAtomic replaces path with data so that a crash or a power cut leaves either the old
// file or the new one, never half of it (phase 32d): the data goes to a temporary file in the
// same folder, is synced to disk, then renamed over path. The folder is created if needed.
func WriteAtomic(path string, data []byte, perm os.FileMode) error {
	return WriteAtomicChecked(path, data, perm, nil)
}

// WriteAtomicChecked is WriteAtomic with a check of the temporary file before the rename (a
// settings file that must load back); a failed check leaves path as it was.
func WriteAtomicChecked(path string, data []byte, perm os.FileMode, check func(tmp string) error) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+"-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name) // a no-op after the rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	// Without the sync the rename can reach the disk before the data: after a power cut the
	// file would be there, but empty.
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, perm); err != nil {
		return err
	}
	if check != nil {
		if err := check(name); err != nil {
			return err
		}
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("replace %s: %w", path, err)
	}
	syncDir(dir)
	return nil
}

// syncDir makes the rename itself durable where the system allows it (not on Windows, where
// a folder cannot be opened for sync; NTFS journals the rename).
func syncDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	d.Sync()
	d.Close()
}
