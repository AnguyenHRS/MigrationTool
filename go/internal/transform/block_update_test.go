package transform

import (
	"encoding/json"
	"strings"
	"testing"
)

// v5Block is a DEF block of two nights (2026-06-13, 14) with a grid of 3 SUAK rooms a night.
func v5Block() *BlockBody {
	cut := 2
	night := func(d string) BlockGridNight {
		return BlockGridNight{Start: d, End: d, Inventory: BlockGridInventory{OnePerson: 3}}
	}
	return &BlockBody{
		Blocks: BlockList{BlockInfo: []BlockInfo{{Block: BlockItem{
			BlockDetails: BlockDetails{BlockCode: "TST", BlockName: "Test Group B", BlockOrigin: "PMS", CurrencyCode: "MYR",
				BlockStatus:     &BlockStatus{BookingStatus{Status: CodeRef{Code: "INQ"}}},
				ReservationType: &BlockResvType{ReservationType: "TBLK"},
				MarketCode:      &BlockMarket{MarketCode: "OPRO"},
				TimeSpan:        DateSpan{StartDate: "2026-06-13", EndDate: "2026-06-15"}},
			BlockProfiles:      &BlockProfiles{BlockProfile: []BlockProfile{{BlockProfileType: "Group", Primary: true}}},
			HotelID:            "H",
			ReservationDetails: BlockResDetails{CutOffDays: &cut, InventoryControl: "NonElastic", RatePlanCode: []BlockRatePlan{{Primary: true, RatePlanCode: "OPRO15B"}}},
		}}}},
		Next: &BlockStatusChange{From: "INQ", To: "DEF", ReservationType: "DBLK"},
		Grid: []BlockGridRoomType{{RoomType: "SUAK", AllocationGridDates: []BlockGridDates{{Allocation: "INITIAL",
			RoomAllocationInfo: []BlockGridNight{night("2026-06-13"), night("2026-06-14")}}}}},
	}
}

func cloudDEF(start, end string) CloudBlock {
	return CloudBlock{Start: start, End: end, Status: "DEF", Name: "Test Group"}
}

func problemText(ps []Problem) string {
	var out []string
	for _, p := range ps {
		out = append(out, p.Problem)
	}
	return strings.Join(out, " | ")
}

// TestBlockUpdateHeader: putBlock carries the block id and header fields only.
func TestBlockUpdateHeader(t *testing.T) {
	plan, ps := BlockUpdate(v5Block(), cloudDEF("2026-06-13", "2026-06-15"), "159564", "H", "")
	raw, _ := json.Marshal(plan.Header)
	got := string(raw)
	for _, want := range []string{`"blockIdList":[{"id":"159564","idContext":"OPERA","type":"Block"}]`, `"blockName":"Test Group B"`,
		`"cutOffDays":2`, `"markAsRecentlyAccessed":false`, `"ratePlanCode":"OPRO15B"`} {
		if !strings.Contains(got, want) {
			t.Errorf("header lacks %s: %s", want, got)
		}
	}
	for _, not := range []string{"blockStatus", "reservationType", "timeSpan", "blockProfiles", "blockOrigin", "currencyCode"} {
		if strings.Contains(got, not) {
			t.Errorf("header sends %s: %s", not, got)
		}
	}
	if plan.Shift != nil || plan.Status != nil || len(plan.Grid) != 1 {
		t.Errorf("plan %+v", plan)
	}
	if !strings.Contains(problemText(ps), "does not send profiles or owners") {
		t.Errorf("no profile warning: %+v", ps)
	}
	c := cloudDEF("2026-06-13", "2026-06-15")
	c.Currency = "SGD"
	if _, ps = BlockUpdate(v5Block(), c, "1", "H", ""); !strings.Contains(problemText(ps), "block currency in OPERA Cloud is SGD") {
		t.Errorf("no currency warning: %+v", ps)
	}
}

