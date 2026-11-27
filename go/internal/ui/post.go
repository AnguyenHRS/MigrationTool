package ui

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"oxi2ohip/internal/cli"
	"oxi2ohip/internal/orchestrator"
)

// Step 5 Post of the new layout (phase 20d): "Post X records" after typing the hotel code,
// progress from the post's own events, pause and "stop after the current record", and the
// last post's results. The live post itself is the same `post` command as the old Post
// screen, behind the same gate (Check and Review of this folder, unchanged since).

// postCtl is the control of the post running now (nil when none); guarded by a.mu.
type postCtl struct{ ctrl *orchestrator.Control }

// PostRecords posts at most limit records (files, in plan order) of folder: `post --limit`.
// hotelCode must be the selected hotel's ID, typed by the user to confirm. The progress goes
// to the page as "post-batch" events (PostBatch: the finished records per kind and outcome and
// the last log lines), at most one every 200 ms, the last one sent before this returns. The
// result holds no log lines (phase 32a), except the reason when the post could not run.
func (a *App) PostRecords(folder string, choice PostChoice, limit int, hotelCode string) (Result, error) {
	if err := a.licensed(); err != nil {
		return Result{}, err
	}
	defer timed("PostRecords")()
	a.mu.Lock()
	h := a.hotel
	a.mu.Unlock()
	if h == nil {
		return Result{}, errors.New("live post refused: select a hotel first")
	}
	if !strings.EqualFold(strings.TrimSpace(hotelCode), h.HotelID) {
		return Result{}, errors.New("live post refused: type the hotel code " + h.HotelID + " to confirm")
	}
	if limit < 1 {
		return Result{}, errors.New("live post refused: the number of records must be at least 1")
	}
	batch := newEventBatcher(func(b PostBatch) { a.Emit("post-batch", b) })
	ctrl := orchestrator.NewControl()
	ctrl.Event = batch.event
	// An outage pause (phase 32f) shows its reason on Step 5, which waits for Resume or Stop: the
	// app does not try OPERA Cloud again by itself (user, 2026-11-22).
	ctrl.OnPause = batch.paused
	ctrl.OnFiles = batch.filesTotal
	ctrl.OnStage, ctrl.OnItem, ctrl.OnFolders = batch.stageStart, batch.item, batch.folders
	ctrl.Manual = true
	a.mu.Lock()
	if a.post != nil || a.busy {
		a.mu.Unlock()
		return Result{}, errors.New("another task is running")
	}
	a.post = &postCtl{ctrl: ctrl}
	a.mu.Unlock()
	// Closing the window, shutting down or sleeping during the post (phase 32b): the close is
	// held and asked about (closepost.go), the PC stays awake and a shutdown waits for the
	// records under way (keepawake_windows.go).
	round := a.startRound(ctrl)
	awake := keepAwake(ctrl.Stop)
	defer func() {
		awake()
		a.mu.Lock()
		a.post = nil
		a.mu.Unlock()
		round.end()
	}()
	ctx := context.WithValue(orchestrator.WithControl(context.Background(), ctrl), logSinkKey{}, batch.line)
	batch.start(batchEvery)
	r, err := a.livePost(ctx, folder, choice, []string{"--limit", strconv.Itoa(limit)})
	batch.close()
	if err == nil {
		a.notePost(folder, r)
	}
	r.Log = failureLine(r)
	return r, err
}

// failureLine is the log a post's result keeps: none, or the reason when the post could not
// run (exit 2), which the page shows. Thousands of lines of a large post are not sent again.
func failureLine(r Result) []string {
	if r.ExitCode != cli.ExitError {
		return []string{}
	}
	for i := len(r.Log) - 1; i >= 0; i-- {
		if l := r.Log[i]; strings.TrimSpace(l) != "" && !strings.HasPrefix(l, "warning:") {
			return []string{l}
		}
	}
	return []string{}
}

// PausePost holds the records not started yet; the ones running finish (their requests are
// never cut off). ResumePost goes on. Both do nothing when no post runs.
func (a *App) PausePost() { a.withPost(func(c *orchestrator.Control) { c.Pause() }) }

func (a *App) ResumePost() { a.withPost(func(c *orchestrator.Control) { c.Resume() }) }

// StopPost: "Stop after the current record". Nothing new starts, the running records finish
// with their own extra steps, the post-phases wait for the next run; the run ends normally
// with its summary and report.
func (a *App) StopPost() { a.withPost(func(c *orchestrator.Control) { c.Stop() }) }

func (a *App) withPost(f func(*orchestrator.Control)) {
	a.mu.Lock()
	p := a.post
	a.mu.Unlock()
	if p != nil {
		f(p.ctrl)
	}
}

