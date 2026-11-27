package ui

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"oxi2ohip/internal/csvin"
	"oxi2ohip/internal/update"
	"oxi2ohip/internal/utility"
)

// UpdateAction is one tab of Update OPERA Cloud (phase 22c).
type UpdateAction struct {
	Name    string   `json:"name"`
	Title   string   `json:"title"`
	File    bool     `json:"file"`    // the action reads a CSV file
	Columns []string `json:"columns"` // its columns
	// Group and Template: an Update missing data field (phase 24b; Profile, Reservation, Block),
	// shown on its own screen, not as a tab of Update OPERA Cloud.
	Group    string          `json:"group"`
	Template []update.Column `json:"template"`
	// Screen: an action shown on an app screen of its own (phase 41a: "reservation", the
	// Reservation utilities), not as a tab of Update OPERA Cloud.
	Screen string `json:"screen"`
}

// UpdateActions lists the Update OPERA Cloud actions in tab order.
func (a *App) UpdateActions() []UpdateAction {
	var out []UpdateAction
	for _, u := range update.List() {
		in := u.Input()
		ua := UpdateAction{Name: u.Name(), Title: u.Title(), File: in.File, Columns: in.Columns}
		if t, ok := u.(update.Templated); ok {
			ua.Group, ua.Template = t.Group(), t.Template()
		}
		if sc, ok := u.(update.Screened); ok {
			ua.Screen = sc.Screen()
		}
		out = append(out, ua)
	}
	return out
}

// updateArgs are the command's action and file arguments; file is empty for an action reading
// the job store.
func (a *App) updateArgs(action, file string) ([]string, string, error) {
	u, ok := update.Lookup(action)
	if !ok {
		return nil, "", errors.New("unknown update " + action)
	}
	if !u.Input().File {
		return []string{action}, "", nil
	}
	if file == "" {
		return nil, "", errors.New("choose the CSV file first")
	}
	path := a.abs(file)
	h, err := utility.FileHash(path)
	if err != nil {
		return nil, "", err
	}
	return []string{action, path}, path + "|" + h, nil
}

// UpdateCheck reads OPERA Cloud for one action (`update check`, read-only). The post opens when
// it finds something to send.
func (a *App) UpdateCheck(action, file string) (Result, error) {
	if err := a.licensed(); err != nil {
		return Result{}, err
	}
	args, key, err := a.updateArgs(action, file)
	if err != nil {
		return Result{}, err
	}
	r, err := a.command(context.Background(), nil, append([]string{"update", "check"}, args...)...)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.updateReady == nil {
		a.updateReady = map[string]string{}
	}
	delete(a.updateReady, action)
	if err == nil && r.ExitCode != 2 && hasReady(r.Output) {
		a.updateReady[action] = key
	}
	return r, err
}

// UpdateDryRun plans one action's requests into a run folder (read-only).
func (a *App) UpdateDryRun(action, file string) (Result, error) {
	if err := a.licensed(); err != nil {
		return Result{}, err
	}
	args, _, err := a.updateArgs(action, file)
	if err != nil {
		return Result{}, err
	}
	return a.command(context.Background(), nil, append([]string{"update", "post", "--dry-run"}, args...)...)
}

// UpdatePost sends one action, refused unless the hotel code is typed and the action's last
// check found something to send for the same input (a changed file closes it). A post closes it
// again: the next one needs a new check.
//
// limit > 0 sends at most that many lines (`update post --limit`, phase 24b); 0 = all.
func (a *App) UpdatePost(action, file, hotelCode string, limit int) (Result, error) {
	if err := a.licensed(); err != nil {
		return Result{}, err
	}
	if limit < 0 {
		return Result{}, errors.New("the number of lines cannot be negative")
	}
	if err := a.confirmHotel(hotelCode); err != nil {
		return Result{}, err
	}
	args, key, err := a.updateArgs(action, file)
	if err != nil {
		return Result{}, err
	}
	// The job store's problems close this post as they close the main one (phase 32n); the
	// check stays valid, so the post opens again once the store is put right.
	if err := a.storeRefusal(); err != nil {
		return Result{}, err
	}
	a.mu.Lock()
	want, ok := a.updateReady[action]
	delete(a.updateReady, action)
	a.mu.Unlock()
	if !ok || want != key {
		return Result{}, errors.New("post refused: check first (the last check found nothing to send, or the file changed since)")
	}
	cmd := append([]string{"update", "post"}, a.storeArgs()...)
	if limit > 0 {
		cmd = append(cmd, "--limit", strconv.Itoa(limit))
	}
	r, err := a.command(context.Background(), []string{"--verbose"}, append(cmd, args...)...)
	a.notePostRefusal(r) // a store refused at the post's start: Step 5 offers the way out
	return r, err
}

// templated returns the field action of a name (Update missing data, phase 24b).
func templated(action string) (update.Templated, update.Input, error) {
	u, ok := update.Lookup(action)
	if !ok {
		return nil, update.Input{}, errors.New("unknown update " + action)
	}
	t, ok := u.(update.Templated)
	if !ok {
		return nil, update.Input{}, errors.New(action + " has no CSV template")
	}
	return t, u.Input(), nil
}

// UpdateTemplate writes the CSV template of a field to path: the header and one example line
// (as `update template`). It returns the path written (.csv added when missing).
func (a *App) UpdateTemplate(action, path string) (string, error) {
	if err := a.licensed(); err != nil {
		return "", err
	}
	t, _, err := templated(action)
	if err != nil {
		return "", err
	}
	var head, example []string
	for _, c := range t.Template() {
		head, example = append(head, c.Name), append(example, c.Example)
	}
	return writeCSV(path, [][]string{head, example})
}

// NotSentLine is one line of the CSV that was not sent, and why.
type NotSentLine struct {
	Line   int    `json:"line"`
	Reason string `json:"reason"`
}

// UpdateSaveNotSent writes the lines not sent to path, so they can be fixed and checked again:
// the template's columns, read from the user's CSV (its own headers and aliases), then REASON.
// It returns the path written.
func (a *App) UpdateSaveNotSent(action, file, path string, lines []NotSentLine) (string, error) {
	if err := a.licensed(); err != nil {
		return "", err
	}
	t, in, err := templated(action)
	if err != nil {
		return "", err
	}
	if file == "" {
		return "", errors.New("choose the CSV file first")
	}
	rows, err := csvin.LoadAliased(a.abs(file), in.RequiredColumns(), in.Aliases)
	if err != nil {
		return "", err
	}
	byLine := map[int]csvin.Row{}
	for _, r := range rows {
		byLine[r.Line] = r
	}
	var head []string
	for _, c := range t.Template() {
		head = append(head, c.Name)
	}
	out := [][]string{append(head, "REASON")}
	for _, l := range lines {
		r, ok := byLine[l.Line]
		if !ok {
			return "", fmt.Errorf("line %d is not in %s: check the file again", l.Line, filepath.Base(file))
		}
		var rec []string
		for _, c := range head {
			rec = append(rec, r.Get(c))
		}
		out = append(out, append(rec, l.Reason))
	}
	return writeCSV(path, out)
}

// writeCSV writes records to path (.csv added when missing) and returns the path written.
func writeCSV(path string, records [][]string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("no file chosen")
	}
	if !strings.EqualFold(filepath.Ext(path), ".csv") {
		path += ".csv"
	}
	var b strings.Builder
	w := csv.NewWriter(&b)
	if err := w.WriteAll(records); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return "", fmt.Errorf("save %s: %w", filepath.Base(path), err)
	}
	return path, nil
}
