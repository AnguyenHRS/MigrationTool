package ui

import (
	"maps"
	"sync"
	"time"

	"oxi2ohip/internal/orchestrator"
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
}

// eventBatcher gathers a post's events and log lines and sends them as PostBatch. Safe for
// concurrent use: the workers send events, the command's stderr sends lines.
type eventBatcher struct {
	mu     sync.Mutex
	counts map[string]map[string]int
	files  map[string]bool // the files processed so far (phase 39c)
	total  int
	lines  []string
	reason string
	dirty  bool
	emit   func(PostBatch)

	stop chan struct{}
	done chan struct{}
}

func newEventBatcher(emit func(PostBatch)) *eventBatcher {
	return &eventBatcher{counts: map[string]map[string]int{}, files: map[string]bool{}, lines: []string{}, emit: emit}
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
	// Every event is a file's own record (a profile inside a reservation file sends none), so
	// its file, and the older versions sorted with it, are processed.
	for _, f := range append([]string{e.File}, e.Also...) {
		if f != "" {
			b.files[f] = true
		}
	}
	b.dirty = true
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
	batch := PostBatch{Counts: make(map[string]map[string]int, len(b.counts)), Lines: append([]string{}, b.lines...), PausedReason: b.reason,
		Files: len(b.files), FilesTotal: b.total}
	for k, c := range b.counts {
		batch.Counts[k] = maps.Clone(c)
	}
	b.dirty = false
	b.mu.Unlock()
	b.emit(batch)
}
