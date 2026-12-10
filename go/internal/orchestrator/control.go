package orchestrator

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
)

// Control lets the desktop app pause or stop a live post (phase 20d). It is checked only
// before a record is handed to a worker and before a record's first write, never in the
// middle of one: a request already sent always gets its answer, its outcome is stored and the
// record's own extra steps (AR account, routing, fixed charges...) run to the end.
type Control struct {
	mu      sync.Mutex
	paused  bool
	stopped bool
	wake    chan struct{} // closed and replaced on every change, to wake the waiters
	// Event receives one line per finished record (kind, V5 ID, file, outcome); nil: none.
	// Records kept back by the limit or a stop send none (the summary's notSent counts them).
	// Called from the workers, so it must be safe for concurrent use.
	Event func(Event)
	// live counts the live posts running with this control (Post), so the CLI's first Ctrl+C
	// knows whether a graceful stop means anything (phase 32b).
	live atomic.Int32
	// reason is why the outage breaker paused the post ("" for a pause by the user or none).
	reason string
	// OnPause hears the breaker's pause reason, and "" when that pause ends (Resume); nil: none.
	// Set before the post starts (the app's progress batcher, phase 32f).
	OnPause func(reason string)
	// Manual: someone watches the post and decides after an outage pause (the app); the CLI tries
	// OPERA Cloud again by itself only when this is false (user, 2026-11-22).
	Manual bool
	// OnFiles hears, once at the start of a post, how many files it takes (phase 39c); nil: none.
	OnFiles func(total int)
	// Phase 41b (user, 2026-11-27): the progress screen counts files by the folder they go to.
	// OnStage hears each stage of the post as it starts, with the items it takes (0: not known,
	// the steps after the reservations); OnItem hears every item of a stage that finished, the
	// ones kept back by a limit or a stop and the profiles inside reservation files included, so
	// the stage's count always moves; OnFolders hears, once at the end, the exact folder of every
	// file processed (the same as files.json and the sort). Called from the workers; nil: none.
	OnStage   func(stage string, total int)
	OnItem    func(Item)
	OnFolders func(folders map[string]string)
}

// Item is one finished item of a post stage, for the progress screen (phase 41b). Never a body.
type Item struct {
	Kind string // profile, package, rate, block, reservation, cancel, stay
	// File is set for a file's own record (Also, its older versions, is no longer set: they go to
	// Ignore at the end, phases 59a, 59i); Folder is where that
	// record alone sends the file so far (Success, Failed or Pending, see FolderGroup). The steps
	// after the reservations can still move it: OnFolders has the last word.
	File   string
	Also   []string
	Folder string
	// Embedded: a profile inside a reservation or block file. Not the file's record: only a
	// failed or waiting one sends the file to Pending (Folder), never to Success.
	Embedded bool
}

// Event is one finished record of a live post, for the progress screen. Never a body.
type Event struct {
	Kind    string `json:"kind"` // profile, package, rate, block, reservation, cancel, stay
	Outcome string `json:"outcome"`
	File    string `json:"file"`
	SrcID   string `json:"srcId"`
	// Also: the files of the record's older versions, sorted with it (phase 39c: the progress
	// counts files).
	Also []string `json:"also,omitempty"`
}

// NewControl returns a running (not paused, not stopped) control.
func NewControl() *Control { return &Control{wake: make(chan struct{})} }

func (c *Control) change(f func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	f()
	close(c.wake)
	c.wake = make(chan struct{})
}

// Pause holds every record not started yet; the ones running finish.
func (c *Control) Pause() { c.change(func() { c.paused = true }) }

// Resume lets a paused post go on (an outage pause too: the held calls are sent).
func (c *Control) Resume() {
	had := false
	c.change(func() { c.paused, had, c.reason = false, c.reason != "", "" })
	if had && c.OnPause != nil {
		c.OnPause("")
	}
}

