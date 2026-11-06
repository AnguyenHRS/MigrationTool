package ui

import (
	"context"
	"errors"
	"path/filepath"

	"oxi2ohip/internal/utility"
)

// The Utilities tab (phase 16a): each utility checks, plans and posts one V5 CSV export with
// `utility check|post [--dry-run] <kind> <csv>`. Post is refused unless the last check of the
// same kind found no error in the same file content, as the main post needs a clean validate.

// UtilityCheck checks a CSV file against OPERA Cloud (read-only); a check with no error opens
// the post for that file as it is now.
func (a *App) UtilityCheck(kind, csv string) (Result, error) {
	path := a.abs(csv)
	r, err := a.command(context.Background(), nil, "utility", "check", kind, path)
	if err != nil {
		return r, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.utilityChecked == nil {
		a.utilityChecked = map[string]string{}
	}
	delete(a.utilityChecked, kind)
	if r.ExitCode == 0 {
		if h, err := utility.FileHash(path); err == nil {
			a.utilityChecked[kind] = path + "|" + h
		}
	}
	return r, nil
}

// UtilityDryRun plans the requests of a CSV file into a run folder (read-only).
func (a *App) UtilityDryRun(kind, csv string) (Result, error) {
	return a.command(context.Background(), nil, "utility", "post", "--dry-run", kind, a.abs(csv))
}

// UtilityPostReady tells whether the post of a CSV file is open: its last check found no error
// and the file has not changed since.
func (a *App) UtilityPostReady(kind, csv string) bool {
	path := a.abs(csv)
	h, err := utility.FileHash(path)
	if err != nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.utilityChecked[kind] == path+"|"+h
}

// UtilityPost posts a CSV file to OPERA Cloud; refused unless UtilityPostReady.
func (a *App) UtilityPost(kind, csv string) (Result, error) {
	if !a.UtilityPostReady(kind, csv) {
		return Result{}, errors.New("post refused: check the file first (the last check found errors, or the file changed since)")
	}
	return a.command(context.Background(), []string{"--verbose"}, "utility", "post", kind, a.abs(csv))
}

// OpenCSV opens a file dialog for a CSV export, in the folder of the current file when there
// is one (empty result when cancelled).
func (a *App) OpenCSV(title, current string) (string, error) {
	if a.PickOpenFile == nil {
		return "", errors.New("no file dialog")
	}
	dir := a.abs(filepath.Dir(a.paths.Store))
	if current != "" {
		dir = filepath.Dir(a.abs(current))
	}
	return a.PickOpenFile(title, dir, "csv")
}

// UtilityCompare compares a ledger's CSV export and OPERA Cloud with the V5 report of the same
// ledger (phase 16f, `utility compare`; read-only, never posts).
func (a *App) UtilityCompare(kind, csv, report string) (Result, error) {
	if report == "" {
		return Result{}, errors.New("choose the V5 report (PDF) first")
	}
	return a.command(context.Background(), nil, "utility", "compare", kind, a.abs(csv), a.abs(report))
}

// OpenPDF opens a file dialog for a V5 report, in the folder of the current report or else of
// the CSV file (empty result when cancelled).
func (a *App) OpenPDF(title, current, csv string) (string, error) {
	if a.PickOpenFile == nil {
		return "", errors.New("no file dialog")
	}
	dir := a.abs(filepath.Dir(a.paths.Store))
	switch {
	case current != "":
		dir = filepath.Dir(a.abs(current))
	case csv != "":
		dir = filepath.Dir(a.abs(csv))
	}
	return a.PickOpenFile(title, dir, "pdf")
}

// UtilityReport is the V5 report last chosen for a ledger (remembered between starts).
func (a *App) UtilityReport(kind string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.reportFiles[kind]
}

// SetUtilityReport remembers the V5 report of a ledger.
func (a *App) SetUtilityReport(kind, path string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.reportFiles == nil {
		a.reportFiles = map[string]string{}
	}
	a.reportFiles[kind] = path
	return a.saveState()
}

// UtilityFile is the CSV file last chosen for a utility (remembered between starts).
func (a *App) UtilityFile(kind string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.utilityFiles[kind]
}

// SetUtilityFile remembers the CSV file of a utility.
func (a *App) SetUtilityFile(kind, path string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.utilityFiles == nil {
		a.utilityFiles = map[string]string{}
	}
	a.utilityFiles[kind] = path
	return a.saveState()
}

// Group is the menu tab last open: "oxi2ohip" (the migration screens) or "utilities".
func (a *App) Group() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.group == "" {
		return "oxi2ohip"
	}
	return a.group
}

// SetGroup remembers the menu tab.
func (a *App) SetGroup(group string) error {
	if group != "oxi2ohip" && group != "utilities" {
		return errors.New("unknown menu tab " + group)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.group = group
	return a.saveState()
}
