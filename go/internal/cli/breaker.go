package cli

import (
	"context"
	"fmt"
	"io"
	"time"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/orchestrator"
)

// The CLI's answer to an outage pause (phase 32f): one GET every probeEvery, the post goes on at
// the first answer and stops gracefully after probeTries failed tries. Vars so tests can shorten
// them. The app does not probe: Step 5 shows the reason with Resume and Stop (user, 2026-11-22).
var (
	probeEvery = 60 * time.Second
	probeTries = 10
	// verifyDelays are the post's waits before verifying a create whose answer was lost (nil:
	// the orchestrator's default); a var so tests can shorten them.
	verifyDelays []time.Duration
)

// newPostBreaker returns the breaker of a live post: a trip pauses the post's control with the
// reason (also on stderr, so post.log has it), and a held call waits for Resume or Stop.
func newPostBreaker(stderr io.Writer) *ohip.Breaker {
	br := ohip.NewBreaker()
	br.OnTrip = func(ctx context.Context, reason string) {
		ctrl := orchestrator.ControlFrom(ctx)
		if ctrl == nil || ctrl.Stopped() {
			return
		}
		fmt.Fprintf(stderr, "paused: %s; the calls under way wait\n", reason)
		ctrl.PauseFor(reason)
	}
	br.Hold = func(ctx context.Context) error {
		return orchestrator.ControlFrom(ctx).WaitHeld(ctx)
	}
	return br
}

// probeLoop runs while a CLI post runs (until ctx ends or done is closed). Each time the breaker
// pauses the post it tries OPERA Cloud every probeEvery with one GET (getBusinessDate, never
// held): an answer resumes the post, probeTries failures stop it with its summary.
func probeLoop(ctx context.Context, client *ohip.Client, br *ohip.Breaker, ctrl *orchestrator.Control, done <-chan struct{}, stderr io.Writer) {
	tick := time.NewTicker(min(probeEvery, time.Second))
	defer tick.Stop()
	failed := 0
	var next time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case <-tick.C:
		}
		if ctrl.Stopped() || ctrl.Reason() == "" {
			failed, next = 0, time.Time{}
			continue
		}
		if next.IsZero() {
			next = time.Now().Add(probeEvery)
			fmt.Fprintf(stderr, "trying OPERA Cloud again every %s (at most %d tries)\n", probeEvery, probeTries)
		}
		if time.Now().Before(next) {
			continue
		}
		pctx, cancel := context.WithTimeout(ohip.WithoutHold(ctx), 2*time.Minute)
		_, err := client.GetBusinessDate(pctx)
		cancel()
		if err == nil {
			br.Reset()
			ctrl.Resume()
			fmt.Fprintln(stderr, "OPERA Cloud answers again; the post goes on")
			failed, next = 0, time.Time{}
			continue
		}
		failed++
		fmt.Fprintf(stderr, "try %d of %d: OPERA Cloud still does not answer (%v)\n", failed, probeTries, err)
		if failed >= probeTries {
			fmt.Fprintf(stderr, "stopped: OPERA Cloud did not answer after %d tries; the run ends with its summary\n", probeTries)
			ctrl.Stop()
			return
		}
		next = time.Now().Add(probeEvery)
	}
}