// PauseFor pauses the post because OPERA Cloud does not answer (the outage breaker, phase 32f);
// reason is shown until Resume. A stopped post stays stopped.
func (c *Control) PauseFor(reason string) {
	if c == nil {
		return
	}
	c.change(func() { c.paused, c.reason = true, reason })
	if c.OnPause != nil {
		c.OnPause(reason)
	}
}

// Reason is the outage pause's reason ("" when the post is not paused by the breaker).
func (c *Control) Reason() string {
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.paused {
		return ""
	}
	return c.reason
}

// WaitHeld blocks a call held by the breaker while the post is paused; nil when the post goes
// on, an error when it was stopped or ctx ended (the call is then not sent).
func (c *Control) WaitHeld(ctx context.Context) error {
	if c == nil {
		return nil
	}
	c.wait(ctx)
	if c.Stopped() {
		return errors.New("post stopped")
	}
	return ctx.Err()
}

// Stop: no record starts any more (also when paused); the ones running finish, the rest are
// not sent and the post-phases wait for the next run. The run still ends with its summary.
func (c *Control) Stop() { c.change(func() { c.stopped = true }) }

// Live reports whether a live post is running with this control (a nil control: never).
func (c *Control) Live() bool { return c != nil && c.live.Load() > 0 }

// Posting marks a live post as running with this control until the returned func is called
// (Post does it; exported for the CLI's signal tests).
func (c *Control) Posting() func() {
	if c == nil {
		return func() {}
	}
	c.live.Add(1)
	return func() { c.live.Add(-1) }
}

// Paused and Stopped report the state (a nil control is never either).
func (c *Control) Paused() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.paused
}

func (c *Control) Stopped() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stopped
}

// wait blocks while the post is paused, until it is resumed or stopped or ctx ends.
func (c *Control) wait(ctx context.Context) {
	if c == nil {
		return
	}
	for {
		c.mu.Lock()
		paused, stopped, wake := c.paused, c.stopped, c.wake
		c.mu.Unlock()
		if !paused || stopped {
			return
		}
		select {
		case <-wake:
		case <-ctx.Done():
			return
		}
	}
}

type controlKey struct{}

// WithControl carries a control to the live post started with ctx (the CLI's post runs in the
// app's process, so the app reaches the orchestrator through the context).
func WithControl(ctx context.Context, c *Control) context.Context {
	return context.WithValue(ctx, controlKey{}, c)
}

// ControlFrom is the control WithControl put in ctx (nil when none).
func ControlFrom(ctx context.Context) *Control {
	c, _ := ctx.Value(controlKey{}).(*Control)
	return c
}

// recordGate decides, before a record's first write, whether it may be sent: it waits while
// paused, refuses after a stop, and with a limit (post --limit) lets at most limit files' own
// records be written. Each file counts once: its records, superseded versions and its cancel
// share the file's slot (user, 2026-11-07).
type recordGate struct {
	ctrl  *Control
	limit int
	mu    sync.Mutex
	taken map[string]bool
}

func newRecordGate(ctrl *Control, limit int) *recordGate {
	return &recordGate{ctrl: ctrl, limit: limit, taken: map[string]bool{}}
}

