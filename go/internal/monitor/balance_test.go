package monitor

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"oxi2ohip/internal/store"
	"oxi2ohip/internal/v5avail"
	"oxi2ohip/internal/v5extract"
)

const (
	d1 = "2026-12-01"
	d2 = "2026-12-02"
	d3 = "2026-12-03"
	d4 = "2026-12-04"
)

// report builds a V5 availability report with the same figure for every type on d1..d3.
func report(t *testing.T, figure map[string]int) *v5avail.Report {
	t.Helper()
	var b strings.Builder
	b.WriteString("SORT_ORDER\tBUSINESS_DATE\tNO_DEFINITE_ROOMS\tMARKET_CODE\tROOM_CATEGORY\tNO_OF_ROOMS1\n")
	types := make([]string, 0, len(figure))
	for rt := range figure {
		types = append(types, rt)
	}
	sort.Strings(types)
	for i, d := range []string{"01-12-26", "02-12-26", "03-12-26"} {
		for j, rt := range types {
			fmt.Fprintf(&b, "%d\t%s\t%d\t%s\t%d\t%d\n", i+1, d, j+1, rt, j, figure[rt])
		}
	}
	r, err := v5avail.Parse(strings.NewReader(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func resv(id, status, arr, dep, rt string) v5extract.Reservation {
	return v5extract.Reservation{ID: id, Confirmation: "C" + id, Status: status, Arrival: arr, Departure: dep, RoomType: rt}
}

func rbk(dst, pms, status, arr, dep, rt string, shared int) store.Readback {
	return store.Readback{DstID: dst, PMSID: pms, Status: status, Arrival: arr, Departure: dep, RoomType: rt, Shared: shared}
}

// cloudFor gives OPERA Cloud's figure V5 + want (+ plant) on every cell, with the details.
func cloudFor(v5 map[string]int, want map[key]int, plant map[key]int, detail func(k key) store.CloudAvailability) []store.CloudAvailability {
	var out []store.CloudAvailability
	for rt, f := range v5 {
		for _, n := range []string{d1, d2, d3} {
			k := key{rt, n}
			c := detail(k)
			c.Night, c.RoomType, c.Available, c.Detail = n, rt, f+want[k]+plant[k], true
			out = append(out, c)
		}
	}
	return out
}

func readRange() []store.AvailabilityRange {
	return []store.AvailabilityRange{{From: d1, To: d3, ReadAt: "x", BusinessDate: d1}}
}

// TestBalanceCauseOrder: every room night of difference is put under one cause; hotel causes
// (rooms, out of order on the V5 business date, overbooking), then each reservation under its
// first problem; day use takes no night, a share counts once, PROSPECT holds no room in V5; a
// planted night with no cause is "Not explained".
func TestBalanceCauseOrder(t *testing.T) {
	v5 := map[string]int{"KGB": 5, "TWB": 3}
	want := map[key]int{
		{"KGB", d1}: +1 + 1 - 1,         // rooms, not posted (1), PROSPECT in V5 active in OC (4)
		{"KGB", d2}: +1 + 1 + 1 + 2 - 1, // rooms, not posted (1), room type (3), overbooking, share not joined (6b)
		{"KGB", d3}: +1 - 1,             // rooms, only in OPERA Cloud (900)
		{"TWB", d1}: +1,                 // out of order in V5 on its business date
		{"TWB", d2}: -1,                 // room type (3) taken as TWB in OPERA Cloud
		{"TWB", d3}: -1,                 // cancelled in V5, active in OPERA Cloud (7)
	}
	plant := map[key]int{{"TWB", d2}: 1}
	cloud := cloudFor(v5, want, plant, func(k key) store.CloudAvailability {
		c := store.CloudAvailability{Physical: 5}
		if k.t == "KGB" {
			c.Physical = 11
		}
		if k == (key{"KGB", d2}) {
			c.Overbooking = 2
		}
		return c
	})
	av := AvailabilityInput{Report: report(t, v5), Cloud: cloud, Ranges: readRange(), Today: d1}
	s6a := resv("6a", "RESERVED", d2, d3, "KGB")
	s6b := resv("6b", "RESERVED", d2, d3, "KGB")
	s6a.Room, s6b.Room = "101", "101"
	in := BalanceInput{
		Availability: av, KeyColumn: KeyResvNameID, // the fixture posts by RESV_NAME_ID (37h)
		Extract: []v5extract.Reservation{
			resv("1", "RESERVED", d1, d3, "KGB"), // not posted, 2 nights
			resv("2", "RESERVED", d1, d2, "TWB"), // posted alike
			resv("3", "RESERVED", d2, d3, "KGB"), // OPERA Cloud holds TWB
			resv("4", "PROSPECT", d1, d2, "KGB"), // V5 does not count it
			resv("5", "RESERVED", d1, d1, "KGB"), // day use, not posted: no night
			s6a, s6b,                             // share in room 101; 6b not joined in OPERA Cloud
			resv("7", "CANCELLED", d3, d4, "TWB"),
		},
		Readback: []store.Readback{
			rbk("o2", "2", "Reserved", d1, d2, "TWB", 0),
			rbk("o3", "3", "Reserved", d2, d3, "TWB", 0),
			rbk("o4", "4", "Reserved", d1, d2, "KGB", 0),
			rbk("o6a", "6a", "Reserved", d2, d3, "KGB", 1),
			rbk("o6b", "6b", "Reserved", d2, d3, "KGB", 0),
			rbk("o7", "7", "Reserved", d3, d4, "TWB", 0),
			rbk("o900", "", "Reserved", d3, d4, "KGB", 0),
		},
		Ranges:     []store.ReadbackRange{{From: d1, To: d4}},
		RoomTypes:  []v5avail.RoomType{{Code: "KGB", Rooms: 10}, {Code: "TWB", Rooms: 5}, {Code: "PM", Rooms: 50, Pseudo: true}},
		OutOfOrder: map[string]int{"TWB": 1},
	}
	b := ComputeBalance(in, CompareAvailability(av))
	got := map[string]int{}
	for _, c := range b.Cells {
		for cause, d := range c.Causes {
			got[c.RoomType+" "+c.Night[8:]+" "+cause] = d
		}
		if c.NotExplained != 0 {
			got[c.RoomType+" "+c.Night[8:]+" notExplained"] = c.NotExplained
		}
	}
	wantCauses := map[string]int{
		"KGB 01 rooms": 1, "KGB 01 missing": 1, "KGB 01 status": -1,
		"KGB 02 rooms": 1, "KGB 02 missing": 1, "KGB 02 roomType": 1, "KGB 02 overbooking": 2, "KGB 02 share": -1,
		"KGB 03 rooms": 1, "KGB 03 extra": -1,
		"TWB 01 outOfOrder": 1, "TWB 02 roomType": -1, "TWB 02 notExplained": 1, "TWB 03 cancelled": -1,
	}
	if fmt.Sprint(got) != fmt.Sprint(wantCauses) {
		t.Errorf("causes\n got %v\nwant %v", got, wantCauses)
	}
	if b.NotExplained != 1 || !b.Known.RoomTypes || !b.Known.OutOfOrder || b.Known.Blocks || !b.Known.Details {
		t.Errorf("not explained %d known %+v", b.NotExplained, b.Known)
	}
	var order []string
	for _, c := range b.Causes {
		order = append(order, fmt.Sprintf("%s:%d", c.Cause, c.Net))
	}
	if strings.Join(order, " ") != "rooms:3 outOfOrder:1 overbooking:2 missing:2 extra:-1 cancelled:-1 roomType:0 share:-1 status:-1" {
		t.Errorf("totals %v", order)
	}
	var ids []string
	for _, r := range b.Reservations {
		ids = append(ids, r.Cause+":"+r.V5ID+r.OCID)
	}
	if strings.Join(ids, " ") != "missing:1 status:4o4 roomType:3o3 share:6bo6b cancelled:7o7 extra:o900" {
		t.Errorf("reservations %v", ids)
	}
}

// TestBalanceBlockNotPickedUp: a reservation not posted in a deducting block changes nothing
// (OPERA Cloud's block still holds the room); a tentative block is not counted; a different
// grid in OPERA Cloud is the block cause.
func TestBalanceBlockNotPickedUp(t *testing.T) {
	v5 := map[string]int{"KGB": 5}
	// V5: DEF block of 3 rooms on d1, 1 picked up by the unposted reservation B1 → 2 not picked up.
	// OPERA Cloud: the block's 3 rooms all not picked up on d1; on d2 OPERA Cloud holds 1 more.
	want := map[key]int{{"KGB", d2}: -1}
	cloud := cloudFor(v5, want, nil, func(k key) store.CloudAvailability {
		c := store.CloudAvailability{Physical: 10}
		switch k.n {
		case d1:
			c.BlockNPU = 3
		case d2:
			c.BlockNPU = 1
		}
		return c
	})
	av := AvailabilityInput{Report: report(t, v5), Cloud: cloud, Ranges: readRange(), Today: d1}
	b1 := resv("B1", "RESERVED", d1, d2, "KGB")
	b1.BlockCode = "BLK"
	in := BalanceInput{
		Availability: av, KeyColumn: KeyResvNameID, // the fixture posts by RESV_NAME_ID (37h)
		Extract:   []v5extract.Reservation{b1},
		RoomTypes: []v5avail.RoomType{{Code: "KGB", Rooms: 10}},
		Blocks: []V5Block{
			{Code: "BLK", Status: "DEF", Grid: map[string]map[string]int{"KGB": {d1: 3}}},
			{Code: "TENT", Status: "TEN", Grid: map[string]map[string]int{"KGB": {d1: 5, d2: 5}}},
		},
	}
	b := ComputeBalance(in, CompareAvailability(av))
	if b.HeldByBlock != 1 || b.NotExplained != 0 || len(b.Reservations) != 0 {
		t.Errorf("held %d not explained %d reservations %+v", b.HeldByBlock, b.NotExplained, b.Reservations)
	}
	if len(b.Cells) != 1 || b.Cells[0].Night != d2 || b.Cells[0].Causes[CauseBlocks] != -1 {
		t.Errorf("cells %+v", b.Cells)
	}
	// The V5 check takes the block's rooms not picked up: 10 − 1 sold − 2 = 7 on d1 (report 5).
	if b.V5Check == nil || b.V5Check.Rows[0].Blocks != 2 || b.V5Check.Rows[0].Computed != 7 {
		t.Errorf("v5 check %+v", b.V5Check)
	}
}

// TestBalanceV5Check: the extract explains the report: rooms − out of order (first night only)
// − room nights sold; shares in one room count once, PROSPECT and pseudo types not at all, day
// use takes no night, overbooking stays negative.
func TestBalanceV5Check(t *testing.T) {
	rep := report(t, map[string]int{"KGB": -1, "TWB": 1})
	s1, s2 := resv("S1", "RESERVED", d1, d4, "TWB"), resv("S2", "RESERVED", d1, d4, "TWB")
	s1.Room, s2.Room = "201", "201"
	in := BalanceInput{
		Availability: AvailabilityInput{Report: rep, Today: d1}, KeyColumn: KeyResvNameID,
		Extract: []v5extract.Reservation{
			resv("1", "RESERVED", d1, d4, "KGB"), resv("2", "CHECKED IN", d1, d4, "KGB"), resv("3", "RESERVED", d1, d4, "KGB"), // 3 sold, 2 rooms: −1
			resv("4", "PROSPECT", d1, d4, "KGB"), resv("5", "RESERVED", d2, d2, "KGB"), // not counted, day use
			s1, s2, // one room
			resv("P", "RESERVED", d1, d4, "PM"),
		},
		RoomTypes:  []v5avail.RoomType{{Code: "KGB", Rooms: 2}, {Code: "TWB", Rooms: 3}, {Code: "PM", Rooms: 9, Pseudo: true}},
		OutOfOrder: map[string]int{"TWB": 1},
	}
	b := ComputeBalance(in, CompareAvailability(in.Availability))
	// TWB: 3 − 1 sold − 1 out of order = 1 on d1 (report 1); 3 − 1 = 2 on d2, d3 (report 1).
	c := b.V5Check
	if c == nil || c.Cells != 6 || c.Explained != 4 || c.Remainder != 2 {
		t.Fatalf("check %+v", c)
	}
	for _, r := range c.Rows {
		if r.RoomType != "TWB" || r.Night == d1 || r.Computed != 2 || r.Remainder != -1 {
			t.Errorf("row %+v", r)
		}
	}
}

// TestBalanceRequestedHoldsNoRoom: a posted reservation OPERA Cloud keeps as Requested takes no
// room there (UAT 2026-11-09), so V5 takes one more: status differs; an OPERA Cloud-only
// Requested reservation changes nothing.
func TestBalanceRequestedHoldsNoRoom(t *testing.T) {
	v5 := map[string]int{"KGB": 5}
	want := map[key]int{{"KGB", d1}: 1, {"KGB", d2}: 1}
	cloud := cloudFor(v5, want, nil, func(k key) store.CloudAvailability { return store.CloudAvailability{Physical: 10} })
	av := AvailabilityInput{Report: report(t, v5), Cloud: cloud, Ranges: readRange(), Today: d1}
	in := BalanceInput{
		Availability: av, KeyColumn: KeyResvNameID, // the fixture posts by RESV_NAME_ID (37h)
		Extract:  []v5extract.Reservation{resv("1", "RESERVED", d1, d3, "KGB")},
		Readback: []store.Readback{rbk("o1", "1", "Requested", d1, d3, "KGB", 0), rbk("o9", "", "Requested", d1, d3, "KGB", 0)},
		Ranges:   []store.ReadbackRange{{From: d1, To: d4}},
	}
	b := ComputeBalance(in, CompareAvailability(av))
	if b.NotExplained != 0 || len(b.Causes) != 1 || b.Causes[0].Cause != CauseStatus || b.Causes[0].Net != 2 || len(b.Reservations) != 1 {
		t.Errorf("causes %+v reservations %+v not explained %d", b.Causes, b.Reservations, b.NotExplained)
	}
}

// TestBalanceCloudShareOnce: OPERA Cloud-only share legs (same stay and room type, sharing with
// one guest) take one room per pair.
func TestBalanceCloudShareOnce(t *testing.T) {
	v5 := map[string]int{"KGB": 5}
	want := map[key]int{{"KGB", d1}: -3} // one single stay + two pairs = 3 rooms
	cloud := cloudFor(v5, want, nil, func(k key) store.CloudAvailability { return store.CloudAvailability{Physical: 10} })
	av := AvailabilityInput{Report: report(t, v5), Cloud: cloud, Ranges: readRange(), Today: d1}
	in := BalanceInput{
		Availability: av, KeyColumn: KeyResvNameID, // the fixture posts by RESV_NAME_ID (37h)
		Readback: []store.Readback{rbk("o1", "", "Reserved", d1, d2, "KGB", 0),
			rbk("o2", "", "Reserved", d1, d2, "KGB", 1), rbk("o3", "", "Reserved", d1, d2, "KGB", 1),
			rbk("o4", "", "Reserved", d1, d2, "KGB", 1), rbk("o5", "", "Reserved", d1, d2, "KGB", 1)},
	}
	b := ComputeBalance(in, CompareAvailability(av))
	if b.NotExplained != 0 || len(b.Causes) != 1 || b.Causes[0].Net != -3 || b.Causes[0].Reservations != 3 {
		t.Errorf("causes %+v not explained %d", b.Causes, b.NotExplained)
	}
}

// TestBlockDeducts: OPERA Cloud's configured type of the block's cloud status decides; without
// it the cloud status, else the V5 status, with DEF and ACT deducting.
func TestBlockDeducts(t *testing.T) {
	for _, tt := range []struct {
		b    V5Block
		want bool
		by   string
	}{
		{V5Block{Status: "TEN", CloudStatus: "TEN", StatusType: "DeductInv"}, true, "OPERA Cloud status configuration"},
		{V5Block{Status: "DEF", CloudStatus: "DEF", StatusType: "NonDeductInv"}, false, "OPERA Cloud status configuration"},
		{V5Block{Status: "GDEF", CloudStatus: "ACT", StatusType: "Actual"}, true, "OPERA Cloud status configuration"},
		{V5Block{Status: "GDEF", CloudStatus: "DEF"}, true, "status (DEF and ACT deduct)"},
		{V5Block{Status: "INQ"}, false, "V5 status (DEF and ACT deduct)"},
		{V5Block{Status: "ACT"}, true, "V5 status (DEF and ACT deduct)"},
	} {
		if d, by := tt.b.Deducts(); d != tt.want || by != tt.by {
			t.Errorf("%+v: %v %q, want %v %q", tt.b, d, by, tt.want, tt.by)
		}
	}
	// The balance lists every block with its decision; a non-deducting one adds nothing.
	v5 := map[string]int{"KGB": 5}
	cloud := cloudFor(v5, nil, nil, func(k key) store.CloudAvailability { return store.CloudAvailability{Physical: 10} })
	av := AvailabilityInput{Report: report(t, v5), Cloud: cloud, Ranges: readRange(), Today: d1}
	in := BalanceInput{Availability: av, KeyColumn: KeyResvNameID, RoomTypes: []v5avail.RoomType{{Code: "KGB", Rooms: 10}},
		Blocks: []V5Block{{Code: "B", Status: "DEF", ReservationType: "DBLK", CloudStatus: "DEF", StatusType: "NonDeductInv",
			Grid: map[string]map[string]int{"KGB": {d1: 4}}}}}
	b := ComputeBalance(in, CompareAvailability(av))
	if len(b.Blocks) != 1 || b.Blocks[0].Deducts || b.Blocks[0].ReservationType != "DBLK" || len(b.Cells) != 0 {
		t.Errorf("blocks %+v cells %+v", b.Blocks, b.Cells)
	}
}
