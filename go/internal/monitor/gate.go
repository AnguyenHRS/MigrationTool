package monitor

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The completion gate of Step 6 Verify (phase 20h, decisions.md 2026-11-07): a hotel's
// migration is complete when every future reservation is posted, the V5 future reservations
// extract explains the V5 availability report, OPERA Cloud's availability matches V5's, and the
// OPERA Cloud read is newer than the last post and the extract. Records left out on purpose
// (Ignore, superseded, shares of 3+ legs, not sent by choice) do not block: they are listed
// apart with their reason, and a room night of difference they cause is not a mismatch (user
// decision 2026-11-09). The money (phase 62c, F-06): each ledger is compared with its V5 report
// after its last posting, or marked not used. The guests in house are the last check (phase 62g,
// gate_inhouse.go). Pure: the UI reads the files, the
// store and the monitors' results.

// Gate check IDs, in the order they are shown.
const (
	CheckPosted   = "posted"
	CheckExplains = "explains"
	CheckMatches  = "matches"
	CheckFresh    = "fresh"
	CheckOpen     = "open"    // phase 21d
	CheckLedgers  = "ledgers" // phase 62c
	CheckInHouse  = "inHouse" // phase 62g
)

// Left-out kinds.
const (
	LeftIgnore     = "ignore"     // nothing in the file can be migrated (past stay, due-out without a day-use rate, …)
	LeftSuperseded = "superseded" // an older message of a reservation whose newest message is posted
	LeftShare3     = "share3"     // a share of 3+ legs (out of scope, 18f)
	LeftByChoice   = "byChoice"   // not sent by choice (Update changed records = No, a post option off)
)

// LeftOut is a record left out on purpose, with its reason.
type LeftOut struct {
	Kind   string `json:"kind"`
	V5ID   string `json:"v5Id"`
	File   string `json:"file,omitempty"`
	Reason string `json:"reason"`
}

// GateInput is what the gate reads. A nil result means its input was not chosen.
type GateInput struct {
	Tracking     *Tracking
	Availability *AvailabilityResult
	Balance      *Balance
	LeftOut      []LeftOut
	// The post options of the hotel: with one off, what it would have sent is not sent by choice.
	CombineShares    bool
	CancellationSync bool
	LastPost         time.Time // the last live post (zero: never posted)
	ExtractTime      time.Time // the extract file's modification time
	// OpenSteps counts the job store's jobs that are not done, per kind and status
	// (report.OpenCounts); nil when the hotel has no job store yet.
	OpenSteps map[string]map[string]int
	// OpenStepsError is set when the store exists but cannot be read: the check then fails.
	OpenStepsError string
	// Ledgers are the guest, deposit and AR ledger (phase 62c); LedgersError is set when the job
	// store cannot be read, so what was posted is not known: the check then fails.
	Ledgers      []LedgerState
	LedgersError string
	// InHouse are the guests in house (phase 62g).
	InHouse InHouseState
}

// GateCheck is one line of Verify.
type GateCheck struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Pass   bool   `json:"pass"`
	Detail string `json:"detail"`
	Link   string `json:"link,omitempty"` // tracking, availability or a step link (post, map, check)
}

// GateResult is the whole gate.
type GateResult struct {
	Checks  []GateCheck `json:"checks"`
	LeftOut []LeftOut   `json:"leftOut"`
	// Ledgers are the outcomes of GateInput.Ledgers, in the same order.
	Ledgers  []LedgerCheck `json:"ledgers"`
	Complete bool          `json:"complete"`
}

// Links of the gate besides the step links.
const (
	LinkTracking     = "tracking"
	LinkAvailability = "availability"
	LinkOpen         = "open"    // the open steps list (phase 21d)
	LinkLedgers      = "ledgers" // the ledgers' screens (phase 62c)
	LinkInHouse      = "inhouse" // Reservation tracking, In-house reservations (phase 62g)
)

// Gate decides whether the migration is complete.
func Gate(in GateInput) GateResult {
	left := leftOutList(in)
	byID := map[string]bool{}
	for _, l := range left {
		if l.V5ID != "" {
			byID[l.V5ID] = true
		}
	}
	ledgers := decideLedgers(in)
	r := GateResult{LeftOut: left, Ledgers: ledgers, Checks: []GateCheck{
		postedCheck(in, byID), explainsCheck(in), matchesCheck(in, byID), freshCheck(in), openCheck(in), ledgersCheck(in, ledgers), inHouseCheck(in),
	}}
	r.Complete = true
	for _, c := range r.Checks {
		r.Complete = r.Complete && c.Pass
	}
	return r
}

