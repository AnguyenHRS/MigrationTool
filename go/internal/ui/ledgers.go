package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"oxi2ohip/internal/monitor"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/utility"
)

// Phase 62c (F-06): Verify checks the three ledgers. The newest comparison with the V5 report of
// each ledger (`utility compare`) is read from the hotel's run folders and must still hold: made
// after the ledger's last posting, on the files the ledger's screen has now. The hotel may mark a
// ledger "not used" or accept its differences with a reason (hotel.json). No cloud call.

// LedgerDecision is what the hotel decided on one ledger: not used, or its differences accepted.
// Fields are in sorted key order.
type LedgerDecision struct {
	At string `json:"at"` // RFC 3339, UTC
	// Fingerprint of the differences accepted (utility.Fingerprint): other differences ask again.
	Fingerprint string `json:"fingerprint,omitempty"`
	NotUsed     bool   `json:"notUsed,omitempty"`
	Reason      string `json:"reason,omitempty"`
	Run         string `json:"run,omitempty"` // the comparison accepted
}

// LedgerView is one ledger on Step 6.
type LedgerView struct {
	Kind        string               `json:"kind"`
	Label       string               `json:"label"`
	Situation   string               `json:"situation"` // monitor.Ledger…
	Pass        bool                 `json:"pass"`
	Detail      string               `json:"detail"`
	NotUsed     bool                 `json:"notUsed"`
	Reason      string               `json:"reason,omitempty"` // of the acceptance that holds
	DecidedAt   string               `json:"decidedAt,omitempty"`
	Run         string               `json:"run,omitempty"`    // the newest comparison
	ReadAt      string               `json:"readAt,omitempty"` // when it read OPERA Cloud
	Differences int                  `json:"differences"`      // errors included
	Errors      int                  `json:"errors"`
	LeftOut     int                  `json:"leftOut"`
	Rows        []utility.CompareRow `json:"rows"` // its lines that do not match, left out ones included
}

// ledgers in the order of the Post migration overview, with their jobs in the store.
var ledgers = []struct{ kind, label, entity, step string }{
	{utility.KindGuest, "Guest ledger", store.EntityGuestLedger, store.StepPosting},
	{utility.KindDeposit, "Deposit ledger", store.EntityDeposit, store.StepDeposit},
	{utility.KindAR, "AR ledger", store.EntityARLedger, store.StepPosting},
}

// savedComparison is the part of a run folder's compare.json the check needs.
type savedComparison struct {
	CSVFile    string               `json:"csvFile"`
	CSVHash    string               `json:"csvHash"`
	ReadAt     string               `json:"readAt"` // "" before phase 62b
	Report     string               `json:"report"`
	ReportHash string               `json:"reportHash"`
	Rows       []utility.CompareRow `json:"rows"`
}

// ledgerPosts is how many lines of a ledger were posted, and when the last one was.
type ledgerPosts struct {
	n    int
	last time.Time
}

// ledgerPostsOf counts the posted lines per ledger kind.
func ledgerPostsOf(jobs []store.Job) map[string]ledgerPosts {
	out := map[string]ledgerPosts{}
	for _, j := range jobs {
		if j.Status != store.Done {
			continue
		}
		for _, l := range ledgers {
			if j.Entity == l.entity && j.Step == l.step {
				p := out[l.kind]
				p.n++
				if j.UpdatedAt.After(p.last) {
					p.last = j.UpdatedAt
				}
				out[l.kind] = p
			}
		}
	}
	return out
}

// lastLedgerPost is when the last line of any ledger was posted (zero: none).
func lastLedgerPost(posts map[string]ledgerPosts) time.Time {
	var last time.Time
	for _, p := range posts {
		if p.last.After(last) {
			last = p.last
		}
	}
	return last
}

// ledgerStates reads what the gate decides the ledgers on; views has the same order and lacks only
// the outcome (viewLedgers fills it).
func (a *App) ledgerStates(posts map[string]ledgerPosts) (states []monitor.LedgerState, views []LedgerView) {
	a.mu.Lock()
	runs := a.runsDir()
	var decided map[string]LedgerDecision
	if a.hotel != nil {
		decided = a.hotel.Ledgers // never changed in place (saveHotel)
	}
	a.mu.Unlock()
	_, newest := newestRuns(runs)
	for _, l := range ledgers {
		d := decided[l.kind]
		s := monitor.LedgerState{Label: l.label, NotUsed: d.NotUsed, Posted: posts[l.kind].n, LastPosted: posts[l.kind].last}
		v := LedgerView{Kind: l.kind, Label: l.label, NotUsed: d.NotUsed, Rows: []utility.CompareRow{}}
		if d.NotUsed {
			v.DecidedAt = d.At
		}
		if run := newest[l.kind]; run != nil {
			v.Run = run.Run
			if c, err := readComparison(filepath.Join(runs, run.Run)); err == nil {
				s.ReadAt, _ = time.Parse(time.RFC3339, c.ReadAt)
				v.ReadAt = c.ReadAt
				s.Changed = a.comparedFilesChanged(l.kind, c)
				for _, r := range c.Rows {
					if hasAmount(r.Report) || hasAmount(r.CSV) {
						s.V5Lines++
					}
					switch r.Status {
					case utility.Match:
						continue
					case utility.Ignored:
						s.LeftOut++
					case utility.Error:
						s.Errors++
						s.Differences++
					default:
						s.Differences++
					}
					v.Rows = append(v.Rows, r)
				}
				if d.Fingerprint != "" && d.Fingerprint == utility.Fingerprint(c.Rows) {
					s.Accepted, s.Reason = true, d.Reason
					v.Reason, v.DecidedAt = d.Reason, d.At
				}
			}
		}
		v.Differences, v.Errors, v.LeftOut = s.Differences, s.Errors, s.LeftOut
		states, views = append(states, s), append(views, v)
	}
	return states, views
}