// PostState is what Step 5 shows before and after a post of a folder.
type PostState struct {
	// DryRun is the summary of the folder's last clean dry run (the progress totals); nil when
	// there is none or its run folder is gone.
	DryRun map[string]any `json:"dryRun,omitempty"`
	// LastPost is the summary of the folder's last post from Step 5; nil when none.
	LastPost map[string]any `json:"lastPost,omitempty"`
	// Done: the last post left nothing failed, invalid, waiting, unfinished or not sent (the
	// Post step's tick).
	Done bool `json:"done"`
	// PostAfterDry: the last post is newer than the last dry run, so what is left to post is the
	// post's own count (waiting, unfinished, not sent), not the dry run's total.
	PostAfterDry bool `json:"postAfterDry"`
	// DryChoice: the post options the last dry run was made with (phase 20x); nil when there is
	// none, or it was made before 20x.
	DryChoice *PostChoice `json:"dryChoice,omitempty"`
	// Unsorted: files of the folder the last post gave a subfolder and that are still in it, the
	// post not marked sorted (the app closed, or the move failed): Step 5 offers Sort files
	// (decisions.md 2026-11-24).
	Unsorted int `json:"unsorted"`
}

// PostState reads the folder's last dry run and last post summaries from their run folders.
func (a *App) PostState(folder string) PostState {
	defer timed("PostState")()
	a.mu.Lock()
	dry, post := a.dryOut[a.abs(folder)], a.lastPost[a.abs(folder)]
	choice, chosen := a.dryChoice[a.abs(folder)]
	a.mu.Unlock()
	var s PostState
	if chosen {
		s.DryChoice = &choice
	}
	if raw := readSummary(dry); raw != nil {
		json.Unmarshal(raw, &s.DryRun)
	}
	if raw := readSummary(post); raw != nil {
		json.Unmarshal(raw, &s.LastPost)
		s.Done = postDone(raw)
		d, errD := os.Stat(filepath.Join(dry, "summary.json"))
		p, errP := os.Stat(filepath.Join(post, "summary.json"))
		// An interrupted post (phase 32d) has no counts of what is left: the dry run's total is.
		s.PostAfterDry = errD == nil && errP == nil && p.ModTime().After(d.ModTime()) && s.LastPost["interrupted"] != true
		s.Unsorted = unsortedFiles(a.abs(folder), post)
	}
	return s
}

func readSummary(runFolder string) json.RawMessage {
	if runFolder == "" {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(runFolder, "summary.json"))
	if err != nil || !json.Valid(b) {
		return nil
	}
	return b
}

// postDone: no count of the summary that means "not finished" is above 0 and nothing was kept
// back by the limit or a stop. It reads every per-kind object, so a kind added later counts too.
func postDone(raw json.RawMessage) bool {
	var s map[string]json.RawMessage
	if json.Unmarshal(raw, &s) != nil {
		return false
	}
	if len(s["notSent"]) > 0 && string(s["notSent"]) != "null" {
		return false
	}
	if string(s["stopped"]) == "true" || string(s["interrupted"]) == "true" {
		return false
	}
	var p struct{ Errors int }
	if json.Unmarshal(s["problems"], &p) == nil && p.Errors > 0 {
		return false
	}
	for key, v := range s {
		if key == "problems" || key == "notSent" {
			continue
		}
		var counts map[string]json.RawMessage
		if json.Unmarshal(v, &counts) != nil {
			continue // not a per-kind object
		}
		for _, bad := range []string{"failed", "invalid", "waiting", "unfinished"} {
			if n, err := strconv.Atoi(string(counts[bad])); err == nil && n > 0 {
				return false
			}
		}
	}
	return true
}

// notePost remembers the run folder of a post of folder (saved with the hotel), for the
// results screen and the step bar after a restart.
func (a *App) notePost(folder string, r Result) {
	var out struct{ Out string }
	if json.Unmarshal(r.Output, &out) != nil || out.Out == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.lastPost[a.abs(folder)] = out.Out
	a.saveState()
}

// OpenRunFolder shows a run folder (summary, problems, files, report.csv, requests) in the file
// explorer. Only folders inside the hotel's runs folder are opened.
func (a *App) OpenRunFolder(runFolder string) error {
	if err := a.licensed(); err != nil {
		return err
	}
	a.mu.Lock()
	runs := a.runsDir()
	a.mu.Unlock()
	dir := filepath.Clean(a.abs(runFolder))
	rel, err := filepath.Rel(runs, dir)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || !dirExists(dir) {
		return errors.New("not a run folder of this hotel: " + runFolder)
	}
	return exec.Command("explorer", dir).Start()
}
