package ui

import (
	"maps"
	"sync"
	"time"

	"oxi2ohip/internal/orchestrator"
	"oxi2ohip/internal/progress"
)

// The progress of a live post goes to the page as one "post-batch" event at most every
// batchEvery (phase 32a): one event per record and per log line made thousands of page updates
// in a large folder, and the window lagged while they were drawn.
const (
	batchEvery = 200 * time.Millisecond
	batchLines = 12 // the log lines the page shows under Details
)

// PostBatch is the progress so far of the post running: the finished records per kind and
// outcome (running totals, not the change since the last batch, so a lost event loses nothing)
// and the last log lines.
type PostBatch struct {
	Counts map[string]map[string]int `json:"counts"`
	Lines  []string                  `json:"lines"`
	// PausedReason: why the outage breaker paused the post (phase 32f); "" when it is not.
	PausedReason string `json:"pausedReason"`
	// Files: the files processed so far (their own record has a result, older versions with it);
	// FilesTotal: the files the post takes, 0 until it says (phase 39c).
	Files      int `json:"files"`
	FilesTotal int `json:"filesTotal"`
	// Phase 41b (user, 2026-11-27): the files processed so far by the folder they go to
	// (Success, Failed, Pending as orchestrator.FolderGroup folds them). While the post runs
	// each file's group comes from its own records; Final: the post's exact outcomes (files.json),
	// the numbers the sort moves into each folder.
	Folders FolderCounts `json:"folders"`
	Final   bool         `json:"final"`
	// Stage: the stage running (cards and files while the export is read, then profiles, packages, rates, blocks, reservations, steps, cancels,
	// stays; "" before the first); its items finished and the items it takes (0: not known).
	Stage      string `json:"stage"`
	StageDone  int    `json:"stageDone"`
	StageTotal int    `json:"stageTotal"`
}

// FolderCounts are files per folder group.
type FolderCounts struct {
	Failed  int `json:"failed"`
	Pending int `json:"pending"`
	Success int `json:"success"`
}

// eventBatcher gathers a post's events and log lines and sends them as PostBatch. Safe for
// concurrent use: the workers send events, the command's stderr sends lines.
type eventBatcher struct {
	mu     sync.Mutex
	counts map[string]map[string]int
	files  map[string]string // the files processed so far (phase 39c) -> their group (41b)
	embed  map[string]bool   // files whose guest profile failed or waits: Pending at least (41b)
	final  map[string]string // the post's exact outcomes, once it sent them (41b)
	total  int
	stage  string
	sDone  int
	sTotal int
	lines  []string
	reason string
	dirty  bool
	emit   func(PostBatch)

	stop chan struct{}
	done chan struct{}
}

func newEventBatcher(emit func(PostBatch)) *eventBatcher {
	return &eventBatcher{counts: map[string]map[string]int{}, files: map[string]string{}, embed: map[string]bool{}, lines: []string{}, emit: emit}
}

// start sends a batch every interval while something changed, until close.
func (b *eventBatcher) start(every time.Duration) {
	b.stop, b.done = make(chan struct{}), make(chan struct{})
	go func() {
		defer close(b.done)
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				b.flush()
			case <-b.stop:
				return
			}
		}
	}()
}

// close stops the ticker and sends what is left, so the page has the final counts before the
// post's result reaches it.
func (b *eventBatcher) close() {
	if b.stop != nil {
		close(b.stop)
		<-b.done
	}
	b.flush()
}

func (b *eventBatcher) event(e orchestrator.Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.counts[e.Kind] == nil {
		b.counts[e.Kind] = map[string]int{}
	}
	b.counts[e.Kind][e.Outcome]++
	b.dirty = true
}

// groupRank: the worst group of a file's records wins, as orchestrator's fileRank.
var groupRank = map[string]int{"": 0, orchestrator.FileSuccess: 1, orchestrator.FilePending: 2, orchestrator.FileFailed: 3}

// item counts one finished item of the stage running (Control.OnItem, phase 41b). A file's own
// record makes the file processed, with the worst group of its records; a guest profile that
// failed or waits only keeps its file out of Success.
func (b *eventBatcher) item(it orchestrator.Item) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sDone++
	b.dirty = true
	if it.File == "" {
		return
	}
	if it.Embedded {
		if it.Folder != "" {
			b.embed[it.File] = true
		}
		return
	}
	for _, f := range append([]string{it.File}, it.Also...) {
		if cur, seen := b.files[f]; !seen || groupRank[it.Folder] > groupRank[cur] {
			b.files[f] = it.Folder
		}
	}
}

// stageStart records the stage that starts (Control.OnStage).
func (b *eventBatcher) stageStart(name string, total int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stage, b.sDone, b.sTotal = name, 0, total
	b.dirty = true
}

// prepare reports the reading before the first record (progress.Cards, progress.Files) as a
// stage; once a stage of the post itself runs it changes nothing.
func (b *eventBatcher) prepare(part string, done, total int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if part != progress.Cards && part != progress.Files || b.stage != "" && b.stage != progress.Cards && b.stage != progress.Files {
		return
	}
	b.stage, b.sDone, b.sTotal = part, done, total
	b.dirty = true
}

// folders records the post's exact outcomes (Control.OnFolders): from now on the batch counts
// them, so the screen shows what the sort moves.
func (b *eventBatcher) folders(files map[string]string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.final = maps.Clone(files)
	b.dirty = true
}

// folderCounts counts the files processed by group: the exact outcomes once the post sent them,
// else the live groups.
func (b *eventBatcher) folderCounts() (FolderCounts, int) {
	var c FolderCounts
	add := func(g string) bool {
		switch g {
		case orchestrator.FileSuccess:
			c.Success++
		case orchestrator.FileFailed:
			c.Failed++
		case orchestrator.FilePending:
			c.Pending++
		default:
			return false
		}
		return true
	}
	n := 0
	if b.final != nil {
		for _, o := range b.final {
			if add(orchestrator.FolderGroup(o)) {
				n++
			}
		}
		return c, n
	}
	for f, g := range b.files {
		if g == orchestrator.FileSuccess && b.embed[f] {
			g = orchestrator.FilePending
		}
		if add(g) {
			n++
		}
	}
	return c, n
}

// filesTotal records how many files the post takes (Control.OnFiles).
func (b *eventBatcher) filesTotal(n int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.total = n
	b.dirty = true
}

func (b *eventBatcher) line(l string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lines = append(b.lines, l)
	if len(b.lines) > batchLines {
		b.lines = append([]string(nil), b.lines[len(b.lines)-batchLines:]...)
	}
	b.dirty = true
}

// paused records the outage pause's reason ("" when it ends) for the next batch.
func (b *eventBatcher) paused(reason string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reason = reason
	b.dirty = true
}

// flush sends a batch when something changed since the last one. The emit runs outside the
// lock, on copies, so a slow page never holds up the workers.
func (b *eventBatcher) flush() {
	b.mu.Lock()
	if !b.dirty {
		b.mu.Unlock()
		return
	}
	folders, files := b.folderCounts()
	batch := PostBatch{Counts: make(map[string]map[string]int, len(b.counts)), Lines: append([]string{}, b.lines...), PausedReason: b.reason,
		Files: files, FilesTotal: b.total, Folders: folders, Final: b.final != nil, Stage: b.stage, StageDone: b.sDone, StageTotal: b.sTotal}
	for k, c := range b.counts {
		batch.Counts[k] = maps.Clone(c)
	}
	b.dirty = false
	b.mu.Unlock()
	b.emit(batch)
}
