package monitor

import (
	"strings"
	"time"
)

// The ledgers in the completion gate (phase 62c, F-06, decisions.md 2026-12-22). A ledger passes
// when its newest comparison with the V5 report still holds and shows no difference, when its
// differences were accepted with a reason, or when the hotel does not use it.

// LedgerState is what Verify knows of one ledger.
type LedgerState struct {
	Label      string
	NotUsed    bool      // marked by the hotel
	Posted     int       // lines posted, from the job store
	LastPosted time.Time // the last of them
	// The newest comparison with the V5 report. ReadAt is when it read OPERA Cloud: zero when there
	// is none, or one made before phase 62b, which does not say.
	ReadAt      time.Time
	Changed     string // why it no longer holds for the ledger's files, "" when it does
	V5Lines     int    // its lines with an amount on the report or in the export
	Differences int    // its lines that do not match, errors included
	Errors      int
	LeftOut     int    // its lines the utility leaves out on purpose
	Accepted    bool   // exactly these differences were accepted
	Reason      string // why
}

// Situations of a ledger.
const (
	LedgerUnknown     = "unknown"     // the job store cannot be read
	LedgerInUse       = "inUse"       // marked not used, but there is money
	LedgerNotUsed     = "notUsed"     // passes
	LedgerNotCompared = "notCompared" // no comparison with the V5 report
	LedgerOutdated    = "outdated"    // a posting or another file since
	LedgerMatches     = "matches"     // passes
	LedgerAccepted    = "accepted"    // passes
	LedgerDiffers     = "differs"     // may be accepted
)

// LedgerCheck is the outcome for one ledger.
type LedgerCheck struct {
	Label     string `json:"label"`
	Situation string `json:"situation"`
	Pass      bool   `json:"pass"`
	Detail    string `json:"detail"`
}

// Decide applies the rule of phase 62c; the first case that applies decides, so neither "not
// used" nor an acceptance hides money or covers a comparison that no longer holds.
func (s LedgerState) Decide() LedgerCheck {
	c := LedgerCheck{Label: s.Label}
	switch {
	case s.NotUsed && s.Posted > 0:
		c.Situation, c.Detail = LedgerInUse, "marked as not used, but "+plural(s.Posted, "line was posted", "lines were posted")
	case s.NotUsed && s.V5Lines > 0:
		c.Situation, c.Detail = LedgerInUse, "marked as not used, but V5 has "+plural(s.V5Lines, "line", "lines")
	case s.NotUsed:
		c.Situation, c.Pass, c.Detail = LedgerNotUsed, true, "not used"
	case s.ReadAt.IsZero():
		c.Situation, c.Detail = LedgerNotCompared, "not compared with the V5 report"
	case !s.LastPosted.IsZero() && !s.ReadAt.After(s.LastPosted):
		c.Situation, c.Detail = LedgerOutdated, "compared before the last posting"
	case s.Changed != "":
		c.Situation, c.Detail = LedgerOutdated, s.Changed
	case s.Differences == 0 && s.LeftOut == 0:
		c.Situation, c.Pass, c.Detail = LedgerMatches, true, "matches V5, compared "+s.ReadAt.Local().Format("02 Jan 15:04")
	case s.Accepted:
		c.Situation, c.Pass, c.Detail = LedgerAccepted, true, s.differences()+", accepted: "+s.Reason
	default:
		c.Situation, c.Detail = LedgerDiffers, s.differences()
	}
	return c
}

// differences names the counts: "3 differences (1 error), 1 line left out".
func (s LedgerState) differences() string {
	var parts []string
	if s.Differences > 0 {
		d := plural(s.Differences, "difference", "differences")
		if s.Errors > 0 {
			d += " (" + plural(s.Errors, "error", "errors") + ")"
		}
		parts = append(parts, d)
	}
	if s.LeftOut > 0 {
		parts = append(parts, plural(s.LeftOut, "line left out", "lines left out"))
	}
	return strings.Join(parts, ", ")
}

func decideLedgers(in GateInput) []LedgerCheck {
	out := make([]LedgerCheck, len(in.Ledgers))
	for i, s := range in.Ledgers {
		if in.LedgersError != "" {
			out[i] = LedgerCheck{Label: s.Label, Situation: LedgerUnknown, Detail: "the job store could not be read"}
			continue
		}
		out[i] = s.Decide()
	}
	return out
}

// ledgersCheck passes when every ledger does; it names the ones that do not, else all of them.
func ledgersCheck(in GateInput, ledgers []LedgerCheck) GateCheck {
	c := GateCheck{ID: CheckLedgers, Label: "Ledgers match V5", Link: LinkLedgers}
	switch {
	case in.LedgersError != "":
		c.Detail = "The job store could not be read: " + in.LedgersError
		return c
	case len(ledgers) == 0:
		c.Detail = "The ledgers were not checked."
		return c
	}
	var open, all []string
	for _, l := range ledgers {
		line := l.Label + ": " + l.Detail
		all = append(all, line)
		if !l.Pass {
			open = append(open, line)
		}
	}
	if c.Pass = len(open) == 0; c.Pass {
		open = all
	}
	c.Detail = strings.TrimSuffix(joinStrings(open), ".") + "." // a reason may end with one
	return c
}
