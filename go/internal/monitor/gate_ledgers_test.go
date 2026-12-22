package monitor

import (
	"strings"
	"testing"
	"time"
)

var (
	ledgerPostAt = time.Date(2026, 11, 9, 9, 30, 0, 0, time.UTC)
	ledgerReadAt = time.Date(2026, 11, 9, 10, 0, 0, 0, time.UTC)
)

// passingLedgers are three ledgers that match V5.
func passingLedgers() []LedgerState {
	var out []LedgerState
	for _, l := range []string{"Guest ledger", "Deposit ledger", "AR ledger"} {
		out = append(out, LedgerState{Label: l, Posted: 2, LastPosted: ledgerPostAt, ReadAt: ledgerReadAt, V5Lines: 2})
	}
	return out
}

// TestGateLedgers (phase 62c): one case per row of the rule, in its order: the first row that
// applies decides. The three ledgers pass or fail on their own; the gate needs all of them.
func TestGateLedgers(t *testing.T) {
	cases := []struct {
		name      string
		edit      func(*LedgerState)
		situation string
		pass      bool
		detail    string
	}{
		{"matches", func(*LedgerState) {}, LedgerMatches, true,
			"matches V5, compared " + ledgerReadAt.Local().Format("02 Jan 15:04")},
		{"matches, nothing posted", func(s *LedgerState) { s.Posted, s.LastPosted = 0, time.Time{} }, LedgerMatches, true,
			"matches V5, compared " + ledgerReadAt.Local().Format("02 Jan 15:04")},
		{"not used", func(s *LedgerState) { *s = LedgerState{Label: s.Label, NotUsed: true} }, LedgerNotUsed, true, "not used"},
		{"not used, compared without an amount", func(s *LedgerState) {
			*s = LedgerState{Label: s.Label, NotUsed: true, ReadAt: ledgerReadAt}
		}, LedgerNotUsed, true, "not used"},
		{"not used, lines posted", func(s *LedgerState) { s.NotUsed, s.Posted = true, 12 }, LedgerInUse, false,
			"marked as not used, but 12 lines were posted"},
		{"not used, one line posted", func(s *LedgerState) { s.NotUsed, s.Posted = true, 1 }, LedgerInUse, false,
			"marked as not used, but 1 line was posted"},
		{"not used, V5 has lines", func(s *LedgerState) { s.NotUsed, s.Posted, s.V5Lines = true, 0, 12 }, LedgerInUse, false,
			"marked as not used, but V5 has 12 lines"},
		{"not used, V5 has lines in a comparison before 62b", func(s *LedgerState) {
			*s = LedgerState{Label: s.Label, NotUsed: true, V5Lines: 1}
		}, LedgerInUse, false, "marked as not used, but V5 has 1 line"},
		{"never compared", func(s *LedgerState) { *s = LedgerState{Label: s.Label} }, LedgerNotCompared, false,
			"not compared with the V5 report"},
		{"compared before 62b", func(s *LedgerState) { s.ReadAt = time.Time{} }, LedgerNotCompared, false,
			"not compared with the V5 report"},
		{"posted since", func(s *LedgerState) { s.LastPosted = ledgerReadAt.Add(time.Second) }, LedgerOutdated, false,
			"compared before the last posting"},
		{"posted in the same second", func(s *LedgerState) { s.LastPosted = ledgerReadAt }, LedgerOutdated, false,
			"compared before the last posting"},
		{"a file changed", func(s *LedgerState) { s.Changed = "the CSV file changed since the comparison" }, LedgerOutdated, false,
			"the CSV file changed since the comparison"},
		{"differences", func(s *LedgerState) { s.Differences, s.Errors, s.LeftOut = 3, 1, 1 }, LedgerDiffers, false,
			"3 differences (1 error), 1 line left out"},
		{"one difference", func(s *LedgerState) { s.Differences = 1 }, LedgerDiffers, false, "1 difference"},
		{"left out only", func(s *LedgerState) { s.LeftOut = 2 }, LedgerDiffers, false, "2 lines left out"},
		{"accepted", func(s *LedgerState) {
			s.Differences, s.Errors, s.LeftOut, s.Accepted, s.Reason = 3, 2, 1, true, "corrected by hand"
		}, LedgerAccepted, true, "3 differences (2 errors), 1 line left out, accepted: corrected by hand"},
		// The order of the rows: an acceptance never covers a comparison that no longer holds.
		{"accepted, then posted", func(s *LedgerState) {
			s.Differences, s.Accepted, s.Reason, s.LastPosted = 1, true, "x", ledgerReadAt.Add(time.Hour)
		}, LedgerOutdated, false, "compared before the last posting"},
		{"accepted, then a file changed", func(s *LedgerState) {
			s.Differences, s.Accepted, s.Reason, s.Changed = 1, true, "x", "the V5 report changed since the comparison"
		}, LedgerOutdated, false, "the V5 report changed since the comparison"},
	}
	for _, tc := range cases {
		for i := range passingLedgers() {
			in := passingGate()
			tc.edit(&in.Ledgers[i])
			t.Run(tc.name+"/"+in.Ledgers[i].Label, func(t *testing.T) {
				r := Gate(in)
				l, c := r.Ledgers[i], r.Checks[len(r.Checks)-1]
				if l.Situation != tc.situation || l.Pass != tc.pass || l.Detail != tc.detail {
					t.Errorf("ledger %+v, want %s %v %q", l, tc.situation, tc.pass, tc.detail)
				}
				if c.ID != CheckLedgers || c.Label != "Ledgers match V5" || c.Link != LinkLedgers || c.Pass != tc.pass || r.Complete != tc.pass {
					t.Errorf("check %+v, complete %v", c, r.Complete)
				}
				if !strings.Contains(c.Detail, in.Ledgers[i].Label+": "+tc.detail) {
					t.Errorf("detail %q does not say %q", c.Detail, tc.detail)
				}
				if !tc.pass && strings.Count(c.Detail, "ledger: ") != 1 {
					t.Errorf("a passing ledger is named among the open ones: %q", c.Detail)
				}
			})
		}
	}
}

// Ledgers that could not be looked at never pass.
func TestGateLedgersUnknown(t *testing.T) {
	in := passingGate()
	in.Ledgers = nil
	if r := Gate(in); r.Complete || r.Checks[len(r.Checks)-1].Pass {
		t.Errorf("no ledgers passed: %+v", r.Checks)
	}
	in = passingGate()
	in.LedgersError = "file is not a database"
	r := Gate(in)
	if c := r.Checks[len(r.Checks)-1]; r.Complete || c.Pass || c.Detail != "The job store could not be read: file is not a database" {
		t.Errorf("unreadable store: %+v", c)
	}
	for _, l := range r.Ledgers {
		if l.Pass || l.Situation != LedgerUnknown {
			t.Errorf("unreadable store: %+v", l)
		}
	}
}