// TestBlockUpdateShift: a moved start shifts the block (same length); a block that started
// before the business date is not shifted.
func TestBlockUpdateShift(t *testing.T) {
	b := v5Block()
	b.Blocks.BlockInfo[0].Block.BlockDetails.TimeSpan = DateSpan{StartDate: "2026-06-14", EndDate: "2026-06-16"}
	plan, _ := BlockUpdate(b, cloudDEF("2026-06-13", "2026-06-15"), "1", "H", "2026-06-01")
	if plan.Shift == nil || plan.Shift.Criteria.NewStartDate != "2026-06-14" || plan.Start != "2026-06-14" || plan.End != "2026-06-16" {
		t.Fatalf("shift %+v plan %s..%s", plan.Shift, plan.Start, plan.End)
	}
	// After the shift only 2026-06-14 of the V5 nights (13, 14) is inside 14..16.
	if n := len(plan.Grid[0].AllocationGridDates[0].RoomAllocationInfo); n != 1 {
		t.Errorf("grid nights %d", n)
	}

	b = v5Block()
	b.Blocks.BlockInfo[0].Block.BlockDetails.TimeSpan = DateSpan{StartDate: "2026-06-15", EndDate: "2026-06-17"}
	plan, ps := BlockUpdate(b, cloudDEF("2026-06-13", "2026-06-15"), "1", "H", "2026-06-14")
	if plan.Shift != nil || plan.Length != nil || !strings.Contains(problemText(ps), "not shifted") {
		t.Errorf("started block: plan %+v problems %+v", plan.Shift, ps)
	}
}

// TestBlockUpdateLength: acceptance check of phase 59j (decisions.md 2026-12-10). A changed V5
// end is planned as its own putBlock with timeSpan only, from the start the block has after the
// shift; longer and shorter give the nights gained or lost; an unchanged length or a start that
// is not shifted plans no length change (the latter with a warning).
func TestBlockUpdateLength(t *testing.T) {
	span := func(start, end string) *BlockBody {
		b := v5Block()
		b.Blocks.BlockInfo[0].Block.BlockDetails.TimeSpan = DateSpan{StartDate: start, EndDate: end}
		return b
	}
	cases := []struct {
		name, start, end, business string
		from, to, planStart        string
		added, removed             string
		addedNights, removedNights int
	}{
		{name: "longer", start: "2026-06-13", end: "2026-06-17", from: "2026-06-15", to: "2026-06-17", planStart: "2026-06-13", added: "2026-06-15", addedNights: 2},
		{name: "shorter", start: "2026-06-13", end: "2026-06-14", from: "2026-06-15", to: "2026-06-14", planStart: "2026-06-13", removed: "2026-06-14", removedNights: 1},
		// Shifted by one day and one night longer: the shift keeps 2 nights (14..16), then 16 -> 17.
		{name: "shift and longer", start: "2026-06-14", end: "2026-06-17", business: "2026-06-01", from: "2026-06-16", to: "2026-06-17", planStart: "2026-06-14", added: "2026-06-16", addedNights: 1},
		// In house: the cloud start stays, only the end follows V5.
		{name: "in house", start: "2026-06-14", end: "2026-06-16", business: "2026-06-14", from: "2026-06-15", to: "2026-06-16", planStart: "2026-06-13", added: "2026-06-15", addedNights: 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			plan, ps := BlockUpdate(span(c.start, c.end), cloudDEF("2026-06-13", "2026-06-15"), "159564", "H", c.business)
			l := plan.Length
			if l == nil {
				t.Fatalf("no length change: %s", problemText(ps))
			}
			if strings.Contains(problemText(ps), "length") {
				t.Errorf("length warning: %s", problemText(ps))
			}
			if l.From != c.from || l.To != c.to || plan.Start != c.planStart || plan.End != c.to {
				t.Errorf("length %s -> %s, plan %s..%s", l.From, l.To, plan.Start, plan.End)
			}
			if a, n := l.Added(); a != c.added || n != c.addedNights {
				t.Errorf("added %s %d", a, n)
			}
			if r, n := l.Removed(); r != c.removed || n != c.removedNights {
				t.Errorf("removed %s %d", r, n)
			}
			raw, _ := json.Marshal(l.Body)
			got := string(raw)
			want := `{"blocks":[{"blockDetails":{"blockCode":"TST","timeSpan":{"endDate":"` + c.to + `","startDate":"` + c.planStart +
				`"}},"blockIdList":[{"id":"159564","idContext":"OPERA","type":"Block"}],"hotelId":"H","markAsRecentlyAccessed":false}]}`
			if got != want {
				t.Errorf("body\n got %s\nwant %s", got, want)
			}
		})
	}

	if plan, _ := BlockUpdate(v5Block(), cloudDEF("2026-06-13", "2026-06-15"), "1", "H", ""); plan.Length != nil {
		t.Errorf("unchanged length planned: %+v", plan.Length)
	}
	// The start moved but is not shifted (the block started before the business date): the
	// length is not changed either.
	plan, ps := BlockUpdate(span("2026-06-15", "2026-06-18"), cloudDEF("2026-06-13", "2026-06-15"), "1", "H", "2026-06-14")
	if plan.Length != nil || plan.End != "2026-06-15" || !strings.Contains(problemText(ps), "2 nights in OPERA Cloud, 3 in V5) but its start is not shifted") {
		t.Errorf("not shifted: length %+v end %s problems %s", plan.Length, plan.End, problemText(ps))
	}
}

