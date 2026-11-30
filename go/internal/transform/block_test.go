package transform

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"oxi2ohip/internal/oxi"
)

// minimalBlock is a valid two-night block with AJM codes (the shared mapping and the
// reference catalogue resolve them).
func minimalBlock() *oxi.Block {
	row := func(date, rt, rooms string) oxi.BlockGridRow {
		return oxi.BlockGridRow{RoomType: rt, Rooms: rooms, Date: date, Sold: rooms, Rate1: "253", Rate2: "278", PickedUpOcc1: rooms}
	}
	return &oxi.Block{
		BlockType: "NONELASTIC", SubAllotment: "0",
		Code: "TST130626X", Name: "Test Group", BookingStatus: "DEF", ReservationType: "DBLK",
		TimeSpan:   &oxi.TimeSpan{StartTime: "2026-06-13", NumberOfTimeUnits: "2"},
		MarketCode: "OPRO", SourceCode: "OTA", CurrencyCode: "MYR", CutoffDays: "3", Owner: "ALL",
		RateCodes: []oxi.BlockRateCode{{RateCode: "OPRO15B", Primary: "1"}},
		Profiles: []oxi.Profile{
			{ProfileType: "GROUP", ResortProfileID: "1"},
			{ProfileType: "TRAVEL", ResortProfileID: "2"},
		},
		// Out of order on purpose: the grid is sorted by room type, then night.
		Grid: []oxi.BlockGridRow{row("2026-06-14", "SUAT", "2"), row("2026-06-13", "SUAT", "2"), row("2026-06-13", "SUAK", "4"), row("2026-06-14", "SUAK", "4")},
	}
}

func blockOptions(t *testing.T) BlockOptions {
	return BlockOptions{Resolver: goldenOptions(t).Resolver, HotelID: "AJM"}
}

func TestBlockMinimal(t *testing.T) {
	b, ps := Block(minimalBlock(), blockOptions(t))
	if len(ps) > 0 {
		t.Fatalf("problems: %+v", ps)
	}
	raw, _ := json.Marshal(b)
	item := b.Blocks.BlockInfo[0].Block
	d := item.BlockDetails
	if d.BlockCode != "TST130626X" || d.TimeSpan != (DateSpan{StartDate: "2026-06-13", EndDate: "2026-06-15"}) ||
		d.BlockStatus.BookingStatus.Status.Code != "INQ" || d.ReservationType.ReservationType != "TBLK" ||
		d.MarketCode.MarketCode != "OPRO" || d.SourceOfSale.SourceCode.SourceCode != "OTA" || d.BlockOrigin != "PMS" {
		t.Errorf("details %+v", d)
	}
	if r := item.ReservationDetails; *r.CutOffDays != 3 || r.InventoryControl != "NonElastic" || len(r.RatePlanCode) != 1 || !r.RatePlanCode[0].Primary {
		t.Errorf("reservation details %+v", r)
	}
	if p := item.BlockProfiles.BlockProfile; len(p) != 2 || p[0].BlockProfileType != "Group" || p[1].BlockProfileType != "Agent" || p[1].ProfileIDList[0].ID != "{{profile:2}}" || !p[0].Primary || !p[1].Primary {
		t.Errorf("profiles %+v", p)
	}
	// Created in the start status, then moved to the V5 status DEF (decisions.md 2026-10-20).
	if b.Next == nil || b.Next.From != "INQ" || b.Next.To != "DEF" || b.Next.ReservationType != "DBLK" || len(b.Next.Via) != 0 {
		t.Errorf("status change %+v", b.Next)
	}
	if strings.Contains(string(raw), "DEF") {
		t.Errorf("the create body carries the target status: %s", raw)
	}
	if o := item.BlockOwners.Owner; len(o) != 1 || o[0] != (BlockOwner{Hotel: CodeRef{Code: "AJM"}, OwnerCode: "ALL", Ownership: "Block", Primary: true}) {
		t.Errorf("owners %+v", o)
	}
	// The grid is not in the create body (postBlock ignores it) but in putBlockAllocation, one
	// night per entry in the shape OPERA Cloud applies (decisions.md 2026-10-22).
	if strings.Contains(string(raw), "roomAllocation") || strings.Contains(string(raw), "INITIAL") {
		t.Errorf("the create body carries the grid: %s", raw)
	}
	req := b.GridRequest("AJM", "42")
	if c := req.Criteria; c.BlockID != (BlockIDRef{ID: "42", IDContext: "OPERA", Type: "Block"}) || c.HotelID != "AJM" || c.GenericRoomType {
		t.Errorf("criteria %+v", c)
	}
	// Per room type: the RATES group (rates only) first, then the INITIAL rooms with rate {}
	// (phase 36c, proven on UAT 164611).
	var got, rates []string
	for _, rt := range req.Criteria.AllocationRoomTypes {
		if len(rt.AllocationGridDates) != 2 || rt.AllocationGridDates[0].Allocation != "RATES" || rt.AllocationGridDates[1].Allocation != "INITIAL" {
			t.Fatalf("%s groups %+v", rt.RoomType, rt.AllocationGridDates)
		}
		for _, n := range rt.AllocationGridDates[0].RoomAllocationInfo {
			if n.Start != n.End || n.Rate.TwoPerson == nil || n.Inventory.OnePerson != 0 {
				t.Errorf("rates night %+v", n)
			}
			rates = append(rates, rt.RoomType+"/"+n.Start)
		}
		for _, n := range rt.AllocationGridDates[1].RoomAllocationInfo {
			if n.Start != n.End || n.Inventory.ForceOverbook || n.Rate != (BlockGridRate{}) {
				t.Errorf("rooms night %+v", n)
			}
			got = append(got, fmt.Sprintf("%s/%s/%d", rt.RoomType, n.Start, n.Inventory.OnePerson))
		}
	}
	if strings.Join(got, " ") != "SUAK/2026-06-13/4 SUAK/2026-06-14/4 SUAT/2026-06-13/2 SUAT/2026-06-14/2" {
		t.Errorf("grid %v", got)
	}
	if strings.Join(rates, " ") != "SUAK/2026-06-13 SUAK/2026-06-14 SUAT/2026-06-13 SUAT/2026-06-14" {
		t.Errorf("rates %v", rates)
	}
	if r := b.GridRooms(); r["SUAK"]["2026-06-14"] != 4 || r["SUAT"]["2026-06-13"] != 2 || len(r) != 2 {
		t.Errorf("grid rooms %v", r)
	}
	// The V5 pickup is never sent: the linked reservations pick up (decisions.md 2026-10-20).
	gridRaw, _ := json.Marshal(req)
	for _, s := range []string{string(raw), string(gridRaw)} {
		if strings.Contains(s, `""`) || strings.Contains(strings.ToLower(s), "pick") {
			t.Errorf("body: %s", s)
		}
	}
}

