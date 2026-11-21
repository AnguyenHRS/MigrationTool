package ui

import (
	"sync/atomic"
	"testing"
)

var procSendMessageW = user32.NewProc("SendMessageW")

// TestQueryEndSessionStops: phase 32b. While a post runs, a shutdown or sign-out
// (WM_QUERYENDSESSION) is refused and the post is stopped after the current records; once the
// post ended the guard is gone.
func TestQueryEndSessionStops(t *testing.T) {
	var stopped atomic.Bool
	g, err := startGuard(func() { stopped.Store(true) })
	if err != nil {
		t.Fatal(err)
	}
	r, _, _ := procSendMessageW.Call(g.hwnd, wmQueryEndSession, 0, 0)
	if r != 0 {
		t.Errorf("WM_QUERYENDSESSION answered %d, want 0 (shutdown held)", r)
	}
	if !stopped.Load() {
		t.Error("the post was not stopped")
	}
	g.close()
	guardsMu.Lock()
	left := len(guards)
	guardsMu.Unlock()
	if left != 0 {
		t.Errorf("%d guards left after close", left)
	}
}
