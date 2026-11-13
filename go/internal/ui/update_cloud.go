package ui

import (
	"context"
	"errors"

	"oxi2ohip/internal/update"
	"oxi2ohip/internal/utility"
)

// UpdateAction is one tab of Update OPERA Cloud (phase 22c).
type UpdateAction struct {
	Name    string   `json:"name"`
	Title   string   `json:"title"`
	File    bool     `json:"file"`    // the action reads a CSV file
	Columns []string `json:"columns"` // its columns
}

// UpdateActions lists the Update OPERA Cloud actions in tab order.
func (a *App) UpdateActions() []UpdateAction {
	var out []UpdateAction
	for _, u := range update.List() {
		in := u.Input()
		out = append(out, UpdateAction{Name: u.Name(), Title: u.Title(), File: in.File, Columns: in.Columns})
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
	args, _, err := a.updateArgs(action, file)
	if err != nil {
		return Result{}, err
	}
	return a.command(context.Background(), nil, append([]string{"update", "post", "--dry-run"}, args...)...)
}

// UpdatePost sends one action, refused unless the hotel code is typed and the action's last
// check found something to send for the same input (a changed file closes it). A post closes it
// again: the next one needs a new check.
func (a *App) UpdatePost(action, file, hotelCode string) (Result, error) {
	if err := a.confirmHotel(hotelCode); err != nil {
		return Result{}, err
	}
	args, key, err := a.updateArgs(action, file)
	if err != nil {
		return Result{}, err
	}
	a.mu.Lock()
	want, ok := a.updateReady[action]
	delete(a.updateReady, action)
	a.mu.Unlock()
	if !ok || want != key {
		return Result{}, errors.New("post refused: check first (the last check found nothing to send, or the file changed since)")
	}
	return a.command(context.Background(), []string{"--verbose"}, append([]string{"update", "post"}, args...)...)
}