// leftOutList adds the tracking rows a post option left out by choice, then sorts the list.
func leftOutList(in GateInput) []LeftOut {
	out := append([]LeftOut{}, in.LeftOut...)
	seen := map[string]bool{}
	for _, l := range out {
		seen[l.Kind+"\x00"+l.V5ID] = true
	}
	if in.Tracking != nil {
		for _, row := range in.Tracking.Rows {
			var reason string
			switch {
			case row.Kind == KindShare && !in.CombineShares:
				reason = "share not joined: Combine shares is off in Step 4 Review"
			case row.Kind == KindCancelled && !in.CancellationSync:
				reason = "cancelled in V5, not cancelled: Cancellation sync is off in Step 4 Review"
			default:
				continue
			}
			if row.V5ID == "" || seen[LeftByChoice+"\x00"+row.V5ID] {
				continue
			}
			seen[LeftByChoice+"\x00"+row.V5ID] = true
			out = append(out, LeftOut{Kind: LeftByChoice, V5ID: row.V5ID, Reason: reason})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].V5ID < out[j].V5ID
	})
	return out
}

func postedCheck(in GateInput, left map[string]bool) GateCheck {
	c := GateCheck{ID: CheckPosted, Label: "All future reservations posted", Link: LinkTracking}
	if in.Tracking == nil {
		c.Detail = "Choose the V5 future reservations extract in Reservation tracking."
		return c
	}
	missing, shares := 0, 0
	for _, row := range in.Tracking.Rows {
		if left[row.V5ID] {
			continue
		}
		switch row.Kind {
		case KindMissing:
			missing++
		case KindShare:
			shares++
		}
	}
	if missing == 0 && shares == 0 {
		c.Pass = true
		c.Detail = fmt.Sprintf("%d reservations of the extract are in OPERA Cloud.", in.Tracking.Summary.Posted)
		return c
	}
	c.Detail = joinCounts([]count{{missing, "reservation not posted", "reservations not posted"},
		{shares, "share not joined", "shares not joined"}}) + "."
	return c
}

func explainsCheck(in GateInput) GateCheck {
	c := GateCheck{ID: CheckExplains, Label: "Every V5 booking found in the extract file", Link: LinkAvailability}
	switch {
	case in.Availability == nil:
		c.Detail = "Choose the V5 availability report in Availability balance."
	case in.Balance == nil:
		c.Detail = "Add the V5 future reservations extract in Availability balance."
	case in.Balance.V5Check == nil:
		c.Detail = "Add the V5 Room Type report in Availability balance: the rooms per room type are needed."
	case in.Balance.V5Check.Remainder != 0:
		// A negative remainder: V5 counts a booking the extract does not have; positive: the
		// extract has a booking the V5 report does not count.
		missing, more := 0, 0
		for _, row := range in.Balance.V5Check.Rows {
			if row.Remainder < 0 {
				missing -= row.Remainder
			} else {
				more += row.Remainder
			}
		}
		c.Detail = joinCounts([]count{
			{missing, "room night not found in the extract file", "room nights not found in the extract file"},
			{more, "room night more in the extract file than in the V5 report", "room nights more in the extract file than in the V5 report"},
		}) + fmt.Sprintf(" (%d of %d room type nights found).", in.Balance.V5Check.Explained, in.Balance.V5Check.Cells)
	default:
		c.Pass = true
		c.Detail = fmt.Sprintf("All %d V5 room type nights found in the extract file.", in.Balance.V5Check.Cells)
	}
	return c
}