// TestBlockUpdateLengthGrids: the grid covers the V5 nights; AddedGrid is the nights a longer
// block gains, KeptGrid the others; KeepEnd (length refused) cuts the grid back to the old end.
func TestBlockUpdateLengthGrids(t *testing.T) {
	b := v5Block()
	b.Blocks.BlockInfo[0].Block.BlockDetails.TimeSpan.EndDate = "2026-06-16"
	g := &b.Grid[0].AllocationGridDates[0]
	g.RoomAllocationInfo = append(g.RoomAllocationInfo, BlockGridNight{Start: "2026-06-15", End: "2026-06-15", Inventory: BlockGridInventory{OnePerson: 3}})
	plan, _ := BlockUpdate(b, cloudDEF("2026-06-13", "2026-06-15"), "1", "H", "")
	nights := func(grid []BlockGridRoomType) []string {
		var out []string
		for _, rt := range grid {
			for _, n := range rt.AllocationGridDates[0].RoomAllocationInfo {
				out = append(out, n.Start)
			}
		}
		return out
	}
	if got := strings.Join(nights(plan.Grid), ","); got != "2026-06-13,2026-06-14,2026-06-15" {
		t.Errorf("grid %s", got)
	}
	if got := strings.Join(nights(plan.AddedGrid()), ","); got != "2026-06-15" {
		t.Errorf("added grid %s", got)
	}
	if got := strings.Join(nights(plan.KeptGrid()), ","); got != "2026-06-13,2026-06-14" {
		t.Errorf("kept grid %s", got)
	}
	plan.KeepEnd(b)
	if plan.Length != nil || plan.End != "2026-06-15" || strings.Join(nights(plan.Grid), ",") != "2026-06-13,2026-06-14" || plan.AddedGrid() != nil {
		t.Errorf("KeepEnd: length %+v end %s grid %v", plan.Length, plan.End, nights(plan.Grid))
	}
}