// take reports whether the record of file may be written now, taking the file's slot.
func (g *recordGate) take(ctx context.Context, file string) bool {
	if g == nil {
		return true
	}
	g.ctrl.wait(ctx)
	if g.ctrl.Stopped() || ctx.Err() != nil {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.taken[file] {
		return true
	}
	if g.limit > 0 && len(g.taken) >= g.limit {
		return false
	}
	g.taken[file] = true
	return true
}

// closed: nothing more will be written (stopped, or every slot used by other files). A record
// handed out now is not even read from the cloud: it is not sent.
func (g *recordGate) closed(file string) bool {
	if g == nil {
		return false
	}
	if g.ctrl.Stopped() {
		return true
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.limit > 0 && len(g.taken) >= g.limit && !g.taken[file]
}

// stopped: the user stopped the post.
func (g *recordGate) stopped() bool { return g != nil && g.ctrl.Stopped() }

// used is the number of files whose records were let through.
func (g *recordGate) used() int {
	if g == nil {
		return 0
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.taken)
}

// take and event are the PostOptions' view of the gate and the control.
func (o PostOptions) take(ctx context.Context, file string) bool { return o.gate.take(ctx, file) }

func (o PostOptions) closed(file string) bool { return o.gate.closed(file) }

// A record the limit or a stop kept back sends no event (phase 32a): a 1-record post of a
// folder of thousands sent one per file and the screen lagged; the summary's notSent counts them.
//
// The record also goes to the run's trail (phase 32d), with its problems, before the screen
// hears of it.
func (o PostOptions) event(kind, srcID, file string, r jobResult) {
	if r.profile == outNotSent {
		o.item(Item{Kind: kind}) // counted in its stage, no file: it stays in the folder
		return
	}
	// Older messages are not sent along (Also): they go to Ignore whatever this record's outcome
	// (phases 59a, 59i), and OnFolders sorts them at the end.
	o.item(Item{Kind: kind, File: file, Folder: recordFolder(r)})
	o.Trail.Record(kind, srcID, file, outcomeName(r.profile), r.problems)
	if o.gate == nil || o.gate.ctrl == nil || o.gate.ctrl.Event == nil {
		return
	}
	o.gate.ctrl.Event(Event{Kind: kind, SrcID: srcID, File: file, Outcome: outcomeName(r.profile)})
}

// embeddedEvent counts a profile inside a reservation or block file in its stage (phase 41b): the
// stage of a folder of reservation files moves while their guests are created.
func (o PostOptions) embeddedEvent(file string, r jobResult) {
	it := Item{Kind: "profile", Embedded: true}
	if r.profile != outNotSent {
		it.File = file
		if f := fileOutcome(r.profile); f == FileFailed || f == FilePending {
			it.Folder = FilePending // noteEmbedded: the file waits, never fails for its guest
		}
	}
	o.item(it)
}

func (o PostOptions) item(it Item) {
	if o.gate != nil && o.gate.ctrl != nil && o.gate.ctrl.OnItem != nil {
		o.gate.ctrl.OnItem(it)
	}
}

// stage tells the progress screen which stage starts and how many items it takes (phase 41b).
func (o PostOptions) stage(name string, total int) {
	if o.gate != nil && o.gate.ctrl != nil && o.gate.ctrl.OnStage != nil {
		o.gate.ctrl.OnStage(name, total)
	}
}

// folders gives the progress screen the files' exact outcomes at the end (phase 41b).
func (o PostOptions) folders(files map[string]string) {
	if o.gate != nil && o.gate.ctrl != nil && o.gate.ctrl.OnFolders != nil {
		o.gate.ctrl.OnFolders(files)
	}
}

// filesTotal tells the progress screen how many files the post takes (phase 39c).
func (o PostOptions) filesTotal(n int) {
	if o.gate != nil && o.gate.ctrl != nil && o.gate.ctrl.OnFiles != nil {
		o.gate.ctrl.OnFiles(n)
	}
}

// notSentResult is the result of a record the gate kept back: nothing read or sent.
func notSentResult() jobResult {
	return jobResult{profile: outNotSent, ar: outNone, routing: outNone, fixed: outNone, keywords: outNone, preferences: outNone, negotiated: outNone, commission: outNone, profileRouting: outNone}
}

// stopOnStoreFailure stops the run at the first failed store write (phase 32c): a run that
// cannot record what it sends must not send more. The returned func gives that first error.
func stopOnStoreFailure(ctx context.Context, st interface{ OnWriteError(func(error)) }) func() error {
	var mu sync.Mutex
	var first error
	ctrl := ControlFrom(ctx)
	st.OnWriteError(func(err error) {
		mu.Lock()
		if first == nil {
			first = err
		}
		mu.Unlock()
		ctrl.Stop()
	})
	return func() error {
		mu.Lock()
		defer mu.Unlock()
		return first
	}
}
