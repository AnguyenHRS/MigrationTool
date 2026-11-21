package cli

import (
	"context"
	"fmt"
	"io"
	"os"

	"oxi2ohip/internal/orchestrator"
)

// WithSignals gives the CLI a two-step stop (phase 32b). Every command runs with a control in
// its context; sigs is fed by os/signal with Ctrl+C and SIGTERM (on Windows, closing the
// console window arrives as SIGTERM).
//
//   - First signal during a live post: graceful stop, as the app's "Stop after the current
//     record". No record starts any more, the running ones finish with their answers stored,
//     the run ends with its summary and report.
//   - First signal in any other command, or a second signal: the context is cancelled (hard
//     cancel, as before this phase).
//
// The returned func releases the signal watcher and the context.
func WithSignals(parent context.Context, sigs <-chan os.Signal, stderr io.Writer) (context.Context, func()) {
	ctrl := orchestrator.NewControl()
	ctx, cancel := context.WithCancel(orchestrator.WithControl(parent, ctrl))
	done := make(chan struct{})
	go func() {
		graceful := false
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-sigs:
				if !graceful && ctrl.Live() {
					graceful = true
					ctrl.Stop()
					fmt.Fprintln(stderr, "stopping after the current records; the run ends with its summary (press Ctrl+C again to cancel now)")
					continue
				}
				if graceful {
					fmt.Fprintln(stderr, "cancelled: records being sent are checked on the next run")
				}
				cancel()
				return
			}
		}
	}()
	return ctx, func() {
		close(done)
		cancel()
	}
}
