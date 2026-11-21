package ui

import (
	stdlog "log"
	"time"
)

// timed writes the duration of a bound call to the app log (runs/oxi2ohip-ui.log) when it
// returns: `defer timed("Report")()`. Step 5 makes these calls around each post, so a slow one
// shows in the log (phase 32a). Names and durations only, never arguments.
func timed(name string) func() {
	start := time.Now()
	return func() { stdlog.Printf("call %s took %v", name, time.Since(start).Round(time.Millisecond)) }
}
