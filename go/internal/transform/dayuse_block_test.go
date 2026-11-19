package transform

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/oxi"
)

// Phase 27c: a V5 block of 0 days (header only: no grid, no rate code) is posted with
// startDate = endDate, and a day use is linked to its block like any reservation, also on the
// end date of a block with nights (decisions.md 2026-11-18). The block files in
// testdata/dayuse are simulated on the PSMCQ structure with HRSSG UAT codes.

func dayUseBlock(t *testing.T, name string) *oxi.Block {
	t.Helper()
	f, err := oxi.ParseFile(filepath.Join(dayUseDir, name))
	if err != nil {
		t.Fatal(err)
	}
	if f.Block == nil {
		t.Fatalf("%s is not a block", name)
	}
	return f.Block
}

func dayUseBlockOptions(t *testing.T) BlockOptions {
	t.Helper()
	return BlockOptions{Resolver: dayUseOptions(t).Resolver, HotelID: "HRSSG", BusinessDate: "2026-12-01"}
}

func blockSpan(t *testing.T, b *BlockBody) DateSpan {
	t.Helper()
	if b == nil || len(b.Blocks.BlockInfo) != 1 {
		t.Fatalf("block body %+v", b)
	}
	return b.Blocks.BlockInfo[0].Block.BlockDetails.TimeSpan
}

// TestDayUseBlockZeroDays: the zero-day block is posted on its one day, without a grid.
func TestDayUseBlockZeroDays(t *testing.T) {
	b, ps := Block(dayUseBlock(t, "block-zeroday.xml"), dayUseBlockOptions(t))
	if HasErrors(ps) {
		t.Fatalf("problems %+v", ps)
	}
	if s := blockSpan(t, b); s.StartDate != "2026-12-10" || s.EndDate != "2026-12-10" {
		t.Errorf("block dates %+v, want 2026-12-10 = 2026-12-10", s)
	}
	if len(b.Grid) != 0 || len(b.GridRooms()) != 0 {
		t.Errorf("grid %+v, want none", b.Grid)
	}
	if d := b.Blocks.BlockInfo[0].Block.BlockDetails; d.BlockCode != "DMU101226X" || d.MarketCode == nil || d.SourceOfSale == nil {
		t.Errorf("header %+v", d)
	}
}

// TestDayUseBlockPast: a zero-day block is past only when its day is before the business date.
func TestDayUseBlockPast(t *testing.T) {
	x := dayUseBlock(t, "block-zeroday.xml")
	opt := dayUseBlockOptions(t)
	opt.BusinessDate = "2026-12-10"
	if b, ps := Block(x, opt); b == nil || HasErrors(ps) {
		t.Errorf("on the business date: body %v, problems %+v", b != nil, ps)
	}
	opt.BusinessDate = "2026-12-11"
	b, ps := Block(x, opt)
	if b != nil || !dayUseProblem(ps, SeverityWarning, "block ended on 2026-12-10, before the business date 2026-12-11") {
		t.Errorf("day after: body %v, problems %+v", b != nil, ps)
	}
}

// TestDayUseBlockNoRate: a zero-day block without a rate code leaves it out with a warning
// (never sent empty); a block with nights without one stays an error. Grid rows on a zero-day
// block are left out with a warning.
func TestDayUseBlockNoRate(t *testing.T) {
	x := dayUseBlock(t, "block-zeroday.xml")
	b, ps := Block(x, dayUseBlockOptions(t))
	if HasErrors(ps) || !dayUseProblem(ps, SeverityWarning, "zero-day block has no rate code: left out") {
		t.Fatalf("problems %+v", ps)
	}
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "ratePlanCode") {
		t.Errorf("body carries a rate code: %s", raw)
	}

	nights := *x
	nights.TimeSpan = &oxi.TimeSpan{StartTime: "2026-12-10", NumberOfTimeUnits: "1"}
	if _, ps := Block(&nights, dayUseBlockOptions(t)); !dayUseProblem(ps, SeverityError, "block has no rate code") {
		t.Errorf("block with nights: %+v", ps)
	}

	withGrid := *x
	withGrid.Grid = []oxi.BlockGridRow{{RoomType: "DXKB", Rooms: "1", Date: "2026-12-10"}}
	b, ps = Block(&withGrid, dayUseBlockOptions(t))
	if HasErrors(ps) || len(b.Grid) != 0 || !dayUseProblem(ps, SeverityWarning, "zero-day block: room grid left out") {
		t.Errorf("zero-day grid rows: grid %+v, problems %+v", b.Grid, ps)
	}

	// a rate code that is there still goes through the mapping (unmapped = error)
	withRate := *x
	withRate.RateCodes = []oxi.BlockRateCode{{RateCode: "NOSUCHRATE", Primary: "1"}}
	if _, ps := Block(&withRate, dayUseBlockOptions(t)); !HasErrors(ps) {
		t.Errorf("unmapped rate on a zero-day block: %+v", ps)
	}
}

// TestDayUseLinkedAtCreate: a day use whose block is in the cloud carries it on its one room
// rate; a block not there yet gives no block on the body (linked later).
func TestDayUseLinkedAtCreate(t *testing.T) {
	x := dayUseFile(t, "dayuse-pm-block.xml")
	opt := dayUseOptions(t)
	opt.BlockID = func(code string) string {
		if code == "DMU101226X" {
			return "162400"
		}
		return ""
	}
	b, ps := Reservation(x, opt)
	if HasErrors(ps) {
		t.Fatalf("problems %+v", ps)
	}
	rr := checkDayUse(t, b, "2026-12-10", 0)
	if rr.ReservationBlock == nil || len(rr.ReservationBlock.BlockIDList) != 1 ||
		rr.ReservationBlock.BlockIDList[0] != (IDRef{ID: "162400", Type: "Block"}) {
		t.Errorf("reservationBlock %+v, want block 162400", rr.ReservationBlock)
	}

	opt.BlockID = func(string) string { return "" }
	b, _ = Reservation(x, opt)
	if rr := checkDayUse(t, b, "2026-12-10", 0); rr.ReservationBlock != nil {
		t.Errorf("block not in the cloud: reservationBlock %+v", rr.ReservationBlock)
	}
}

// TestDayUseOnBlockEndDate: a room day use on the end date of a block with nights is linked
// to it on that day.
func TestDayUseOnBlockEndDate(t *testing.T) {
	blk, ps := Block(dayUseBlock(t, "block-nights.xml"), dayUseBlockOptions(t))
	if HasErrors(ps) {
		t.Fatalf("block problems %+v", ps)
	}
	if s := blockSpan(t, blk); s.StartDate != "2026-12-08" || s.EndDate != "2026-12-10" {
		t.Errorf("block dates %+v", s)
	}
	if len(blk.Grid) != 1 || blk.Grid[0].RoomType != "DXKB" || len(blk.Grid[0].AllocationGridDates[0].RoomAllocationInfo) != 2 {
		t.Errorf("grid %+v, want DXKB on two nights", blk.Grid)
	}

	opt := dayUseOptions(t)
	opt.BlockID = func(string) string { return "162401" }
	b, ps := Reservation(dayUseFile(t, "dayuse-room-block.xml"), opt)
	if HasErrors(ps) {
		t.Fatalf("problems %+v", ps)
	}
	rr := checkDayUse(t, b, "2026-12-10", 150)
	if rr.ReservationBlock == nil || rr.ReservationBlock.BlockIDList[0].ID != "162401" {
		t.Errorf("reservationBlock %+v, want block 162401", rr.ReservationBlock)
	}
}