func hasAmount(s string) bool { return s != "" && s != "0.00" }

func readComparison(dir string) (savedComparison, error) {
	var c savedComparison
	raw, err := os.ReadFile(filepath.Join(dir, "compare.json"))
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal(raw, &c)
}

// comparedFilesChanged says why a comparison no longer holds for the files of the ledger's screen
// ("": it holds). A file not chosen there is the one that was compared.
func (a *App) comparedFilesChanged(kind string, c savedComparison) string {
	for _, f := range []struct{ what, chosen, compared, hash string }{
		{"the CSV file", a.UtilityFile(kind), c.CSVFile, c.CSVHash},
		{"the V5 report", a.UtilityReport(kind), c.Report, c.ReportHash},
	} {
		path := f.chosen
		if path == "" {
			path = f.compared
		}
		h, err := utility.FileHash(a.abs(path))
		switch {
		case err != nil:
			return f.what + " cannot be read (" + filepath.Base(path) + ")"
		case h != f.hash:
			return f.what + " changed since the comparison"
		}
	}
	return ""
}

// viewLedgers puts the gate's outcomes into the views.
func viewLedgers(views []LedgerView, checks []monitor.LedgerCheck) []LedgerView {
	for i := range views {
		if i < len(checks) {
			views[i].Situation, views[i].Pass, views[i].Detail = checks[i].Situation, checks[i].Pass, checks[i].Detail
		}
	}
	return views
}

// SetLedgerNotUsed marks a ledger the hotel does not have, or takes the mark off. The check still
// fails when lines of it were posted or V5 has amounts, so the mark never hides money.
func (a *App) SetLedgerNotUsed(kind string, on bool) error {
	if err := a.licensed(); err != nil {
		return err
	}
	return a.decideLedger(kind, func(m map[string]LedgerDecision) {
		if on {
			m[kind] = LedgerDecision{At: time.Now().UTC().Format(time.RFC3339), NotUsed: true}
		} else if m[kind].NotUsed {
			delete(m, kind)
		}
	})
}

// AcceptLedger accepts the differences of the newest comparison of a ledger, with a reason. run is
// the comparison the user looked at: refused when another one was made since, or when it no
// longer holds.
func (a *App) AcceptLedger(kind, run, reason string) error {
	if err := a.licensed(); err != nil {
		return err
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return errors.New("write why the differences are accepted")
	}
	if !ledgerKinds[kind] {
		return fmt.Errorf("not a ledger: %q", kind)
	}
	a.mu.Lock()
	storePath := a.abs(a.paths.Store)
	a.mu.Unlock()
	jobs, _, err := jobsIn(storePath)
	if err != nil {
		return err
	}
	states, views := a.ledgerStates(ledgerPostsOf(jobs))
	for i, v := range views {
		if v.Kind != kind {
			continue
		}
		if v.Run != run {
			return errors.New(v.Label + ": another comparison was made since; look at its differences first")
		}
		if c := states[i].Decide(); c.Situation != monitor.LedgerDiffers {
			return errors.New(v.Label + ": no differences to accept (" + c.Detail + ")")
		}
		return a.decideLedger(kind, func(m map[string]LedgerDecision) {
			m[kind] = LedgerDecision{At: time.Now().UTC().Format(time.RFC3339), Fingerprint: utility.Fingerprint(v.Rows), Reason: reason, Run: run}
		})
	}
	return nil
}

// WithdrawLedger takes back what was decided on a ledger.
func (a *App) WithdrawLedger(kind string) error {
	if err := a.licensed(); err != nil {
		return err
	}
	return a.decideLedger(kind, func(m map[string]LedgerDecision) { delete(m, kind) })
}

func (a *App) decideLedger(kind string, edit func(map[string]LedgerDecision)) error {
	if !ledgerKinds[kind] {
		return fmt.Errorf("not a ledger: %q", kind)
	}
	a.mu.Lock()
	h := a.hotel
	a.mu.Unlock()
	if h == nil {
		return errors.New("no hotel selected")
	}
	_, err := a.saveHotel(h.Key(), func(n *Hotel) { edit(n.Ledgers) })
	return err
}
