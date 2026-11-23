package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"oxi2ohip/internal/utility"
)

// Phase 20e: the waiting lines of a ledger (its reservation or AR account not in OPERA Cloud yet)
// are remembered per hotel, checked again later and posted only once the check finds them Ready.
// The CLI refuses a chosen line that is not Ready too (`--lines`, exit 2), so this is a second lock.

// WaitingLine is one CSV line a check or post left Waiting.
type WaitingLine struct {
	Key  string `json:"key"`
	Line int    `json:"line"`
}

// waitingFile is the Waiting lines of one CSV file (saved in the hotel's state).
type waitingFile struct {
	File  string        `json:"file"`
	Lines []WaitingLine `json:"lines"`
}

// recheckGate is the last "check the waiting lines again" of a kind: the file content it saw and
// the lines it found Ready. Any later check or post of the kind clears it.
type recheckGate struct {
	file  string // "<path>|<hash>"
	ready map[int]bool
}

// LineStatus is a line's status now.
type LineStatus struct {
	Key     string `json:"key"`
	Line    int    `json:"line"`
	Problem string `json:"problem,omitempty"`
	Status  string `json:"status"`
}

// Recheck is what checking the waiting lines again found.
type Recheck struct {
	NowReady     []LineStatus `json:"nowReady"`     // waiting before, Ready now: may be posted
	Other        []LineStatus `json:"other"`        // waiting before, now something else (Done, Error, Ignore) or gone
	Result       Result       `json:"result"`       // the whole check, for the result table
	StillWaiting []LineStatus `json:"stillWaiting"` // still waiting: never posted
}

// checkRow is the part of a utility check row this file needs.
type checkRow struct {
	Key     string `json:"key"`
	Line    int    `json:"line"`
	Problem string `json:"problem"`
	Status  string `json:"status"`
}

// rowsOf reads the rows of a check (a list) or of a post (`{"rows": [...]}`).
func rowsOf(out json.RawMessage) ([]checkRow, bool) {
	var rows []checkRow
	if json.Unmarshal(out, &rows) == nil {
		return rows, true
	}
	var run struct {
		Rows []checkRow `json:"rows"`
	}
	if json.Unmarshal(out, &run) == nil && run.Rows != nil {
		return run.Rows, true
	}
	return nil, false
}

// rememberWaiting saves the Waiting lines of a ledger check or post of path; the caller holds
// a.mu. An output that is not a row list (a check that stopped) leaves the saved lines as they are.
func (a *App) rememberWaiting(kind, path string, out json.RawMessage) {
	if !ledgerKinds[kind] {
		return
	}
	delete(a.recheck, kind)
	rows, ok := rowsOf(out)
	if !ok {
		return
	}
	var lines []WaitingLine
	for _, r := range rows {
		if r.Status == utility.Waiting {
			lines = append(lines, WaitingLine{Key: r.Key, Line: r.Line})
		}
	}
	if a.utilityWaiting == nil {
		a.utilityWaiting = map[string]waitingFile{}
	}
	if len(lines) == 0 {
		delete(a.utilityWaiting, kind)
		return
	}
	a.utilityWaiting[kind] = waitingFile{File: path, Lines: lines}
}

// UtilityWaiting is the Waiting lines remembered for a ledger's CSV file (none for another file).
func (a *App) UtilityWaiting(kind, csv string) []WaitingLine {
	path := a.abs(csv)
	a.mu.Lock()
	defer a.mu.Unlock()
	w, ok := a.utilityWaiting[kind]
	if !ok || w.File != path {
		return []WaitingLine{}
	}
	return append([]WaitingLine{}, w.Lines...)
}

// UtilityRecheckWaiting checks the CSV file again (read-only, as Check) and sorts the lines that
// were waiting: Ready now (a line counts only when its number and key are the same, so an edited
// file never carries a line over), still waiting, or something else. Only the Ready ones may then
// be posted with UtilityPostWaiting, while the file stays unchanged.
func (a *App) UtilityRecheckWaiting(kind, csv string) (Recheck, error) {
	if err := a.licensed(); err != nil {
		return Recheck{}, err
	}
	if !ledgerKinds[kind] {
		return Recheck{}, errors.New("only the ledgers have waiting lines")
	}
	before := a.UtilityWaiting(kind, csv)
	if len(before) == 0 {
		return Recheck{}, errors.New("no waiting lines for this file: check it first")
	}
	r, err := a.UtilityCheck(kind, csv)
	if err != nil {
		return Recheck{}, err
	}
	out := Recheck{Result: r, NowReady: []LineStatus{}, StillWaiting: []LineStatus{}, Other: []LineStatus{}}
	rows, ok := rowsOf(r.Output)
	if !ok {
		return out, fmt.Errorf("the check stopped: %s", strings.Join(r.Log, "; "))
	}
	now := map[int]checkRow{}
	for _, row := range rows {
		now[row.Line] = row
	}
	ready := map[int]bool{}
	for _, w := range before {
		row, found := now[w.Line]
		switch {
		case !found || row.Key != w.Key:
			out.Other = append(out.Other, LineStatus{Key: w.Key, Line: w.Line, Status: "Gone", Problem: "the line is no longer in the file as it was"})
		case row.Status == utility.Ready:
			ready[w.Line] = true
			out.NowReady = append(out.NowReady, LineStatus{Key: row.Key, Line: row.Line, Status: row.Status})
		case row.Status == utility.Waiting:
			out.StillWaiting = append(out.StillWaiting, LineStatus{Key: row.Key, Line: row.Line, Status: row.Status, Problem: row.Problem})
		default:
			out.Other = append(out.Other, LineStatus{Key: row.Key, Line: row.Line, Status: row.Status, Problem: row.Problem})
		}
	}
	path := a.abs(csv)
	if h, err := utility.FileHash(path); err == nil && len(ready) > 0 {
		a.mu.Lock()
		if a.recheck == nil {
			a.recheck = map[string]recheckGate{}
		}
		a.recheck[kind] = recheckGate{file: path + "|" + h, ready: ready}
		a.mu.Unlock()
	}
	return out, nil
}

