package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"oxi2ohip/internal/report"
)

// Post failed files again (phase 35c; the Pending subfolder too since decisions.md 2026-11-24).
// Step 5 moves a file whose record failed into the export folder's Failed subfolder, and one
// that waits into Pending; no command reads them. A record created in OPERA Cloud whose later
// step failed (preferences, negotiated rates, ...) is retried by posting the same file again:
// the job store sends only the steps that are not done. These two calls list the Failed files
// with why they failed and move the chosen ones back to the folder; Check, Review and Post then
// run as for any file added.

// FailedFile is one XML file of the Failed, UPDATE, Pending or Failed_update subfolder with the open steps of its records.
type FailedFile struct {
	Name   string   `json:"name"`   // base name
	Folder string   `json:"folder"` // Failed, UPDATE, Pending or Failed_update
	Path   string   `json:"path"`   // where it is now
	Steps  []string `json:"steps"`  // "Profile 27576967: Preferences, Failed: <reason>"; empty: nothing open in the store
}

// FailedFiles lists the XML files of folder's Failed, UPDATE, Pending and Failed_update subfolders, in that order, by
// name. An empty list (never null) when there is none.
func (a *App) FailedFiles(folder string) ([]FailedFile, error) {
	if err := a.licensed(); err != nil {
		return nil, err
	}
	defer timed("FailedFiles")()
	if strings.TrimSpace(folder) == "" {
		return nil, errors.New("choose the export folder first")
	}
	a.mu.Lock()
	storePath := a.abs(a.paths.Store)
	a.mu.Unlock()
	steps, _, err := openStepsIn(storePath, a.abs)
	if err != nil {
		return nil, err
	}
	return failedFilesIn(a.abs(folder), steps)
}

// retryFolders are the subfolders "Post failed files again" lists and restores from. UPDATE holds
// files whose record is in OPERA Cloud and whose update is still to do (phase 37f); Failed_update
// is no longer written and stays last so files sorted there before 37f are not stranded.
var retryFolders = []string{"Failed", "UPDATE", "Pending", "Failed_update"}

// failedFilesIn is FailedFiles on a folder path and the store's open steps.
func failedFilesIn(dir string, steps []report.OpenStep) ([]FailedFile, error) {
	out := []FailedFile{}
	for _, sub := range retryFolders {
		entries, err := os.ReadDir(filepath.Join(dir, sub))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("%s folder: %w", sub, err)
		}
		why := map[string][]string{} // base name -> open steps of its records
		for _, s := range steps {
			if !strings.EqualFold(s.Folder, sub) {
				continue
			}
			line := s.Record + " " + s.V5ID + ": " + s.Kind + ", " + s.Status
			if s.Reason != "" {
				line += ": " + s.Reason
			}
			key := strings.ToLower(s.File)
			why[key] = append(why[key], line)
		}
		var files []FailedFile
		for _, e := range entries {
			if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".xml") {
				continue
			}
			f := FailedFile{Name: e.Name(), Folder: sub, Path: filepath.Join(dir, sub, e.Name()), Steps: why[strings.ToLower(e.Name())]}
			if f.Steps == nil {
				f.Steps = []string{}
			}
			files = append(files, f)
		}
		sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
		out = append(out, files...)
	}
	return out, nil
}

// RestoreFailedFiles moves files of folder's Failed, UPDATE, Pending or Failed_update subfolder back into folder, so the
// next Check and Post read them again. Every file must be directly in Failed and its name free in
// folder; otherwise nothing is moved (a file of that name there may be a newer export, never
// overwritten). It returns where each file went.
func (a *App) RestoreFailedFiles(folder string, files []string) ([]string, error) {
	if err := a.licensed(); err != nil {
		return nil, err
	}
	defer timed("RestoreFailedFiles")()
	abs := make([]string, len(files))
	for i, f := range files {
		abs[i] = a.abs(f)
	}
	moved, err := restoreFailed(a.abs(folder), abs)
	if len(moved) > 0 {
		// The files brought back are not left over from the last post: no Sort files for them.
		a.mu.Lock()
		run := a.lastPost[a.abs(folder)]
		a.mu.Unlock()
		markSorted(run)
	}
	return moved, err
}

func restoreFailed(dir string, files []string) ([]string, error) {
	seen := map[string]bool{}
	for _, f := range files {
		base := filepath.Base(f)
		switch {
		case !inRetryFolder(dir, f):
			return []string{}, fmt.Errorf("%s is not in the Failed, UPDATE, Pending or Failed_update folder of %s", base, dir)
		case !fileExists(f):
			return []string{}, fmt.Errorf("%s is no longer in its Failed, UPDATE, Pending or Failed_update folder", base)
		case fileExists(filepath.Join(dir, base)):
			return []string{}, fmt.Errorf("%s is already in the export folder: move or remove one of them first; nothing was moved", base)
		case seen[strings.ToLower(base)]:
			return []string{}, fmt.Errorf("%s is chosen twice", base)
		}
		seen[strings.ToLower(base)] = true
	}
	moved := []string{} // an empty list, never null, for the page
	for _, f := range files {
		to := filepath.Join(dir, filepath.Base(f))
		if err := os.Rename(f, to); err != nil {
			return moved, fmt.Errorf("move %s back: %w", filepath.Base(f), err)
		}
		moved = append(moved, to)
	}
	return moved, nil
}

// inRetryFolder tells whether f sits directly in dir's Failed, UPDATE, Pending or Failed_update subfolder.
func inRetryFolder(dir, f string) bool {
	for _, sub := range retryFolders {
		if strings.EqualFold(filepath.Clean(filepath.Dir(f)), filepath.Clean(filepath.Join(dir, sub))) {
			return true
		}
	}
	return false
}
