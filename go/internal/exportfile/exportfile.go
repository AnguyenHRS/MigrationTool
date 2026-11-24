// Package exportfile knows where an export file is after a post: the desktop app moves each file
// into a sort folder of its export folder, while the job store keeps the path it was posted from.
// Shared by the CLI, the app and the actions that read a record's V5 file again (phase 22d).
package exportfile

import (
	"os"
	"path/filepath"
	"strings"
)

// SortFolders are the subfolders an export folder's files are moved into after a post (the
// desktop app does it): they are never read again, by any command. Ignore holds files with
// nothing left to migrate (packages that ended before the business date). UPDATE holds files
// whose records are in OPERA Cloud already and only their update is left: the update was refused
// (phase 37f), or the file was set aside with Update changed records = No (phase 19). Failed_update
// held the refused updates in phase 37c; nothing is sorted there any more, but its files are still
// listed by Post failed files again and settled.
var SortFolders = []string{"Success", "Failed", "Failed_update", "Pending", "Ignore", "UPDATE"}

// Top and Gone are the Folder values of a file that is in no sort folder.
const (
	Top  = "(not sorted)" // still directly in its export folder
	Gone = "(not found)"
)

// IsSortFolder tells whether a folder name is one of SortFolders (any case).
func IsSortFolder(name string) bool {
	for _, s := range SortFolders {
		if strings.EqualFold(name, s) {
			return true
		}
	}
	return false
}

// Find returns where a job's file is now and the folder it is in (Top, a sort folder, or Gone
// with path ""). The job keeps the path the file was posted from (a relative one is read from
// the working directory, as the post did), which may already be inside a sort folder.
func Find(path string) (now, folder string) {
	path = filepath.FromSlash(strings.ReplaceAll(path, `\`, "/"))
	dir, base := filepath.Dir(path), filepath.Base(path)
	if IsSortFolder(filepath.Base(dir)) {
		dir = filepath.Dir(dir)
	}
	if p := filepath.Join(dir, base); isFile(p) {
		return p, Top
	}
	for _, s := range SortFolders {
		if p := filepath.Join(dir, s, base); isFile(p) {
			return p, s
		}
	}
	return "", Gone
}

func isFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir()
}
