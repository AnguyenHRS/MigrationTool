// Package orchestrator plans and runs a migration over a folder of OXI files: profiles
// first, then reservations, through a bounded worker pool, with the job store as memory.
package orchestrator

import (
	"context"
	"fmt"
	"log"
	"runtime/debug"
	"sync"
	"sync/atomic"

	"oxi2ohip/internal/transform"
)

// RunPool is runPool for the other packages: the online check's block lookups (preflight)
// share the post's bound, the setting workers.
func RunPool(ctx context.Context, workers, n int, task func(ctx context.Context, i int)) {
	runPool(ctx, workers, n, task)
}

// runPool calls task(i) for i in [0, n) with at most workers calls running at once and
// waits for all of them. Each index is handled by exactly one worker. Tasks write their
// result into their own slot, so the caller's output order never depends on timing.
// A cancelled context stops handing out new indexes; a paused post (Control) holds them back
// until it is resumed or stopped.
func runPool(ctx context.Context, workers, n int, task func(ctx context.Context, i int)) {
	runPoolOnPanic(ctx, workers, n, task, nil)
}

// runJobPool is runPool over jobResult slots: a task that panics leaves its slot unfinished
// (the zero jobResult would read as "created").
func runJobPool(ctx context.Context, workers int, results []jobResult, task func(ctx context.Context, i int)) {
	runPoolOnPanic(ctx, workers, len(results), task, func(i int, _ any) { results[i] = unfinishedResult() })
}

// runPoolOnPanic is runPool with a hook for a task that panicked (phase 32b). A bug in one
// record must not close the app or the CLI mid-post and lose the run: the panic and its stack
// go to the log (oxi2ohip-ui.log in the app), the record's job stays as it was (inflight once
// its request was sent, so the next run checks it), onPanic marks its slot, and the run is
// stopped like a user Stop: the running records finish, nothing new starts, and the post ends
// with its summary. Without a control only this pool stops handing out records.
func runPoolOnPanic(ctx context.Context, workers, n int, task func(ctx context.Context, i int), onPanic func(i int, p any)) {
	ctrl := ControlFrom(ctx)
	if workers < 1 {
		workers = 1
	}
	var panicked atomic.Bool
	safe := func(i int) {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("worker panic on record %d: %v (run stopped)\n%s", i, r, debug.Stack())
				if onPanic != nil {
					onPanic(i, r)
				}
				panicked.Store(true)
				if ctrl != nil {
					ctrl.Stop()
				}
			}
		}()
		task(ctx, i)
	}
	next := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < min(workers, n); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				safe(i)
			}
		}()
	}
	for i := 0; i < n; i++ {
		ctrl.wait(ctx)
		if panicked.Load() && ctrl == nil {
			break
		}
		select {
		case next <- i:
		case <-ctx.Done():
			i = n // stop dispatching; running tasks finish
		}
	}
	close(next)
	wg.Wait()
}

// panicResult is unfinishedResult with the error reported against the record's file, so
// Step 5's problems list and the report name it.
func panicResult(entity, file, srcID string, p any) jobResult {
	r := unfinishedResult()
	r.problems = []Issue{{Entity: entity, File: file, SrcID: srcID, Severity: transform.SeverityError,
		Problem: fmt.Sprintf("internal error: %v (details in the log); the run was stopped, the next run checks this record", p)}}
	return r
}

// unfinishedResult is the slot of a record whose task panicked: not known to be done, the
// next run checks it (its job stays inflight or pending in the store).
func unfinishedResult() jobResult {
	r := notSentResult()
	r.profile = outUnfinished
	return r
}
