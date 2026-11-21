package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"

	"oxi2ohip/internal/cli"
	"oxi2ohip/internal/report"
	"oxi2ohip/internal/store"
)

// Open steps in the app (phase 21d): the list of `report --open` (21c) for Step 5 Post and Step 6
// Verify. It reads the job store only; it never posts and writes no run folder (the CLI does).

// OpenStepRow is one open step (report.OpenStep) with what clears it. Named fields, not the
// embedded struct: Wails generates no TypeScript for an embedded struct's fields.
type OpenStepRow struct {
	Attempt   int    `json:"attempt"`
	CloudID   string `json:"cloudId"`
	File      string `json:"file"`
	Folder    string `json:"folder"`
	Kind      string `json:"kind"`
	LastTried string `json:"lastTried"`
	NextStep  string `json:"nextStep"`
	Reason    string `json:"reason"`
	Record    string `json:"record"`
	Status    string `json:"status"`
	V5ID      string `json:"v5Id"`
	WaitingOn string `json:"waitingOn"`
}

// OpenStepsResult is the whole list; Counts per kind and status as `report --open` prints them.
type OpenStepsResult struct {
	Rows   []OpenStepRow             `json:"rows"`
	Counts map[string]map[string]int `json:"counts"`
	Open   int                       `json:"open"`
	Store  bool                      `json:"store"` // false: the hotel has no job store yet
}

// OpenSteps lists every job of the hotel's store that is not done.
func (a *App) OpenSteps() (OpenStepsResult, error) {
	if err := a.licensed(); err != nil {
		return OpenStepsResult{}, err
	}
	defer timed("OpenSteps")()
	if err := a.hotelGuard(); err != nil {
		return OpenStepsResult{}, err
	}
	a.mu.Lock()
	path := a.abs(a.paths.Store)
	a.mu.Unlock()
	steps, ok, err := openStepsIn(path, a.abs)
	if err != nil {
		return OpenStepsResult{}, err
	}
	r := OpenStepsResult{Rows: make([]OpenStepRow, len(steps)), Counts: report.OpenCounts(steps), Open: len(steps), Store: ok}
	for i, s := range steps {
		r.Rows[i] = OpenStepRow{Attempt: s.Attempt, CloudID: s.CloudID, File: s.File, Folder: s.Folder, Kind: s.Kind,
			LastTried: s.LastTried, NextStep: report.NextStep(s), Reason: s.Reason, Record: s.Record, Status: s.Status,
			V5ID: s.V5ID, WaitingOn: s.WaitingOn}
	}
	return r, nil
}

// openStepsIn reads the open steps of a store; ok is false when there is no store yet. abs
// makes a relative file path absolute (the app posts from its own folder); nil keeps it.
func openStepsIn(storePath string, abs func(string) string) (steps []report.OpenStep, ok bool, err error) {
	if _, err := os.Stat(storePath); err != nil {
		return []report.OpenStep{}, false, nil
	}
	st, err := store.OpenReadOnly(storePath)
	if err != nil {
		return nil, false, fmt.Errorf("job store: %w", err)
	}
	defer st.Close()
	jobs, err := st.Jobs(context.Background(), time.Time{}, time.Time{})
	if err != nil {
		return nil, false, fmt.Errorf("job store: %w", err)
	}
	locate := func(p string) string {
		if abs != nil && !filepath.IsAbs(filepath.FromSlash(strings.ReplaceAll(p, `\`, "/"))) {
			p = abs(p)
		}
		return cli.FileFolder(p)
	}
	return report.OpenSteps(jobs, locate), true, nil
}

// openCountsIn counts the open steps per kind and status for the Verify gate; nil when the
// hotel has no job store yet, or it cannot be read (the gate then says so, it does not guess).
func openCountsIn(storePath string) (map[string]map[string]int, error) {
	steps, ok, err := openStepsIn(storePath, nil)
	if err != nil || !ok {
		return nil, err
	}
	return report.OpenCounts(steps), nil
}

// openStepsHeader is the column order of the Excel file: the CSV's columns, then the next step.
var openStepsHeader = []string{"Kind", "Record", "V5 ID", "OPERA Cloud ID", "Status", "Waiting on", "Reason",
	"File", "Folder", "Last tried", "Attempt", "Next step"}

// SaveOpenSteps writes the rows shown (the filtered list) to an Excel workbook at path and
// returns the path written (.xlsx added when missing).
func (a *App) SaveOpenSteps(path string, rows []OpenStepRow) (string, error) {
	if err := a.licensed(); err != nil {
		return "", err
	}
	if path == "" {
		return "", errors.New("no file chosen")
	}
	if !strings.EqualFold(filepath.Ext(path), ".xlsx") {
		path += ".xlsx"
	}
	f := excelize.NewFile()
	defer f.Close()
	const sheet = "Open steps"
	if err := f.SetSheetName("Sheet1", sheet); err != nil {
		return "", err
	}
	for r, row := range append([][]string{openStepsHeader}, openStepCells(rows)...) {
		for c, v := range row {
			cell, _ := excelize.CoordinatesToCellName(c+1, r+1)
			if err := f.SetCellStr(sheet, cell, v); err != nil {
				return "", err
			}
		}
	}
	f.SetPanes(sheet, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"})
	if err := f.SaveAs(path); err != nil {
		return "", fmt.Errorf("save %s: %w", filepath.Base(path), err)
	}
	return path, nil
}

func openStepCells(rows []OpenStepRow) [][]string {
	out := make([][]string, len(rows))
	for i, s := range rows {
		out[i] = []string{s.Kind, s.Record, s.V5ID, s.CloudID, s.Status, s.WaitingOn, s.Reason, s.File, s.Folder,
			s.LastTried, strconv.Itoa(s.Attempt), s.NextStep}
	}
	return out
}