// TestBlockGridHistory: nights and cut-off dates before the business date are left out of the
// grid (OPERA Cloud cannot allot the past), with a warning.
func TestBlockGridHistory(t *testing.T) {
	x := minimalBlock()
	for i := range x.Grid {
		x.Grid[i].CutoffDate = "2026-06-12"
	}
	x.Grid[0].CutoffDate = "2026-06-14" // night 2026-06-14 SUAT keeps its cut-off date
	opt := blockOptions(t)
	opt.BusinessDate = "2026-06-14"
	b, ps := Block(x, opt)
	if b == nil || HasErrors(ps) || findProblem(ps, "InventoryBlocks") == nil || findProblem(ps, "InventoryBlocks/InventoryBlock/mfCutoffDate") == nil {
		t.Fatalf("problems %+v", ps)
	}
	rooms := b.GridRooms()
	if _, ok := rooms["SUAK"]["2026-06-13"]; ok || rooms["SUAK"]["2026-06-14"] != 4 {
		t.Errorf("grid rooms %v", rooms)
	}
	for _, rt := range b.Grid {
		initial := rt.AllocationGridDates[len(rt.AllocationGridDates)-1] // after the RATES group
		for _, n := range initial.RoomAllocationInfo {
			want := ""
			if rt.RoomType == "SUAT" {
				want = "2026-06-14"
			}
			if n.Inventory.CutoffDate != want {
				t.Errorf("%s %s cut-off %q, want %q", rt.RoomType, n.Start, n.Inventory.CutoffDate, want)
			}
		}
	}
}