// TestBlockLengthGridBodies: the ACTUAL grid keeps the RATES group and sends forceOverbook and
// onePerson only, as Oracle's "Open for Pickup" (template putBlockAllocation-actual.jsonc); the
// 0-room grid is INITIAL with every key of the working INITIAL night (UAT P2b, P3c).
func TestBlockLengthGridBodies(t *testing.T) {
	rate := Money(150)
	grid := []BlockGridRoomType{{RoomType: "DXKB", AllocationGridDates: []BlockGridDates{
		{Allocation: "RATES", RoomAllocationInfo: []BlockGridNight{{Start: "2027-08-18", End: "2027-08-18", Inventory: BlockGridInventory{ratesOnly: true}, Rate: BlockGridRate{OnePerson: &rate, TwoPerson: &rate}}}},
		{Allocation: "INITIAL", RoomAllocationInfo: []BlockGridNight{{Start: "2027-08-18", End: "2027-08-18", Inventory: BlockGridInventory{OnePerson: 2}}}},
	}}}
	raw, _ := json.Marshal((&BlockBody{Grid: ActualGrid(grid)}).GridRequest("HRSSG", "168573"))
	got := string(raw)
	want := `{"criteria":{"allocationRoomTypes":[{"allocationGridDates":[{"allocation":"RATES","roomAllocationInfo":[{"end":"2027-08-18","inventory":{"forceOverbook":false},` +
		`"rate":{"onePerson":150.0,"twoPerson":150.0},"start":"2027-08-18"}]},{"allocation":"ACTUAL","roomAllocationInfo":[{"end":"2027-08-18","inventory":{"forceOverbook":false,"onePerson":2},` +
		`"rate":{},"start":"2027-08-18"}]}],"roomType":"DXKB"}],"blockId":{"id":"168573","idContext":"OPERA","type":"Block"},"genericRoomType":false,"hotelId":"HRSSG"}}`
	if got != want {
		t.Errorf("ACTUAL grid\n got %s\nwant %s", got, want)
	}
	if grid[0].AllocationGridDates[1].Allocation != "INITIAL" {
		t.Error("ActualGrid changed its input")
	}
	raw, _ = json.Marshal((&BlockBody{Grid: ZeroGrid(map[string][]string{"DXKB": {"2027-08-18", "2027-08-17"}})}).GridRequest("HRSSG", "168573"))
	got = string(raw)
	want = `{"criteria":{"allocationRoomTypes":[{"allocationGridDates":[{"allocation":"INITIAL","roomAllocationInfo":[` +
		`{"end":"2027-08-17","inventory":{"cutoffDate":null,"forceOverbook":false,"fourPerson":0,"onePerson":0,"threePerson":0,"twoPerson":0},"rate":{},"start":"2027-08-17"},` +
		`{"end":"2027-08-18","inventory":{"cutoffDate":null,"forceOverbook":false,"fourPerson":0,"onePerson":0,"threePerson":0,"twoPerson":0},"rate":{},"start":"2027-08-18"}]}],` +
		`"roomType":"DXKB"}],"blockId":{"id":"168573","idContext":"OPERA","type":"Block"},"genericRoomType":false,"hotelId":"HRSSG"}}`
	if got != want {
		t.Errorf("0-room grid\n got %s\nwant %s", got, want)
	}
}

// TestBlockUpdateInHouse: an in-house block is sent from the business date (decisions.md
// 2026-11-30); the cloud block that started earlier with the same end is neither shifted nor
// resized. A different end is sent from the cloud start (phase 59j, TestBlockUpdateLength).
func TestBlockUpdateInHouse(t *testing.T) {
	b := v5Block()
	b.Blocks.BlockInfo[0].Block.BlockDetails.TimeSpan = DateSpan{StartDate: "2026-06-14", EndDate: "2026-06-15"}
	plan, ps := BlockUpdate(b, cloudDEF("2026-06-13", "2026-06-15"), "1", "H", "2026-06-14")
	if txt := problemText(ps); plan.Shift != nil || plan.Start != "2026-06-13" || plan.End != "2026-06-15" ||
		strings.Contains(txt, "shifted") || strings.Contains(txt, "length changed") {
		t.Errorf("in-house block: plan %+v problems %s", plan, txt)
	}
	if plan.Length != nil {
		t.Errorf("in-house block resized: %+v", plan.Length)
	}
}

