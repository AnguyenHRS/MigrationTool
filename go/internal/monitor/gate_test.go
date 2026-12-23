package monitor

import (
	"slices"
	"strings"
	"testing"
	"time"

	"oxi2ohip/internal/store"
)

var (
	postAt    = time.Date(2026, 11, 9, 9, 0, 0, 0, time.UTC)
	extractAt = time.Date(2026, 11, 9, 8, 0, 0, 0, time.UTC)
	readAt    = "2026-11-09T10:00:00Z"
)

// passingGate is an input every check passes.
func passingGate() GateInput {
	return GateInput{
		Tracking: &Tracking{
			Summary: Summary{Posted: 3},
			Rows:    []Row{},
			Ranges:  []store.ReadbackRange{{From: "2026-11-09", To: "2027-11-09", ReadAt: readAt}},
		},
		Availability: &AvailabilityResult{
			Summary: AvailabilitySummary{Cells: 10, Same: 10},
			Ranges:  []store.AvailabilityRange{{From: "2026-11-09", To: "2027-11-09", ReadAt: readAt}},
		},
		Balance:          &Balance{Cells: []CellBalance{}, V5Check: &V5Check{Cells: 10, Explained: 10}},
		CombineShares:    true,
		CancellationSync: true,
		LastPost:         postAt,
		ExtractTime:      extractAt,
		Ledgers:          passingLedgers(),
		InHouse:          passingInHouse(),
	}
}

func failing(r GateResult) []string {
	var out []string
	for _, c := range r.Checks {
		if !c.Pass {
			out = append(out, c.ID)
		}
	}
	return out
}

func TestGatePasses(t *testing.T) {
	r := Gate(passingGate())
	if !r.Complete || len(failing(r)) != 0 {
		t.Fatalf("want complete, failing %v: %+v", failing(r), r.Checks)
	}
	if len(r.Checks) != 7 {
		t.Fatalf("want 7 checks, got %d", len(r.Checks))
	}
}

// Each check failing alone blocks the gate.
func TestGateEachCheckBlocks(t *testing.T) {
	cases := []struct {
		name  string
		check string
		edit  func(*GateInput)
	}{
		{"not posted", CheckPosted, func(in *GateInput) {
			in.Tracking.Rows = []Row{{Kind: KindMissing, V5ID: "1"}}
		}},
		{"share not joined", CheckPosted, func(in *GateInput) {
			in.Tracking.Rows = []Row{{Kind: KindShare, V5ID: "2"}}
		}},
		{"remainder", CheckExplains, func(in *GateInput) {
			in.Balance.V5Check = &V5Check{Cells: 10, Explained: 9, Remainder: 1}
		}},
		{"no room type report", CheckExplains, func(in *GateInput) { in.Balance.V5Check = nil }},
		{"not explained", CheckMatches, func(in *GateInput) {
			in.Balance.NotExplained = 1
			in.Balance.Cells = []CellBalance{{Night: "2026-11-10", RoomType: "DXK", Diff: 1, Causes: map[string]int{}, NotExplained: 1}}
		}},
		{"hotel-level cause", CheckMatches, func(in *GateInput) {
			in.Balance.Cells = []CellBalance{{Night: "2026-11-10", RoomType: "DXK", Diff: 2, Causes: map[string]int{CauseOverbooking: 2}}}
		}},
		{"reservation not left out", CheckMatches, func(in *GateInput) {
			in.Balance.Cells = []CellBalance{{Night: "2026-11-10", RoomType: "DXK", Diff: -1, Causes: map[string]int{CauseRoomType: -1}}}
			in.Balance.Reservations = []BalanceReservation{{Cause: CauseRoomType, V5ID: "9",
				Effects: []Effect{{RoomType: "DXK", From: "2026-11-10", To: "2026-11-10", Delta: -1}}}}
		}},
		{"unmapped", CheckMatches, func(in *GateInput) { in.Availability.Summary.Unmapped = 1 }},
		{"unread night", CheckMatches, func(in *GateInput) { in.Availability.Summary.NotRead = 3 }},
		{"read before the last post", CheckFresh, func(in *GateInput) { in.LastPost = time.Date(2026, 11, 9, 11, 0, 0, 0, time.UTC) }},
		{"read before the extract", CheckFresh, func(in *GateInput) { in.ExtractTime = time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC) }},
		{"availability never read", CheckFresh, func(in *GateInput) { in.Availability.Ranges = nil }},
		{"availability read stale", CheckFresh, func(in *GateInput) {
			in.Availability.Ranges = []store.AvailabilityRange{{ReadAt: "2026-11-09T08:30:00Z"}}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := passingGate()
			tc.edit(&in)
			r := Gate(in)
			if r.Complete {
				t.Fatal("gate passed")
			}
			if f := failing(r); len(f) != 1 || f[0] != tc.check {
				t.Fatalf("want only %s failing, got %v: %+v", tc.check, f, r.Checks)
			}
		})
	}
}

