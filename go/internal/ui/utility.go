package ui

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strconv"
	"strings"

	"oxi2ohip/internal/utility"
)

// The Utilities tab (phase 16a): each utility checks, plans and posts one V5 CSV export with
// `utility check|post [--dry-run] <kind> <csv>`. Post is refused unless the last check of the
// same kind found no error in the same file content, as the main post needs a clean validate.

// ledgerKinds post line by line: their post opens after any check of the file that found a
// Ready line, so lines in error or waiting do not hold back the good ones ("Post all ready", or
// one line). Room status and OOO/OOS post only after a check with no error.
var ledgerKinds = map[string]bool{"ar-ledger": true, "deposit-ledger": true, "guest-ledger": true}

// hasReady tells whether a check's output has a line that would be posted.
func hasReady(out json.RawMessage) bool {
	var rows []struct {
		Status string `json:"status"`
	}
	if json.Unmarshal(out, &rows) != nil {
		return false
	}
	for _, r := range rows {
		if r.Status == utility.Ready {
			return true
		}
	}
	return false
}

// UtilityCheck checks a CSV file against OPERA Cloud (read-only); a check with no error (a
// ledger: with a Ready line) opens the post for that file as it is now.
func (a *App) UtilityCheck(kind, csv string) (Result, error) {
	if err := a.licensed(); err != nil {
		return Result{}, err
	}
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
	a.rememberWaiting(kind, path, r.Output)
	open := r.ExitCode == 0
	if ledgerKinds[kind] {
		open = r.ExitCode != 2 && hasReady(r.Output) // exit 2: the check stopped
	}
	if open {
		if h, err := utility.FileHash(path); err == nil {
			a.utilityChecked[kind] = path + "|" + h
		}
	}
	a.saveState() // the post stays open after a restart while the file is unchanged
	return r, nil
}

// UtilityDryRun plans the requests of a CSV file into a run folder (read-only).
func (a *App) UtilityDryRun(kind, csv string) (Result, error) {
	if err := a.licensed(); err != nil {
		return Result{}, err
	}
	return a.command(context.Background(), nil, "utility", "post", "--dry-run", kind, a.abs(csv))
}

// UtilityPostReady tells whether the post of a CSV file is open: its last check found no error,
// the file has not changed since, and the job store has no problem (phase 32n).
func (a *App) UtilityPostReady(kind, csv string) bool {
	return a.utilityFileReady(kind, csv) && a.storeRefusal() == nil
}

// utilityFileReady: the last check of the file found no error and the file has not changed since.
func (a *App) utilityFileReady(kind, csv string) bool {
	path := a.abs(csv)
	h, err := utility.FileHash(path)
	if err != nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.utilityChecked[kind] == path+"|"+h
}

// utilityPost posts a CSV file to OPERA Cloud; refused unless UtilityPostReady. For a ledger,
// lines picks the CSV lines to post (empty: every Ready line). The screens post through the
// confirmed calls of utility_waiting.go.
func (a *App) utilityPost(kind, csv string, lines []int) (Result, error) {
	if !a.utilityFileReady(kind, csv) {
		if ledgerKinds[kind] {
			return Result{}, errors.New("post refused: check the file first (the last check found no Ready line, or the file changed since)")
		}
		return Result{}, errors.New("post refused: check the file first (the last check found errors, or the file changed since)")
	}
	if err := a.storeRefusal(); err != nil {
		return Result{}, err
	}
	args := append([]string{"utility", "post"}, a.storeArgs()...)
	args = append(args, kind, a.abs(csv))
	if len(lines) > 0 {
		if !ledgerKinds[kind] {
			return Result{}, errors.New("posting chosen lines is for the ledgers only")
		}
		s := make([]string, len(lines))
		for i, n := range lines {
			s[i] = strconv.Itoa(n)
		}
		args = append(args, "--lines", strings.Join(s, ","))
	}
	r, err := a.command(context.Background(), []string{"--verbose"}, args...)
	a.notePostRefusal(r) // a store refused at the post's start: Step 5 offers the way out
	if err == nil {
		a.mu.Lock()
		a.rememberWaiting(kind, a.abs(csv), r.Output) // the lines the post left waiting
		a.saveState()
		a.mu.Unlock()
	}
	return r, err
}

// OpenCSV opens a file dialog for a CSV export, in the folder of the current file when there
// is one (empty result when cancelled).
func (a *App) OpenCSV(title, current string) (string, error) {
	if err := a.licensed(); err != nil {
		return "", err
	}
	if a.PickOpenFile == nil {
		return "", errors.New("no file dialog")
	}
	dir := a.abs(filepath.Dir(a.paths.Store))
	if current != "" {
		dir = filepath.Dir(a.abs(current))
	}
	return a.PickOpenFile(title, dir, "csv")
}

// UtilityCompare compares a utility's CSV export and OPERA Cloud with its V5 report (phase 16f
// for the ledgers, 20e for room status and OO/OS; `utility compare`; read-only, never posts).
func (a *App) UtilityCompare(kind, csv, report string) (Result, error) {
	if err := a.licensed(); err != nil {
		return Result{}, err
	}
	if report == "" {
		return Result{}, errors.New("choose the V5 report (PDF) first")
	}
	return a.command(context.Background(), nil, "utility", "compare", kind, a.abs(csv), a.abs(report))
}

// OpenReport opens a file dialog for the V5 report of a utility: the Room Status report as
// delimited data (.txt) for room status and OO/OS (phase 20e), the printed PDF for the ledgers.
func (a *App) OpenReport(kind, title, current, csv string) (string, error) {
	if err := a.licensed(); err != nil {
		return "", err
	}
	ext := "pdf"
	if kind == "room-status" || kind == "ooo-oos" {
		ext = "txt"
	}
	return a.openReport(title, current, csv, ext)
}

func (a *App) openReport(title, current, csv, ext string) (string, error) {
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
	return a.PickOpenFile(title, dir, ext)
}

// UtilityReport is the V5 report last chosen for a ledger (remembered between starts).
func (a *App) UtilityReport(kind string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.reportFiles[kind]
}

// SetUtilityReport remembers the V5 report of a ledger.
func (a *App) SetUtilityReport(kind, path string) error {
	if err := a.licensed(); err != nil {
		return err
	}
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
	if err := a.licensed(); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.utilityFiles == nil {
		a.utilityFiles = map[string]string{}
	}
	a.utilityFiles[kind] = path
	return a.saveState()
}
