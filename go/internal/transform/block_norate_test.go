package transform

import (
	"encoding/json"
	"strings"
	"testing"

	"oxi2ohip/internal/oxi"
)

// Phase 36a (decisions.md 2026-11-23): a V5 block with nights and no rate code is posted without
// ratePlanCode (warning), its grid with rooms and V5 rates as before; a block with nights and no
// grid rows is posted header only (warning). PDXSIN: 227 such blocks with a grid, 38 without.
// The blocks are block-nights.xml (HRSSG codes) with the rate code or the grid taken out.

func noRateBlock(t *testing.T) *oxi.Block {
	t.Helper()
	x := *dayUseBlock(t, "block-nights.xml")
	x.RateCodes = nil
	x.RatePlanCodes = ""
	return &x
}

func TestBlockNightsNoRateKeepsGrid(t *testing.T) {
	b, ps := Block(noRateBlock(t), dayUseBlockOptions(t))
	if HasErrors(ps) || !dayUseProblem(ps, SeverityWarning, "block has no rate code: left out") {
		t.Fatalf("problems %+v", ps)
	}
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "ratePlanCode") {
		t.Errorf("body carries a rate code: %s", raw)
	}
	if s := blockSpan(t, b); s.StartDate != "2026-12-08" || s.EndDate != "2026-12-10" {
		t.Errorf("block dates %+v", s)
	}
	if len(b.Grid) != 1 || b.Grid[0].RoomType != "DXKB" {
		t.Fatalf("grid %+v, want DXKB", b.Grid)
	}
	g := b.Grid[0].AllocationGridDates
	if len(g) != 2 || g[0].Allocation != "RATES" || g[1].Allocation != "INITIAL" || len(g[0].RoomAllocationInfo) != 2 || len(g[1].RoomAllocationInfo) != 2 {
		t.Fatalf("grid groups %+v", g)
	}
	for _, n := range g[0].RoomAllocationInfo {
		if n.Rate.OnePerson == nil || *n.Rate.OnePerson != 150 || n.Rate.ThreePerson != nil {
			t.Errorf("rates night %+v, want 150 (1-2 persons only)", n.Rate)
		}
	}
	for _, n := range g[1].RoomAllocationInfo {
		if n.Inventory.OnePerson != 2 || n.Rate != (BlockGridRate{}) {
			t.Errorf("rooms night %+v rate %+v, want 2 rooms, rate {}", n.Inventory, n.Rate)
		}
	}
	// The wire shape proven on UAT 164611 (2026-11-24): a RATES night holds forceOverbook and
	// the V5 rates only; the INITIAL night keeps every key of the user's request (cutoffDate
	// null) and rate {}. No allowRateOverride.
	grid, err := json.Marshal(b.GridRequest("HRSSG", "1"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`{"allocation":"RATES","roomAllocationInfo":[{"end":"2026-12-08","inventory":{"forceOverbook":false},"rate":{"onePerson":150.0,"twoPerson":150.0},"start":"2026-12-08"}`,
		`{"allocation":"INITIAL","roomAllocationInfo":[{"end":"2026-12-08","inventory":{"cutoffDate":null,"forceOverbook":false,"fourPerson":0,"onePerson":2,"threePerson":0,"twoPerson":0},"rate":{},"start":"2026-12-08"}`,
	} {
		if !strings.Contains(string(grid), want) {
			t.Errorf("grid body %s, want %s", grid, want)
		}
	}
	if strings.Contains(string(raw), "allowRateOverride") {
		t.Errorf("create body %s", raw)
	}
	if r := b.GridRooms(); r["DXKB"]["2026-12-08"] != 2 || r["DXKB"]["2026-12-09"] != 2 {
		t.Errorf("grid rooms %v", r)
	}
	if r := b.GridRates(); r["DXKB"]["2026-12-08"][0] == nil || *r["DXKB"]["2026-12-08"][0] != 150 || r["DXKB"]["2026-12-08"][2] != nil {
		t.Errorf("grid rates %v", r)
	}
}

// TestBlockGridNoRates: nights without rates (empty or 0 in V5) get no RATES entry; a grid with
// none at all is INITIAL only, its nights with rate {} and cutoffDate null.
func TestBlockGridNoRates(t *testing.T) {
	x := noRateBlock(t)
	x.Grid = append([]oxi.BlockGridRow(nil), x.Grid...)
	for i := range x.Grid {
		x.Grid[i].Rate1, x.Grid[i].Rate2 = "", "0"
	}
	b, ps := Block(x, dayUseBlockOptions(t))
	if HasErrors(ps) {
		t.Fatalf("problems %+v", ps)
	}
	if g := b.Grid[0].AllocationGridDates; len(g) != 1 || g[0].Allocation != "INITIAL" || len(b.GridRates()) != 0 {
		t.Errorf("grid groups %+v", g)
	}
	grid, err := json.Marshal(b.GridRequest("HRSSG", "1"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(grid), `"rate":{}`) || !strings.Contains(string(grid), `"cutoffDate":null`) {
		t.Errorf("grid body %s", grid)
	}
}

// TestBlockGridBadDate: a grid date that is not YYYY-MM-DD (e.g. 28-Feb-26) is left out with a
// warning (user, 2026-11-23); the other rows are sent.
func TestBlockGridBadDate(t *testing.T) {
	x := noRateBlock(t)
	x.Grid = append([]oxi.BlockGridRow(nil), x.Grid...)
	x.Grid[0].Date = "08-Dec-26"
	x.Grid[1].CutoffDate = "22-Nov-26"
	b, ps := Block(x, dayUseBlockOptions(t))
	if HasErrors(ps) || !dayUseProblem(ps, SeverityWarning, "not a date (YYYY-MM-DD), left out") {
		t.Fatalf("problems %+v", ps)
	}
	g := b.Grid[0].AllocationGridDates
	nights := g[len(g)-1].RoomAllocationInfo // the INITIAL group
	if len(nights) != 1 || nights[0].Start != "2026-12-09" || nights[0].Inventory.CutoffDate != "" {
		t.Errorf("nights %+v", nights)
	}
}

func TestBlockNightsHeaderOnly(t *testing.T) {
	x := noRateBlock(t)
	x.Grid = nil
	b, ps := Block(x, dayUseBlockOptions(t))
	if HasErrors(ps) {
		t.Fatalf("problems %+v", ps)
	}
	for _, w := range []string{"block has no rate code: left out", "block has no room grid: header only"} {
		if !dayUseProblem(ps, SeverityWarning, w) {
			t.Errorf("no warning %q: %+v", w, ps)
		}
	}
	if b == nil || len(b.Grid) != 0 {
		t.Fatalf("body %v, want header only", b)
	}
	if s := blockSpan(t, b); s.StartDate != "2026-12-08" || s.EndDate != "2026-12-10" {
		t.Errorf("block dates %+v", s)
	}
}

// TestBlockNightsGridRowsBad: rows that are there but unusable stay errors, not "header only".
func TestBlockNightsGridRowsBad(t *testing.T) {
	x := noRateBlock(t)
	x.Grid = []oxi.BlockGridRow{{RoomType: "DXKB", Rooms: "2"}}
	_, ps := Block(x, dayUseBlockOptions(t))
	if !dayUseProblem(ps, SeverityError, "grid row has no date") || dayUseProblem(ps, SeverityWarning, "header only") {
		t.Errorf("problems %+v", ps)
	}
}
