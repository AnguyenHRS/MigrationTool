package ui

import (
	"fmt"
	stdlog "log"
	"sync"
	"time"

	"oxi2ohip/internal/cli"
	"oxi2ohip/internal/progress"
)

// CheckEvent is one step of Step 2's progress bar (phase 20w), sent as the "check" event.
type CheckEvent struct {
	Percent int    `json:"percent"`
	Part    string `json:"part"` // progress.Lists, Cards, Files, Cloud, Shifts; "" at the start and the end
	Done    int    `json:"done"`
	Total   int    `json:"total"`
}

// band is a part's share of the bar, in percent.
type band struct{ from, to int }

// checkBands gives each part of a check a fixed share of the bar, decided before the check
// starts so the percent never goes back. Offline only the files are read; online with a
// catalogue snapshot no list is read and the lists' share goes to the files.
func checkBands(offline, snapshot bool) map[string]band {
	switch {
	case offline:
		return map[string]band{progress.Files: {0, 100}}
	case snapshot:
		return map[string]band{progress.Files: {0, 60}, progress.Cloud: {60, 90}, progress.Shifts: {90, 100}}
	default:
		return map[string]band{progress.Lists: {0, 20}, progress.Files: {20, 60}, progress.Cloud: {60, 90}, progress.Shifts: {90, 100}}
	}
}

// checkProgress turns the steps a validate reports into percents: at most one event per
// percent point, never lower than the one before, never 100 until finish.
type checkProgress struct {
	mu    sync.Mutex
	bands map[string]band
	last  int
	// The time of each part, for the app log.
	part string
	from time.Time
	emit func(CheckEvent)
}

func newCheckProgress(offline, snapshot bool, emit func(CheckEvent)) *checkProgress {
	p := &checkProgress{bands: checkBands(offline, snapshot), emit: emit, part: "start", from: time.Now()}
	emit(CheckEvent{})
	return p
}

// report is the progress.Func given to the validate run. A part the bands do not know (none
// today) is ignored rather than moving the bar to a wrong place.
func (p *checkProgress) report(part string, done, total int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, split := p.bands[progress.Cards]; part == progress.Cards && !split {
		// The cards are read before the files, and only with postCardNumbers on: they then take
		// the first half of the files' share.
		f := p.bands[progress.Files]
		mid := (f.from + f.to) / 2
		p.bands[progress.Cards], p.bands[progress.Files] = band{f.from, mid}, band{mid, f.to}
	}
	b, ok := p.bands[part]
	if !ok || total <= 0 {
		return
	}
	p.timePart(part)
	pct := min(b.from+(b.to-b.from)*min(done, total)/total, 99)
	if pct <= p.last {
		return
	}
	p.last = pct
	p.emit(CheckEvent{Percent: pct, Part: part, Done: done, Total: total})
}

// timePart logs how long the part before next took. The caller holds p.mu.
func (p *checkProgress) timePart(next string) {
	if next == p.part {
		return
	}
	stdlog.Printf("check: %s took %s", p.part, time.Since(p.from).Round(time.Millisecond))
	p.part, p.from = next, time.Now()
}

// finish sends 100: the result is back.
func (p *checkProgress) finish() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.timePart("")
	p.last = 100
	p.emit(CheckEvent{Percent: 100})
}

// checkEnd is the app log line that ends one part of a Check (offline or online): done, done with
// problems, stopped or failed, and how long it took. It names no file and quotes no command
// output, which can hold guest data.
func checkEnd(offline bool, r Result, err error, stopped bool, took time.Duration) string {
	part := "online"
	if offline {
		part = "offline"
	}
	how := "done"
	switch {
	case stopped:
		how = "stopped"
	case err != nil:
		how = "failed: " + err.Error()
	case r.ExitCode == cli.ExitError:
		how = "failed (exit 2, see the Check screen)"
	case r.ExitCode != cli.ExitOK:
		how = "done, problems found"
	}
	return fmt.Sprintf("check: %s ended, %s, after %s", part, how, took.Round(time.Millisecond))
}