// TestBlockUpdateStatus: the status changes from the cloud one to the V5 one.
func TestBlockUpdateStatus(t *testing.T) {
	c := cloudDEF("2026-06-13", "2026-06-15")
	c.Status = "INQ"
	plan, _ := BlockUpdate(v5Block(), c, "1", "H", "")
	if plan.Status == nil || plan.Status.From != "INQ" || plan.Status.To != "DEF" || plan.Status.ReservationType != "DBLK" || len(plan.Status.Via) != 0 {
		t.Errorf("status %+v", plan.Status)
	}
}

// TestBlockUpdateBodyInSpec: putBlock and putBlockShift bodies have only spec keys, sorted.
func TestBlockUpdateBodyInSpec(t *testing.T) {
	spec := loadSpec(t, "blk")
	b := v5Block()
	b.Blocks.BlockInfo[0].Block.BlockDetails.TimeSpan = DateSpan{StartDate: "2026-06-14", EndDate: "2026-06-16"}
	b.Blocks.BlockInfo[0].Block.BlockDetails.SourceOfSale = &BlockSourceOfSale{SourceCode: BlockSourceCode{SourceCode: "OTA"}}
	plan, _ := BlockUpdate(b, cloudDEF("2026-06-13", "2026-06-15"), "1", "H", "")
	long := v5Block()
	long.Blocks.BlockInfo[0].Block.BlockDetails.TimeSpan.EndDate = "2026-06-16"
	lplan, _ := BlockUpdate(long, cloudDEF("2026-06-13", "2026-06-15"), "1", "H", "")
	if lplan.Length == nil {
		t.Fatal("no length change")
	}
	for name, body := range map[string]any{"blockToBeChanged": plan.Header, "blockToShift": plan.Shift, "blockToBeChanged ": lplan.Length.Body} {
		name = strings.TrimSpace(name)
		got := encode(t, body)
		var v any
		if err := json.Unmarshal(got, &v); err != nil {
			t.Fatal(err)
		}
		if bad := spec.unknownKeys(name, v, &schema{Ref: "#/definitions/" + name}); len(bad) > 0 {
			t.Errorf("%s: keys not in the spec: %v", name, bad)
		}
		if sorted := encode(t, v); string(sorted) != string(got) {
			t.Errorf("%s: struct field order is not sorted:\n%s", name, got)
		}
	}
}

// TestCheckBlockUpdate: the read-back names the dates, status and header fields OPERA did not
// keep.
func TestCheckBlockUpdate(t *testing.T) {
	c := cloudDEF("2026-06-13", "2026-06-15")
	c.Status = "INQ"
	b := v5Block()
	b.Blocks.BlockInfo[0].Block.BlockDetails.TimeSpan = DateSpan{StartDate: "2026-06-14", EndDate: "2026-06-16"}
	plan, _ := BlockUpdate(b, c, "1", "H", "")
	two := 2
	good := CloudBlock{Start: "2026-06-14", End: "2026-06-16", Status: "DEF", Name: "Test Group B", Market: "OPRO", Currency: "MYR",
		CutOffDays: &two, InventoryControl: "NonElastic", RatePlans: []string{"OPRO15B"}}
	if diff := CheckBlockUpdate(plan, good); len(diff) != 0 {
		t.Errorf("good read-back: %v", diff)
	}
	bad := good
	bad.Start, bad.Status, bad.Name, bad.CutOffDays = "2026-06-13", "INQ", "Test Group", nil
	diff := strings.Join(CheckBlockUpdate(plan, bad), "; ")
	for _, want := range []string{"startDate 2026-06-13, sent 2026-06-14", "status INQ, sent DEF", "blockName Test Group, sent Test Group B", "cutOffDays none, sent 2"} {
		if !strings.Contains(diff, want) {
			t.Errorf("diff %q lacks %q", diff, want)
		}
	}
}

