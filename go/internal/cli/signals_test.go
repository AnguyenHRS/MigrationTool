package cli

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"oxi2ohip/internal/orchestrator"
)

// TestCLISignalGracefulStop: acceptance check of phase 32b. The first Ctrl+C (or SIGTERM,
// console close) during a live post stops it after the current records (Control.Stop, which
// TestPostStop and TestWorkerPanicStopsRun show ends the run with its summary) and keeps the
// context alive; a second signal cancels at once. Outside a live post the first signal cancels.
// That Post marks the control live is checked in TestWorkerPanicStopsRun.
func TestCLISignalGracefulStop(t *testing.T) {
	cancelled := func(ctx context.Context) bool {
		select {
		case <-ctx.Done():
			return true
		case <-time.After(2 * time.Second):
			return false
		}
	}
	t.Run("live post: first graceful, second cancels", func(t *testing.T) {
		sigs := make(chan os.Signal, 2)
		var msg bytes.Buffer
		ctx, release := WithSignals(context.Background(), sigs, &msg)
		defer release()
		ctrl := orchestrator.ControlFrom(ctx)
		end := ctrl.Posting()
		defer end()
		sigs <- os.Interrupt
		deadline := time.Now().Add(2 * time.Second)
		for !ctrl.Stopped() && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		if !ctrl.Stopped() {
			t.Fatal("the first signal did not stop the post")
		}
		if ctx.Err() != nil {
			t.Fatal("the first signal cancelled the context")
		}
		sigs <- os.Interrupt
		if !cancelled(ctx) {
			t.Fatal("the second signal did not cancel")
		}
		if !strings.Contains(msg.String(), "stopping after the current records") {
			t.Errorf("message %q", msg.String())
		}
	})
	t.Run("no live post: first cancels", func(t *testing.T) {
		sigs := make(chan os.Signal, 1)
		ctx, release := WithSignals(context.Background(), sigs, &bytes.Buffer{})
		defer release()
		sigs <- os.Interrupt
		if !cancelled(ctx) {
			t.Fatal("the signal did not cancel")
		}
	})
}