// Without the extract there is neither a posted count nor a reservation read time.
func TestGateNoExtract(t *testing.T) {
	in := passingGate()
	in.Tracking = nil
	if f := failing(Gate(in)); len(f) != 2 || f[0] != CheckPosted || f[1] != CheckFresh {
		t.Fatalf("want posted and fresh failing, got %v", f)
	}
}

// A reservation left out on purpose neither counts as not posted nor as an availability
// mismatch, and is listed with its reason.
func TestGateLeftOutDoesNotBlock(t *testing.T) {
	in := passingGate()
	in.Tracking.Rows = []Row{{Kind: KindMissing, V5ID: "7"}}
	in.Balance.Cells = []CellBalance{
		{Night: "2026-11-10", RoomType: "DXK", Diff: 1, Causes: map[string]int{CauseMissing: 1}},
		{Night: "2026-11-11", RoomType: "DXK", Diff: 1, Causes: map[string]int{CauseMissing: 1}},
	}
	in.Balance.Reservations = []BalanceReservation{{Cause: CauseMissing, V5ID: "7",
		Effects: []Effect{{RoomType: "DXK", From: "2026-11-10", To: "2026-11-11", Delta: 1}}}}
	in.LeftOut = []LeftOut{{Kind: LeftIgnore, V5ID: "7", File: "r7.xml", Reason: "departs on the business date; no day-use rate set"}}
	r := Gate(in)
	if !r.Complete {
		t.Fatalf("left-out record blocked: %+v", r.Checks)
	}
	if len(r.LeftOut) != 1 || r.LeftOut[0].Reason == "" {
		t.Fatalf("left-out list: %+v", r.LeftOut)
	}
	if d := r.Checks[2].Detail; !strings.Contains(d, "2 room nights of difference from records left out on purpose") {
		t.Fatalf("matches detail: %s", d)
	}
	// Another reservation with the same cause in the same cell still blocks.
	in.Balance.Cells[0].Causes[CauseMissing] = 2
	in.Balance.Cells[0].Diff = 2
	if Gate(in).Complete {
		t.Fatal("a second, not left-out reservation in the cell passed")
	}
}

// With a post option off, its share and cancelled rows are not sent by choice.
func TestGateNotSentByChoice(t *testing.T) {
	in := passingGate()
	in.Tracking.Rows = []Row{{Kind: KindShare, V5ID: "5"}, {Kind: KindCancelled, V5ID: "6"}}
	if Gate(in).Complete {
		t.Fatal("share not joined passed with Combine shares on")
	}
	in.CombineShares, in.CancellationSync = false, false
	r := Gate(in)
	if !r.Complete {
		t.Fatalf("by-choice rows blocked: %+v", r.Checks)
	}
	if len(r.LeftOut) != 2 || r.LeftOut[0].Kind != LeftByChoice || r.LeftOut[1].Kind != LeftByChoice {
		t.Fatalf("left-out list: %+v", r.LeftOut)
	}
}

// The fifth check (phase 21d): any job that is not done blocks; no store or an empty count passes.
func TestGateOpenSteps(t *testing.T) {
	cases := []struct {
		name   string
		open   map[string]map[string]int
		pass   bool
		detail string
	}{
		{"no job store", nil, true, "No job store yet."},
		{"nothing open", map[string]map[string]int{}, true, "Every step in the job store is done."},
		{"zero counts", map[string]map[string]int{"Block link": {"Waiting": 0}}, true, "Every step in the job store is done."},
		{"open steps", map[string]map[string]int{"Block link": {"Waiting": 2}, "Routing": {"Failed": 1}, "Create": {"Not started": 1}},
			false, "4 steps not done: 2 Block link waiting, 1 Create not started, 1 Routing failed."},
		{"one open", map[string]map[string]int{"Check-in": {"Unfinished": 1}}, false, "1 step not done: 1 Check-in unfinished."},
		{"store unreadable", nil, false, "The job store could not be read: file is not a database"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := passingGate()
			in.OpenSteps = tc.open
			if tc.name == "store unreadable" {
				in.OpenStepsError = "file is not a database"
			}
			r := Gate(in)
			c := r.Checks[slices.IndexFunc(r.Checks, func(c GateCheck) bool { return c.ID == CheckOpen })]
			if c.Label != "No open steps" || c.Link != LinkOpen {
				t.Fatalf("open check %+v", c)
			}
			if c.Pass != tc.pass || r.Complete != tc.pass || c.Detail != tc.detail {
				t.Fatalf("pass %v complete %v detail %q, want %v %q", c.Pass, r.Complete, c.Detail, tc.pass, tc.detail)
			}
			if !tc.pass {
				if f := failing(r); len(f) != 1 || f[0] != CheckOpen {
					t.Fatalf("want only open failing, got %v", f)
				}
			}
		})
	}
}
