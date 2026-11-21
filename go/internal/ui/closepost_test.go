package ui

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"oxi2ohip/internal/orchestrator"
)

// TestCloseDuringPostStops: acceptance check of phase 32b. Closing the window during a post is
// held and asked about; "Stop after the current records, then close" stops the post, the run
// ends with its summary, and the app quits only once the page has sorted the files
// (PostFinished). Without a post the window closes at once.
func TestCloseDuringPostStops(t *testing.T) {
	a, _, _, setPost := stepFiveApp(t)
	var mu sync.Mutex
	var events []string
	a.Emit = func(ev string, _ any) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	}
	quit := make(chan struct{}, 2)
	// Wails' Quit runs OnBeforeClose first: it must let the app's own quit through.
	a.Quit = func() {
		if BeforeClose(a) {
			t.Error("the app's own quit was held")
		}
		quit <- struct{}{}
	}
	if BeforeClose(a) {
		t.Fatal("no post: the close was held")
	}

	started := make(chan struct{})
	setPost(func(ctx context.Context, args []string) string {
		c := orchestrator.ControlFrom(ctx)
		close(started)
		for !c.Stopped() {
			time.Sleep(5 * time.Millisecond)
		}
		return `{"mode":"post","stopped":true,"profiles":{"created":1},"notSent":{"profiles":3}}`
	})
	done := make(chan Result)
	go func() {
		r, err := a.PostRecords("in", PostChoice{}, 4, "HRSSG")
		if err != nil {
			t.Error(err)
		}
		done <- r
	}()
	<-started
	if !BeforeClose(a) {
		t.Fatal("the close was not held during the post")
	}
	mu.Lock()
	asked := len(events) > 0 && events[len(events)-1] == "close-requested"
	mu.Unlock()
	if !asked {
		t.Fatalf("the page was not asked: %v", events)
	}
	a.CloseAfterPost()
	r := <-done // the stop ended the run with its summary
	if string(r.Output) == "" || !strings.Contains(string(r.Output), `"stopped":true`) {
		t.Fatalf("result %s", r.Output)
	}
	if !BeforeClose(a) {
		t.Error("a second close while closing was not held")
	}
	select {
	case <-quit:
		t.Fatal("quit before the page sorted the files")
	case <-time.After(100 * time.Millisecond):
	}
	a.PostFinished()
	select {
	case <-quit:
	case <-time.After(2 * time.Second):
		t.Fatal("no quit after PostFinished")
	}
}

// TestCloseAfterPostPageSilent: a page that never says it finished does not keep the app open.
func TestCloseAfterPostPageSilent(t *testing.T) {
	old := closeWait
	closeWait = 50 * time.Millisecond
	defer func() { closeWait = old }()
	a, _, _, _ := stepFiveApp(t)
	quit := make(chan struct{}, 1)
	a.Quit = func() { quit <- struct{}{} }
	r := a.startRound(orchestrator.NewControl())
	a.CloseAfterPost()
	r.end()
	select {
	case <-quit:
	case <-time.After(2 * time.Second):
		t.Fatal("no quit without PostFinished")
	}
}