func matchesCheck(in GateInput, left map[string]bool) GateCheck {
	c := GateCheck{ID: CheckMatches, Label: "OPERA Cloud availability matches V5", Link: LinkAvailability}
	if in.Availability == nil || in.Balance == nil {
		c.Detail = "Choose the V5 availability report and the extract in Availability balance."
		return c
	}
	s := in.Availability.Summary
	// The effect of the records left out on purpose, per cell and cause.
	type cell struct{ t, n string }
	leftEffect := map[cell]map[string]int{}
	for _, r := range in.Balance.Reservations {
		if r.V5ID == "" || !left[r.V5ID] {
			continue
		}
		for _, e := range r.Effects {
			for n := e.From; n != "" && n <= e.To; n = nextDay(n) {
				k := cell{e.RoomType, n}
				if leftEffect[k] == nil {
					leftEffect[k] = map[string]int{}
				}
				leftEffect[k][r.Cause] += e.Delta
			}
		}
	}
	other, byLeft := 0, 0
	for _, cb := range in.Balance.Cells {
		le := leftEffect[cell{cb.RoomType, cb.Night}]
		for cause, d := range cb.Causes {
			rest := d - le[cause]
			other += abs(rest)
			byLeft += abs(d - rest)
		}
	}
	other += in.Balance.NotExplained
	if s.Unmapped == 0 && s.NotRead == 0 && other == 0 {
		c.Pass = true
		c.Detail = fmt.Sprintf("%d room type nights compared.", s.Cells)
		if byLeft > 0 {
			c.Detail += fmt.Sprintf(" %s of difference from records left out on purpose.", plural(byLeft, "room night", "room nights"))
		}
		return c
	}
	c.Detail = joinCounts([]count{
		{other, "room night under a cause other than a record left out on purpose", "room nights under causes other than records left out on purpose"},
		{s.Unmapped, "V5 room type without a cloud room type", "V5 room types without a cloud room type"},
		{s.NotRead, "room type night not read back", "room type nights not read back"},
	}) + "."
	return c
}

func freshCheck(in GateInput) GateCheck {
	c := GateCheck{ID: CheckFresh, Label: "OPERA Cloud read after the last post and the extract", Link: LinkTracking}
	var resRead, availRead time.Time
	if in.Tracking != nil {
		for _, r := range in.Tracking.Ranges {
			resRead = later(resRead, r.ReadAt)
		}
	}
	if in.Availability != nil {
		for _, r := range in.Availability.Ranges {
			availRead = later(availRead, r.ReadAt)
		}
	}
	after := in.LastPost
	if in.ExtractTime.After(after) {
		after = in.ExtractTime
	}
	var problems []string
	for _, x := range []struct {
		what string
		at   time.Time
	}{{"reservations", resRead}, {"availability", availRead}} {
		switch {
		case x.at.IsZero():
			problems = append(problems, "OPERA Cloud "+x.what+" never read back")
		case !x.at.After(after):
			why := "the last post"
			if in.ExtractTime.After(in.LastPost) {
				why = "the extract"
			}
			problems = append(problems, "OPERA Cloud "+x.what+" read before "+why)
		}
	}
	if len(problems) == 0 {
		c.Pass = true
		c.Detail = "Reservations read " + resRead.Local().Format("02 Jan 15:04") + ", availability read " + availRead.Local().Format("02 Jan 15:04") + "."
		return c
	}
	c.Detail = joinStrings(problems) + ": Read back again."
	return c
}

// later returns the later of t and the RFC 3339 time s (t when s does not parse).
func later(t time.Time, s string) time.Time {
	v, err := time.Parse(time.RFC3339Nano, s)
	if err != nil || !v.After(t) {
		return t
	}
	return v
}

// openCheck passes only when every job of the store is done (phase 21d, user decision
// 2026-11-13): a job of a step no longer needed blocks too, since the store cannot tell it apart;
// a post or a manual resolve clears it.
func openCheck(in GateInput) GateCheck {
	c := GateCheck{ID: CheckOpen, Label: "No open steps", Link: LinkOpen}
	if in.OpenStepsError != "" {
		c.Detail = "The job store could not be read: " + in.OpenStepsError
		return c
	}
	type part struct {
		label string
		n     int
	}
	var parts []part
	total := 0
	for kind, byStatus := range in.OpenSteps {
		for status, n := range byStatus {
			if n > 0 {
				parts = append(parts, part{kind + " " + strings.ToLower(status), n})
				total += n
			}
		}
	}
	if total == 0 {
		c.Pass = true
		c.Detail = "Every step in the job store is done."
		if in.OpenSteps == nil {
			c.Detail = "No job store yet."
		}
		return c
	}
	sort.Slice(parts, func(i, j int) bool {
		if parts[i].n != parts[j].n {
			return parts[i].n > parts[j].n
		}
		return parts[i].label < parts[j].label
	})
	list := make([]string, len(parts))
	for i, p := range parts {
		list[i] = strconv.Itoa(p.n) + " " + p.label
	}
	c.Detail = plural(total, "step not done", "steps not done") + ": " + strings.Join(list, ", ") + "."
	return c
}

type count struct {
	n          int
	one, other string
}

func joinCounts(cs []count) string {
	var parts []string
	for _, c := range cs {
		if c.n > 0 {
			parts = append(parts, plural(c.n, c.one, c.other))
		}
	}
	return joinStrings(parts)
}

func joinStrings(parts []string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += "; "
		}
		out += p
	}
	return out
}

func plural(n int, one, other string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + other
}
