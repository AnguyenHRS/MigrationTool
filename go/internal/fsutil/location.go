package fsutil

import (
	"path/filepath"
	"strings"
)

// syncNames are the folder names of the sync clients that copy files in the background: a
// SQLite store in such a folder can be uploaded half written or restored from an older copy.
// A name matches when it starts with one of these (OneDrive - Company, Dropbox (Personal)).
var syncNames = []string{"onedrive", "dropbox", "google drive", "googledrive", "icloud"}

// SyncOrNetwork says why path is a poor place for the job store (phase 32e): a network share,
// a network drive or a folder of a sync client. It returns "" for a local folder. The text
// completes "The job store is ...".
func SyncOrNetwork(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	if isNetwork(abs) {
		return "on a network drive"
	}
	for _, part := range strings.FieldsFunc(abs, func(r rune) bool { return r == '\\' || r == '/' }) {
		low := strings.ToLower(part)
		for _, n := range syncNames {
			if strings.HasPrefix(low, n) {
				return "in a " + part + " folder (a sync client)"
			}
		}
	}
	return ""
}
