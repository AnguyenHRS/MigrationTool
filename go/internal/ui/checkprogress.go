package ui

import (
	"sync"

	"oxi2ohip/internal/progress"
)

// CheckEvent is one step of Step 2's progress bar (phase 20w), sent as the "check" event.
type CheckEvent struct {
	Percent int    `json:"percent"`
	Part    string `json:"part"` // progress.Lists, Files, Cloud, Shifts; "" at the start and the end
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
	emit  func(CheckEvent)
}

func newCheckProgress(offline, snapshot bool, emit func(CheckEvent)) *checkProgress {
	p := &checkProgress{bands: checkBands(offline, snapshot), emit: emit}
	emit(CheckEvent{})
	return p
}

// report is the progress.Func given to the validate run. A part the bands do not know (none
// today) is ignored rather than moving the bar to a wrong place.
func (p *checkProgress) report(part string, done, total int) {
	b, ok := p.bands[part]
	if !ok || total <= 0 {
		return
	}
	pct := min(b.from+(b.to-b.from)*min(done, total)/total, 99)
	p.mu.Lock()
	defer p.mu.Unlock()
	if pct <= p.last {
		return
	}
	p.last = pct
	p.emit(CheckEvent{Percent: pct, Part: part, Done: done, Total: total})
}

// finish sends 100: the result is back.
func (p *checkProgress) finish() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.last = 100
	p.emit(CheckEvent{Percent: 100})
}
