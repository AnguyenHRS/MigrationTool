package ui

import (
	stdlog "log"
	"sync"
	"time"

	"oxi2ohip/internal/orchestrator"
)

// Closing the window during a post (phase 32b). Closing used to end the process mid-post:
// records under way were left inflight and the files were not sorted. Now the close is held
// while a post runs and the page asks "Stop after the current records, then close" or "Keep
// posting". Closing then stops the post like the Stop button, waits for the run to end with
// its summary and for the page to sort the files, and quits.

// closeWait bounds the wait for the page's PostFinished after the run ended, so a page that
// failed never keeps the app open.
var closeWait = 30 * time.Second

// postRound is one Step 5 post, from PostRecords until the page has finished with its result.
type postRound struct {
	ctrl     *orchestrator.Control
	ended    chan struct{} // closed when PostRecords returns (the run ended, summary written)
	finished chan struct{} // closed by PostFinished (files sorted, problems and report read)
	endOnce  sync.Once
	finOnce  sync.Once
}

func (r *postRound) end()    { r.endOnce.Do(func() { close(r.ended) }) }
func (r *postRound) finish() { r.finOnce.Do(func() { close(r.finished) }) }

// startRound records the post starting with ctrl; PostRecords calls end when it returns.
func (a *App) startRound(ctrl *orchestrator.Control) *postRound {
	r := &postRound{ctrl: ctrl, ended: make(chan struct{}), finished: make(chan struct{})}
	a.mu.Lock()
	if old := a.round; old != nil {
		old.finish() // a page that never said it finished must not hold the next close
	}
	a.round = r
	a.mu.Unlock()
	return r
}

// BeforeClose is the window's OnBeforeClose: true keeps the window open. While a post runs it
// asks the page (event "close-requested"); while the app is already closing after a post, a
// second close is held without asking again. A function, not a method, so the page cannot call
// it (Wails binds every exported method).
func BeforeClose(a *App) bool {
	a.mu.Lock()
	quitting, closing, r := a.quitting, a.closing, a.round
	a.mu.Unlock()
	if quitting {
		return false // our own quit: Wails' Quit asks OnBeforeClose too
	}
	if closing {
		return true
	}
	if r == nil || isClosed(r.finished) {
		return false
	}
	stdlog.Printf("close asked during a post: the page asks to stop first")
	if a.Emit != nil {
		a.Emit("close-requested", nil)
	}
	return true
}

// CloseAfterPost: "Stop after the current records, then close". The post stops like the Stop
// button (the records under way finish and are stored), the run ends with its summary, the page
// sorts the files (PostFinished), then the app quits. With no post running it quits at once.
func (a *App) CloseAfterPost() {
	a.mu.Lock()
	if a.closing {
		a.mu.Unlock()
		return
	}
	a.closing = true
	r := a.round
	a.mu.Unlock()
	if r == nil {
		a.quit()
		return
	}
	stdlog.Printf("closing after the post: stopping after the current records")
	r.ctrl.Stop()
	go func() {
		<-r.ended
		select {
		case <-r.finished:
		case <-time.After(closeWait):
			stdlog.Printf("closing after the post: the page did not finish within %s, closing anyway", closeWait)
		}
		a.quit()
	}()
}

// PostFinished: the page has finished with the last post's result (files sorted, problems and
// report read). A close waiting for the post goes on now.
func (a *App) PostFinished() {
	a.mu.Lock()
	r := a.round
	a.round = nil
	a.mu.Unlock()
	if r != nil {
		r.finish()
	}
}

func (a *App) quit() {
	stdlog.Printf("closing after the post: done")
	a.mu.Lock()
	a.quitting = true
	a.mu.Unlock()
	if a.Quit != nil {
		a.Quit()
	}
}

func isClosed(c chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}
