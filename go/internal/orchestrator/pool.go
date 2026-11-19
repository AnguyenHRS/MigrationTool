// Package orchestrator plans and runs a migration over a folder of OXI files: profiles
// first, then reservations, through a bounded worker pool, with the job store as memory.
package orchestrator

import (
	"context"
	"sync"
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
	ctrl := ControlFrom(ctx)
	if workers < 1 {
		workers = 1
	}
	next := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < min(workers, n); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				task(ctx, i)
			}
		}()
	}
	for i := 0; i < n; i++ {
		ctrl.wait(ctx)
		select {
		case next <- i:
		case <-ctx.Done():
			i = n // stop dispatching; running tasks finish
		}
	}
	close(next)
	wg.Wait()
}
