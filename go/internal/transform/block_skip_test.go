package transform

import (
	"encoding/json"
	"strings"
	"testing"
)

// skipStatuses is a block status list with OPERA's room status types, as HRSSG answers it
// (UAT 2026-11-19): CXL Cancel, LOS Lost, RGT Refused.
const skipStatuses = `{"items": [
	{"code": "ACT", "description": "", "group": "Actual"},
	{"code": "CXL", "description": "", "group": "Cancel"},
	{"code": "DEF", "description": "", "group": "DeductInv", "next": ["ACT", "CXL", "LOS", "RGT"]},
	{"code": "INQ", "description": "", "group": "Inquiry", "next": ["TEN", "DEF", "CXL", "LOS", "RGT"]},
	{"code": "LOS", "description": "", "group": "Lost"},
	{"code": "RGT", "description": "", "group": "Refused"},
	{"code": "TEN", "description": "", "group": "NonDeductInv", "next": ["DEF", "ACT"]}
], "list": "blockStatuses", "source": "cloud"}`

// TestBlockSkipCancelLostRefused: a V5 block whose status is cancelled, lost or refused in
// OPERA Cloud is not migrated (phase 28b): no body, a warning, no error.
func TestBlockSkipCancelLostRefused(t *testing.T) {
	opt := flowOptions(t, skipStatuses)
	for _, c := range []struct{ v5, want string }{
		{"CXL", "is Cancel in OPERA Cloud (CXL): not migrated"},
		{"LOS", "is Lost in OPERA Cloud (LOS): not migrated"},
		{"RGT", "is Refused in OPERA Cloud (RGT): not migrated"},
	} {
		x := minimalBlock()
		x.BookingStatus = c.v5
		b, ps := Block(x, opt)
		if b != nil || HasErrors(ps) || len(ps) != 1 || ps[0].Severity != SeverityWarning || !strings.Contains(ps[0].Problem, c.want) {
			t.Errorf("%s: body %v, problems %+v", c.v5, b != nil, ps)
		}
		if why, skip := BlockSkipped(x, opt); !skip || !strings.Contains(why, c.want) {
			t.Errorf("%s: BlockSkipped = %q, %v", c.v5, why, skip)
		}
	}
	// A block that holds business is posted.
	x := minimalBlock()
	if b, ps := Block(x, opt); b == nil || HasErrors(ps) {
		t.Errorf("DEF: body %v, problems %+v", b != nil, ps)
	}
	if _, skip := BlockSkipped(x, opt); skip {
		t.Error("DEF skipped")
	}
}

// TestBlockSkipNeedsNoType: nothing after the skip is resolved for a cancelled block (no
// reservation type, no path), so a start status without a type is no error for it.
func TestBlockSkipNeedsNoType(t *testing.T) {
	opt := flowOptions(t, skipStatuses)
	opt.StartStatus = "ZZZ" // no type, no way in the flow
	x := minimalBlock()
	if _, ps := Block(x, opt); !HasErrors(ps) {
		t.Fatal("the test needs a start status that fails for a block that is posted")
	}
	x.BookingStatus = "CXL"
	if _, ps := Block(x, opt); HasErrors(ps) {
		t.Errorf("problems %+v", ps)
	}
}

// TestBlockSkipNoCatalogue: without the statuses' types nothing is skipped, as before 28b.
func TestBlockSkipNoCatalogue(t *testing.T) {
	x := minimalBlock()
	x.BookingStatus = "CXL"
	opt := blockOptions(t)
	if _, skip := BlockSkipped(x, opt); skip {
		t.Error("skipped without the statuses' types")
	}
	opt.Resolver.Catalogue = nil
	if _, skip := BlockSkipped(x, opt); skip {
		t.Error("skipped without a catalogue")
	}
}

// TestBlockDeducts: only DeductInv and Actual statuses take house rooms; without the type
// the block counts as deducting, as before.
func TestBlockDeducts(t *testing.T) {
	opt := flowOptions(t, skipStatuses)
	for _, c := range []struct {
		v5             string
		deducts, known bool
	}{
		{"DEF", true, true}, {"ACT", true, true}, {"INQ", false, true}, {"TEN", false, true}, {"CXL", false, true},
	} {
		x := minimalBlock()
		x.BookingStatus = c.v5
		if status, deducts, known := BlockDeducts(x, opt); deducts != c.deducts || known != c.known || status != c.v5 {
			t.Errorf("%s: status %q deducts %v known %v", c.v5, status, deducts, known)
		}
	}
	x := minimalBlock()
	x.BookingStatus = "INQ"
	opt.Resolver.Catalogue = nil
	if _, deducts, known := BlockDeducts(x, opt); !deducts || known {
		t.Errorf("no catalogue: deducts %v known %v, want counted as before", deducts, known)
	}
}

// TestReservationOfSkippedBlock: the reservation of a block that is not migrated is posted
// without reservationBlock, with a warning that names the block.
func TestReservationOfSkippedBlock(t *testing.T) {
	x := minimalReservation()
	x.RoomStays[0].InventoryBlockCode = "TST130626X"
	opt := goldenReservationOptions(t)
	opt.BlockID = func(string) string { return "159564" }
	opt.SkippedBlocks = map[string]string{"TST130626X": "V5 block status CXL is Cancel in OPERA Cloud (CXL): not migrated"}
	b, ps := Reservation(x, opt)
	if HasErrors(ps) {
		t.Fatal(ps)
	}
	raw, _ := json.Marshal(b)
	if strings.Contains(string(raw), "reservationBlock") {
		t.Errorf("block sent: %s", raw)
	}
	if !strings.Contains(problemText(ps), "block TST130626X is not migrated (V5 block status CXL") {
		t.Errorf("problems %+v", ps)
	}
}
