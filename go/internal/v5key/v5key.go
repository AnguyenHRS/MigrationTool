// Package v5key decides which column of a V5 report holds the reservation ID the tool posted
// with (phase 37h, decisions.md 2026-11-24). The OXI reservationID (job store src_id, PMSID in
// OPERA Cloud) is always the V5 CONFIRMATION_NO (user, 2026-11-24). RESV_NAME_ID is another
// series that overlaps it on other reservations, so a report is linked on one column only: a
// RESV_NAME_ID looked up as PMSID can find another guest's booking. RESV_NAME_ID is used only
// when the setting extractIdColumn names it. Used by reservation tracking, the availability
// balance and the deposit and guest ledgers.
package v5key

import (
	"context"
	"fmt"
	"time"

	"oxi2ohip/internal/store"
)

// The columns, and Auto (the setting extractIdColumn left out).
const (
	Auto         = ""
	ResvNameID   = "RESV_NAME_ID"
	Confirmation = "CONFIRMATION_NO"
)

// Auto always links on CONFIRMATION_NO; it warns when the posted IDs are clearly in RESV_NAME_ID
// instead (this many, and twice as many as in CONFIRMATION_NO), as the export would then differ
// from the rule.
const (
	minMatches = 5
	ratio      = 2
)

// Valid tells whether a setting value is allowed.
func Valid(setting string) bool {
	return setting == Auto || setting == ResvNameID || setting == Confirmation
}

// Line is one reservation of a report: both IDs and, when the report has it, the arrival.
type Line struct {
	ResvNameID, Confirmation, Arrival string // Arrival YYYY-MM-DD or ""
}

// Choice is the column a run links on and why.
type Choice struct {
	Column  string `json:"column"`  // RESV_NAME_ID or CONFIRMATION_NO
	Setting string `json:"setting"` // "auto", or the column forced by the setting extractIdColumn
	// Matches per column: posted reservation IDs found in it; an ID read back from OPERA Cloud
	// counts only when its arrival is the line's too (when both are known).
	ByResvNameID   int    `json:"byResvNameId"`
	ByConfirmation int    `json:"byConfirmation"`
	Posted         int    `json:"posted"` // distinct posted reservation IDs looked up
	Warning        string `json:"warning,omitempty"`
}

// Of is the ID of a line under the choice.
func (c Choice) Of(resvNameID, confirmation string) string {
	if c.Column == Confirmation {
		return confirmation
	}
	return resvNameID
}

// Found is the match count of the chosen column.
func (c Choice) Found() int {
	if c.Column == Confirmation {
		return c.ByConfirmation
	}
	return c.ByResvNameID
}

// Describe is one line for a log or a screen.
func (c Choice) Describe() string {
	how := "set for this hotel"
	if c.Setting == "auto" {
		how = "the PMSID"
	}
	return fmt.Sprintf("reservations linked by %s (%s; posted reservations found: RESV_NAME_ID %d, CONFIRMATION_NO %d of %d)",
		c.Column, how, c.ByResvNameID, c.ByConfirmation, c.Posted)
}

// Posted are the reservation IDs the tool posted with: every reservation create job (its status
// does not change its ID) and every read-back PMSID, with its arrival ("" from the job store).
func Posted(jobs []store.Job, readback []store.Readback) map[string]string {
	out := map[string]string{}
	for _, j := range jobs {
		if j.Entity == store.EntityReservation && j.Step == store.StepCreate && j.SrcID != "" {
			out[j.SrcID] = ""
		}
	}
	for _, rb := range readback {
		if rb.PMSID != "" {
			out[rb.PMSID] = rb.Arrival
		}
	}
	return out
}

// PostedFromStore reads Posted from a job store (nil: none).
func PostedFromStore(ctx context.Context, st *store.Store) (map[string]string, error) {
	if st == nil {
		return map[string]string{}, nil
	}
	jobs, err := st.Jobs(ctx, time.Time{}, time.Time{})
	if err != nil {
		return nil, err
	}
	rb, err := st.Readbacks(ctx)
	if err != nil {
		return nil, err
	}
	return Posted(jobs, rb), nil
}

// Choose picks the column: the setting when it names one, else CONFIRMATION_NO; the counts show
// where the posted reservation IDs are, so a file that breaks the rule is reported.
func Choose(lines []Line, posted map[string]string, setting string) Choice {
	c := Choice{Setting: "auto", Posted: len(posted)}
	byName := map[string]Line{}
	byConf := map[string]Line{}
	for _, l := range lines {
		if l.ResvNameID != "" {
			byName[l.ResvNameID] = l
		}
		if l.Confirmation != "" {
			byConf[l.Confirmation] = l
		}
	}
	match := func(l Line, ok bool, arr string) bool {
		return ok && (arr == "" || l.Arrival == "" || l.Arrival == arr)
	}
	same := 0 // found on a line whose two columns hold the same number: tells the columns nothing
	for id, arr := range posted {
		l, ok := byName[id]
		if match(l, ok, arr) {
			c.ByResvNameID++
			if l.Confirmation == id {
				same++
			}
		}
		l, ok = byConf[id]
		if match(l, ok, arr) {
			c.ByConfirmation++
		}
	}

	switch setting {
	case ResvNameID, Confirmation:
		c.Setting, c.Column = setting, setting
	default:
		c.Column = Confirmation
		if n, k := c.ByResvNameID-same, c.ByConfirmation-same; n >= minMatches && n >= ratio*k {
			c.Warning = fmt.Sprintf("the posted reservation IDs are in RESV_NAME_ID (%d), not CONFIRMATION_NO (%d of %d), although the PMSID is the V5 confirmation: CONFIRMATION_NO is used; check the export, or choose RESV_NAME_ID on Reservation tracking (Match by)",
				c.ByResvNameID, c.ByConfirmation, c.Posted)
		}
	}
	if c.Posted > 0 && c.Found() == 0 && c.Warning == "" {
		c.Warning = fmt.Sprintf("none of the %d posted reservations is in the file by %s (another hotel's file, or an old one?)", c.Posted, c.Column)
	}
	return c
}