func TestBlockProblems(t *testing.T) {
	tests := []struct {
		name     string
		change   func(*oxi.Block)
		opt      func(*BlockOptions)
		field    string
		severity string
		noBody   bool
	}{
		{"no code", func(b *oxi.Block) { b.Code = " " }, nil, "inventoryBlockGroupingCode", SeverityError, true},
		{"no dates", func(b *oxi.Block) { b.TimeSpan = nil }, nil, "BlockTimeSpan", SeverityError, true},
		{"unmapped status", func(b *oxi.Block) { b.BookingStatus = "ZZZ" }, nil, "mfBookingStatus", SeverityError, false},
		{"unmapped room type", func(b *oxi.Block) { b.Grid[0].RoomType = "NOPE" }, nil, "InventoryBlocks/InventoryBlock[1]/inventoryCode", SeverityError, false},
		{"room type twice", func(b *oxi.Block) { b.Grid[1] = b.Grid[2] }, nil, "InventoryBlocks/InventoryBlock[3]", SeverityError, false},
		{"no grid (header only, phase 36a)", func(b *oxi.Block) { b.Grid = nil }, nil, "InventoryBlocks", SeverityWarning, false},
		{"no rate (left out, phase 36a)", func(b *oxi.Block) { b.RateCodes = nil }, nil, "AllotmentRateCodes", SeverityWarning, false},
		{"sub-block", func(b *oxi.Block) { b.SubAllotment = "1" }, nil, "@subAllotment", SeverityError, false},
		{"other block type", func(b *oxi.Block) { b.BlockType = "SELL" }, nil, "@mfBlockType", SeverityError, false},
		{"guest left out", func(b *oxi.Block) { b.Profiles[1].ProfileType = "GUEST" }, nil, "AssociatedProfiles/Profile[2]/@profileType", SeverityWarning, false},
		{"other reservation type", func(b *oxi.Block) { b.ReservationType = "TBLK" }, nil, "mfReservationType", SeverityWarning, false},
		{"booking type", func(b *oxi.Block) { b.BookingType = "GTOS" }, nil, "@mfBookingType", SeverityWarning, false},
		{"ended before the business date", nil, func(o *BlockOptions) { o.BusinessDate = "2026-06-15" }, "BlockTimeSpan", SeverityWarning, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			x, opt := minimalBlock(), blockOptions(t)
			if tc.change != nil {
				tc.change(x)
			}
			if tc.opt != nil {
				tc.opt(&opt)
			}
			b, ps := Block(x, opt)
			if pr := findProblem(ps, tc.field); pr == nil || pr.Severity != tc.severity || (b == nil) != tc.noBody {
				t.Errorf("body %v, problems %+v", b != nil, ps)
			}
		})
	}
	// A second profile of the same type is not primary (one primary per type).
	x := minimalBlock()
	x.Profiles = append(x.Profiles, oxi.Profile{ProfileType: "TRAVEL", ResortProfileID: "3"})
	if b, _ := Block(x, blockOptions(t)); b.Blocks.BlockInfo[0].Block.BlockProfiles.BlockProfile[2].Primary {
		t.Error("second agent profile is primary")
	}
	// The block type follows V5.
	x = minimalBlock()
	x.BlockType = "ELASTIC"
	if b, ps := Block(x, blockOptions(t)); HasErrors(ps) || b.Blocks.BlockInfo[0].Block.ReservationDetails.InventoryControl != "Elastic" {
		t.Errorf("elastic block: %+v", ps)
	}
	// A block already in the start status needs no status change.
	x = minimalBlock()
	x.BookingStatus = "INQ"
	if b, _ := Block(x, blockOptions(t)); b.Next != nil {
		t.Errorf("INQ block gets a status change %+v", b.Next)
	}
	// The last night on the business date still counts: the block runs over it (the night
	// before is left out of the grid with a warning).
	opt := blockOptions(t)
	opt.BusinessDate = "2026-06-14"
	if b, ps := Block(minimalBlock(), opt); b == nil || HasErrors(ps) || len(b.GridRooms()["SUAK"]) != 1 {
		t.Errorf("block over the business date: %v %+v", b != nil, ps)
	}
}

// TestBlockInHouse: a block running on the business date starts on it and keeps its V5 end,
// like an in-house reservation (decisions.md 2026-11-30); a block starting on or after the
// business date keeps its V5 start.
func TestBlockInHouse(t *testing.T) {
	opt := blockOptions(t)
	opt.BusinessDate = "2026-06-14"
	b, ps := Block(minimalBlock(), opt) // V5 2026-06-13..15
	if b == nil || HasErrors(ps) {
		t.Fatalf("problems %+v", ps)
	}
	if s := b.Blocks.BlockInfo[0].Block.BlockDetails.TimeSpan; s != (DateSpan{StartDate: "2026-06-14", EndDate: "2026-06-15"}) {
		t.Errorf("time span %+v", s)
	}
	if p := findProblem(ps, "BlockTimeSpan"); p == nil || p.Severity != SeverityWarning || !strings.Contains(p.Problem, "in-house block") {
		t.Errorf("no in-house warning: %+v", ps)
	}
	opt.BusinessDate = "2026-06-13"
	if b, ps = Block(minimalBlock(), opt); b.Blocks.BlockInfo[0].Block.BlockDetails.TimeSpan.StartDate != "2026-06-13" || findProblem(ps, "BlockTimeSpan") != nil {
		t.Errorf("block starting on the business date: %+v %+v", b.Blocks.BlockInfo[0].Block.BlockDetails.TimeSpan, ps)
	}
}