// confirmHotel refuses a post from the new layout unless the user typed the selected hotel's ID
// (as Step 5, user 2026-11-08).
func (a *App) confirmHotel(hotelCode string) error {
	a.mu.Lock()
	h := a.hotel
	a.mu.Unlock()
	if h == nil {
		return errors.New("post refused: select a hotel first")
	}
	if !strings.EqualFold(strings.TrimSpace(hotelCode), h.HotelID) {
		return errors.New("post refused: type the hotel code " + h.HotelID + " to confirm")
	}
	return nil
}

// UtilityPostConfirmed is utilityPost with the hotel code typed to confirm.
func (a *App) UtilityPostConfirmed(kind, csv string, lines []int, hotelCode string) (Result, error) {
	if err := a.licensed(); err != nil {
		return Result{}, err
	}
	if err := a.confirmHotel(hotelCode); err != nil {
		return Result{}, err
	}
	return a.utilityPost(kind, csv, lines)
}

// UtilityPostWaiting posts the lines the last recheck of this file found Ready again; refused
// for any other line, after another check or post, when the file changed since, or without the
// hotel code typed to confirm.
func (a *App) UtilityPostWaiting(kind, csv string, lines []int, hotelCode string) (Result, error) {
	if err := a.licensed(); err != nil {
		return Result{}, err
	}
	if err := a.confirmHotel(hotelCode); err != nil {
		return Result{}, err
	}
	if len(lines) == 0 {
		return Result{}, errors.New("no line chosen")
	}
	path := a.abs(csv)
	h, err := utility.FileHash(path)
	if err != nil {
		return Result{}, err
	}
	a.mu.Lock()
	g, ok := a.recheck[kind]
	a.mu.Unlock()
	if !ok || g.file != path+"|"+h {
		return Result{}, errors.New("post refused: check the waiting lines again first (the file changed, or another check or post ran since)")
	}
	for _, n := range lines {
		if !g.ready[n] {
			return Result{}, fmt.Errorf("post refused: line %d is not ready (still waiting, or not one of the waiting lines)", n)
		}
	}
	return a.utilityPost(kind, csv, lines)
}

// UtilityCard is one utility on the Post migration overview.
type UtilityCard struct {
	File     string   `json:"file"`
	Kind     string   `json:"kind"`
	Last     *LastRun `json:"last,omitempty"`    // newest check-and-post run of the kind
	Compare  *LastRun `json:"compare,omitempty"` // newest compare with the V5 report (ledgers)
	PostOpen bool     `json:"postOpen"`
	Report   string   `json:"report,omitempty"`
	Waiting  int      `json:"waiting"`
}

// LastRun is a run folder's summary: when, which mode, the counts per status.
type LastRun struct {
	Mode    string         `json:"mode"`
	Run     string         `json:"run"`
	Summary map[string]int `json:"summary"`
}

// utilityKinds in the order of the overview (as the old Utilities menu).
var utilityKinds = []string{"guest-ledger", "deposit-ledger", "ar-ledger", "ooo-oos", "room-status"}

// UtilityOverview lists the five utilities with their file, post gate, waiting lines and newest
// runs (read from the hotel's run folders; no cloud call).
func (a *App) UtilityOverview() []UtilityCard {
	a.mu.Lock()
	runs := a.abs(filepath.Dir(a.paths.Store))
	a.mu.Unlock()
	last, cmp := newestRuns(runs)
	storeOK := a.storeRefusal() == nil // read once for the five cards
	cards := make([]UtilityCard, 0, len(utilityKinds))
	for _, k := range utilityKinds {
		c := UtilityCard{Kind: k, File: a.UtilityFile(k), Report: a.UtilityReport(k), Last: last[k], Compare: cmp[k]}
		if c.File != "" {
			c.PostOpen = storeOK && a.utilityFileReady(k, c.File)
			c.Waiting = len(a.UtilityWaiting(k, c.File))
		}
		cards = append(cards, c)
	}
	return cards
}

// newestRuns reads <runs>/*/summary.json and compare.json and keeps, per utility kind, the
// newest run (run folders are named yyyyMMdd-HHmmss, so the name sorts by time). The main
// post's summary.json has no utility kind and is skipped.
func newestRuns(runs string) (last, cmp map[string]*LastRun) {
	last, cmp = map[string]*LastRun{}, map[string]*LastRun{}
	dirs, _ := os.ReadDir(runs)
	sort.Slice(dirs, func(i, j int) bool { return dirs[i].Name() > dirs[j].Name() })
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		for file, into := range map[string]map[string]*LastRun{"summary.json": last, "compare.json": cmp} {
			raw, err := os.ReadFile(filepath.Join(runs, d.Name(), file))
			if err != nil {
				continue
			}
			var s struct {
				Kind    string         `json:"kind"`
				Mode    string         `json:"mode"`
				Summary map[string]int `json:"summary"`
			}
			if json.Unmarshal(raw, &s) != nil || !slices.Contains(utilityKinds, s.Kind) || into[s.Kind] != nil {
				continue
			}
			if file == "compare.json" {
				s.Mode = "compare"
			}
			into[s.Kind] = &LastRun{Mode: s.Mode, Run: d.Name(), Summary: s.Summary}
		}
	}
	return last, cmp
}
