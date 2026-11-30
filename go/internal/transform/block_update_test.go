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

// TestBlockUpdateShift: a moved start shifts the block (same length); a changed length is a
// warning and the grid keeps the cloud nights; a block that started before the business date
// is not shifted.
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
	b.Blocks.BlockInfo[0].Block.BlockDetails.TimeSpan.EndDate = "2026-06-16"
	plan, ps := BlockUpdate(b, cloudDEF("2026-06-13", "2026-06-15"), "1", "H", "")
	if plan.Shift != nil || plan.End != "2026-06-15" || !strings.Contains(problemText(ps), "2 nights in OPERA Cloud, 3 in V5") {
		t.Errorf("length change: plan %+v problems %+v", plan, ps)
	}

	b = v5Block()
	b.Blocks.BlockInfo[0].Block.BlockDetails.TimeSpan = DateSpan{StartDate: "2026-06-15", EndDate: "2026-06-17"}
	plan, ps = BlockUpdate(b, cloudDEF("2026-06-13", "2026-06-15"), "1", "H", "2026-06-14")
	if plan.Shift != nil || !strings.Contains(problemText(ps), "not shifted") {
		t.Errorf("started block: plan %+v problems %+v", plan.Shift, ps)
	}
}

// TestBlockUpdateInHouse: an in-house block is sent from the business date (decisions.md
// 2026-11-30); the cloud block that started earlier with the same end is neither shifted nor
// reported as resized. A different end is still a length warning.
func TestBlockUpdateInHouse(t *testing.T) {
	b := v5Block()
	b.Blocks.BlockInfo[0].Block.BlockDetails.TimeSpan = DateSpan{StartDate: "2026-06-14", EndDate: "2026-06-15"}
	plan, ps := BlockUpdate(b, cloudDEF("2026-06-13", "2026-06-15"), "1", "H", "2026-06-14")
	if txt := problemText(ps); plan.Shift != nil || plan.Start != "2026-06-13" || plan.End != "2026-06-15" ||
		strings.Contains(txt, "shifted") || strings.Contains(txt, "length changed") {
		t.Errorf("in-house block: plan %+v problems %s", plan, txt)
	}
	b.Blocks.BlockInfo[0].Block.BlockDetails.TimeSpan.EndDate = "2026-06-16"
	if _, ps = BlockUpdate(b, cloudDEF("2026-06-13", "2026-06-15"), "1", "H", "2026-06-14"); !strings.Contains(problemText(ps), "1 nights in OPERA Cloud, 2 in V5") {
		t.Errorf("in-house length change: %s", problemText(ps))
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
	for name, body := range map[string]any{"blockToBeChanged": plan.Header, "blockToShift": plan.Shift} {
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
