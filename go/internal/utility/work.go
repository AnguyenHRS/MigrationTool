package utility

import (
	"context"
	"sync"
	"time"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
)

// Phase 55b: the utilities check and post with the migration's workers. A check reads each
// account, reservation or room once (the duplicate guard); a post sends without reading back,
// the lines of one account, reservation or room one after another (OPERA locks the record a call
// changes), the others at once. A failed line never stops the post; only a job store error does.

// lockDelays are the pauses before a locked write is tried again (as the orchestrator and Update
// missing data: 5 s, 20 s). Tests set them to zero.
var lockDelays = []time.Duration{5 * time.Second, 20 * time.Second}

// send calls a write, again after a pause while OPERA answers that the record is locked.
func send(ctx context.Context, write func() error) error {
	return ohip.RetryLocked(ctx, lockDelays, write)
}

// forEach runs task for 0..n-1 on at most workers goroutines. A cancelled context stops handing
// out new items; running ones finish. The caller checks ctx.Err(): items may be left undone.
func forEach(ctx context.Context, workers, n int, task func(i int)) {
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
				task(i)
			}
		}()
	}
	for i := 0; i < n; i++ {
		select {
		case next <- i:
		case <-ctx.Done():
			i = n
		}
	}
	close(next)
	wg.Wait()
}

// groupBy groups the indexes by their key, groups in order of first appearance and indexes in
// their order inside a group.
func groupBy(idx []int, key func(i int) string) [][]int {
	at := map[string]int{}
	var groups [][]int
	for _, i := range idx {
		k := key(i)
		g, ok := at[k]
		if !ok {
			g = len(groups)
			at[k] = g
			groups = append(groups, nil)
		}
		groups[g] = append(groups[g], i)
	}
	return groups
}

// runGroups runs the groups on workers, the items of a group one after another. The first error
// (a job store error: a line's own failure is no error) stops handing out work and is returned;
// so is a cancelled context.
func runGroups(ctx context.Context, workers int, groups [][]int, task func(i int) error) error {
	stop, cancel := context.WithCancel(ctx)
	defer cancel()
	var once sync.Once
	var first error
	forEach(stop, workers, len(groups), func(g int) {
		for _, i := range groups[g] {
			if stop.Err() != nil {
				return
			}
			if err := task(i); err != nil {
				once.Do(func() { first = err; cancel() })
				return
			}
		}
	})
	if first != nil {
		return first
	}
	return ctx.Err()
}

// counter is a progress count shared by the workers of a check.
type counter struct {
	mu sync.Mutex
	n  int
}

// add counts one and calls log with the new count, one log line at a time.
func (c *counter) add(log func(n int)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n++
	log(c.n)
}

// readError makes a line an error when the check could not read its record in OPERA Cloud: the
// other lines go on (phase 55b), and the next check reads it again.
func readError(r *Result, err error) {
	errorf(r, "", "could not read OPERA Cloud: %v; checked again on the next run", err)
}

// startJob is the line's job, committed inflight before its call leaves.
func startJob(ctx context.Context, st *store.Store, entity, key, step, file, hash string) (store.Job, error) {
	j, err := st.Enqueue(ctx, entity, key, step, file, hash)
	if err == nil {
		j, err = st.Begin(ctx, j)
	}
	return j, err
}

// failLine records a write that did not go through: a definite refusal fails the job (OPERA's
// text); a lost answer leaves it inflight and the next check reads OPERA Cloud first, never a
// blind second POST. The returned error is the job store's only.
func failLine(ctx context.Context, st *store.Store, j store.Job, r *Result, err error) error {
	var serr error
	if ohip.Definite(err) {
		_, serr = st.Fail(ctx, j, err.Error())
		r.Problem = err.Error()
	} else {
		_, serr = st.Unknown(ctx, j, err.Error())
		r.Problem = "answer lost (" + err.Error() + "); the next run reads OPERA Cloud first"
	}
	r.Status, r.Severity = Failed, "error"
	return serr
}

// countPosted adds the outcomes of a post (Changed, Failed) to a summary of the check outcomes.
func countPosted(s *Summary, rs []Result) {
	for _, r := range rs {
		switch r.Status {
		case Changed:
			s.Changed++
		case Failed:
			s.Failed++
		}
	}
}