// TestPackageUpdateBodyInSpec: the putPackage body is the create body with
// adjustOverlappingRange true, spec keys only, sorted.
func TestPackageUpdateBodyInSpec(t *testing.T) {
	spec := loadSpec(t, "rtp")
	price := 3.02
	yes := true
	body := &PackageBody{PackageCode: PackageInfo{Code: "BENARAS", HotelID: "H",
		Header: PackageHeader{PrimaryDetails: PackagePrimaryDetails{Description: "Benaras"},
			PostingAttributes:  &PackagePostingAttributes{PriceCalculationRule: "FlatRate", PostingRhythm: &PackagePostingRhythm{Type: "EveryNight"}, SellSeparate: &yes},
			TransactionDetails: &PackageTransaction{Currency: "SGD", PackagePostingRules: &PackagePostingRules{TransactionCode: &PackageTrxCode{Code: "10000", Type: "Exclusive"}}}},
		Schedules: []PackageSchedule{{NewTimeSpan: PackageTimeSpan{StartDate: "2025-11-20", EndDate: "2033-07-26"}, SchedulePrices: []PackagePrice{{UnitPrice: &price}}}}}}
	got := encode(t, PackageUpdate(body))
	if compact, _ := json.Marshal(PackageUpdate(body)); !strings.HasPrefix(string(compact), `{"packageCode":{"adjustOverlappingRange":true,"code":"BENARAS"`) {
		t.Errorf("body %s", compact)
	}
	var v any
	if err := json.Unmarshal(got, &v); err != nil {
		t.Fatal(err)
	}
	if bad := spec.unknownKeys("packageInfo", v, &schema{Ref: "#/definitions/packageInfo"}); len(bad) > 0 {
		t.Errorf("keys not in the spec: %v", bad)
	}
	if sorted := encode(t, v); string(sorted) != string(got) {
		t.Errorf("struct field order is not sorted:\n%s", got)
	}
}

// TestCheckPackageUpdate: a schedule with another price, or missing, is named; OPERA's own
// extra schedule is not a difference.
func TestCheckPackageUpdate(t *testing.T) {
	p1, p2 := 3.5, 0.0
	put := PutPackageBody{PutPackageInfo{AdjustOverlappingRange: true, PackageInfo: PackageInfo{Code: "B",
		Header:    PackageHeader{PrimaryDetails: PackagePrimaryDetails{Description: "Benaras"}},
		Schedules: []PackageSchedule{{NewTimeSpan: PackageTimeSpan{StartDate: "2025-11-20", EndDate: "2033-07-26"}, SchedulePrices: []PackagePrice{{UnitPrice: &p1}}}}}}}
	keep := float64(float32(3.5))
	good := CloudPackageCode{Description: "Benaras", Schedules: []CloudPackageCodeSchedule{
		{Start: "2025-11-20", End: "2033-07-26", Price: &keep}, {Start: "2033-07-27", End: "2035-11-20", Price: &p2}}}
	if diff := CheckPackageUpdate(put, good); len(diff) != 0 {
		t.Errorf("good read-back: %v", diff)
	}
	old := 3.02
	bad := CloudPackageCode{Description: "Benaras", Schedules: []CloudPackageCodeSchedule{{Start: "2025-11-20", End: "2033-07-26", Price: &old}}}
	if diff := strings.Join(CheckPackageUpdate(put, bad), ";"); diff != "schedule 2025-11-20 to 2033-07-26 price 3.02, sent 3.5" {
		t.Errorf("diff %q", diff)
	}
	if diff := CheckPackageUpdate(put, CloudPackageCode{Description: "Benaras"}); len(diff) != 1 || !strings.Contains(diff[0], "not found") {
		t.Errorf("missing schedule: %v", diff)
	}
}

// TestBlockNameCut: a V5 name over 40 characters is cut as OPERA Cloud keeps it (UAT 159564).
func TestBlockNameCut(t *testing.T) {
	b := &builder{}
	if got := b.blockName("East Design - Yeoh Eoh Si Association 19e"); got != "East Design - Yeoh Eoh Si Association 19" || len(b.ps) != 1 {
		t.Errorf("name %q problems %+v", got, b.ps)
	}
	b = &builder{}
	if got := b.blockName(" Short "); got != "Short" || len(b.ps) != 0 {
		t.Errorf("name %q problems %+v", got, b.ps)
	}
}
