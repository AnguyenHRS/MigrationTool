package ohip

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestBlockExists(t *testing.T) {
	tests := []struct {
		name string
		body string
		want bool
	}{
		{"exact match", `{"blockSummaries":{"blockInfo":[{"block":{"blockCode":"KAY060626X","hotelId":"AJM"}}]}}`, true},
		{"empty blockInfo (original tool's miss)", `{"blockSummaries":{"blockInfo":[]}}`, false},
		{"no blockSummaries", `{}`, false},
		{"looser match only", `{"blockSummaries":{"blockInfo":[{"block":{"blockCode":"KAY060626XY","hotelId":"AJM"}}]}}`, false},
		{"other hotel", `{"blockSummaries":{"blockInfo":[{"block":{"blockCode":"KAY060626X","hotelId":"OTHER"}}]}}`, false},
		{"case differs", `{"blockSummaries":{"blockInfo":[{"block":{"blockCode":"kay060626x"}}]}}`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got *http.Request
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = r
				fmt.Fprint(w, tt.body)
			}))
			defer srv.Close()
			ok, err := newTestClient(t, srv.URL, stubTokens{}).BlockExists(context.Background(), "KAY060626X")
			if err != nil || ok != tt.want {
				t.Errorf("BlockExists = %v, %v; want %v", ok, err, tt.want)
			}
			q := got.URL.Query()
			if got.Method != http.MethodGet || got.URL.Path != "/blk/v1/blocks" || q.Get("blockCode") != "KAY060626X" || q.Get("hotelId") != "AJM" {
				t.Errorf("request %s %s", got.Method, got.URL)
			}
		})
	}
}

// statsBody is an inventoryStatistics answer in the shape UAT returned on 2026-10-09.
func statsBody(nights []string, house, dxkb int) string {
	var hs, rs []string
	for _, n := range nights {
		hs = append(hs, fmt.Sprintf(`{"statisticDate":%q,"inventory":[{"code":"PhysicalRooms","value":107},{"code":"AvailableRooms","value":%d},{"code":"AvailableRoomsExcludingOverbooking","value":1}]}`, n, house))
		rs = append(rs, fmt.Sprintf(`{"statisticDate":%q,"inventory":[{"code":"SequenceId","value":3},{"code":"AvailableRooms","value":%d},`+
			`{"code":"PhysicalRooms","value":10},{"code":"OutOfOrderRooms","value":1},{"code":"OverBookingRooms","value":2},{"code":"BlkDeductNpu","value":3},{"code":"RoomsSold","value":4}]}`, n, dxkb))
	}
	return `[{"hotelName":"x","reportCode":"RoomsAvailabilitySummary","statistics":[
	  {"statCategoryCode":"HotelCode","statCode":"AJM","statisticDate":[` + strings.Join(hs, ",") + `]},
	  {"statCategoryCode":"HotelCode","statCode":"OTHER","statisticDate":[` + strings.Join(hs, ",") + `]},
	  {"statCategoryCode":"HotelRoomCode","statCode":"DXKB","statCodeClass":"DELUXE","statisticDate":[` + strings.Join(rs, ",") + `]}]}]`
}

func TestGetAvailability(t *testing.T) {
	var reqs []*http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqs = append(reqs, r)
		q := r.URL.Query()
		start, _ := time.Parse(time.DateOnly, q.Get("dateRangeStart"))
		end, _ := time.Parse(time.DateOnly, q.Get("dateRangeEnd"))
		var nights []string
		for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
			nights = append(nights, d.Format(time.DateOnly))
		}
		fmt.Fprint(w, statsBody(nights, 66, 4))
	}))
	defer srv.Close()

	from := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	to := from.AddDate(0, 0, 99) // 100 nights: windows of 62 + 38
	a, err := newTestClient(t, srv.URL, stubTokens{}).GetAvailability(context.Background(), from, to)
	if err != nil {
		t.Fatal(err)
	}
	if len(reqs) != 2 {
		t.Fatalf("%d requests, want 2 windows", len(reqs))
	}
	wantWindows := [][2]string{{"2026-06-01", "2026-08-01"}, {"2026-08-02", "2026-09-08"}}
	for i, r := range reqs {
		q := r.URL.Query()
		if r.Method != http.MethodGet || r.URL.Path != "/inv/v1/hotels/AJM/inventoryStatistics" || q.Get("reportCode") != "RoomsAvailabilitySummary" {
			t.Errorf("request %d: %s %s", i, r.Method, r.URL)
		}
		if got := [2]string{q.Get("dateRangeStart"), q.Get("dateRangeEnd")}; got != wantWindows[i] {
			t.Errorf("window %d = %v, want %v", i, got, wantWindows[i])
		}
		// Without these flags the report has no availability figures (UAT probe); the room type
		// details are asked in the same call (phase 20g2).
		if names, vals := q["parameterName"], q["parameterValue"]; strings.Join(names, ",") != "HouseAvailRoomsYN,RoomAvailRoomsYN,RoomPhysicalRoomsYN,RoomOOOYN,RoomOverBookingYN,RoomBlkDeductNpuYN" || strings.Join(vals, ",") != "Y,Y,Y,Y,Y,Y" {
			t.Errorf("flags %v = %v", names, vals)
		}
	}
	if len(a.House) != 100 || a.House["2026-06-01"] != 66 || a.House["2026-09-08"] != 66 {
		t.Errorf("house: %d nights, first %d", len(a.House), a.House["2026-06-01"])
	}
	if len(a.RoomTypes) != 1 || a.RoomTypes["DXKB"]["2026-08-02"] != 4 {
		t.Errorf("room types: %v", a.RoomTypes["DXKB"]["2026-08-02"])
	}
	if d := a.Details["DXKB"]["2026-08-02"]; d != (RoomNight{Physical: 10, OutOfOrder: 1, Overbooking: 2, BlockNPU: 3}) || len(a.Details["DXKB"]) != 100 {
		t.Errorf("details %+v", d)
	}
}

func TestGetAvailabilityError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		fmt.Fprint(w, `{"title":"Date range exceeds 62 days"}`)
	}))
	defer srv.Close()
	d := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	_, err := newTestClient(t, srv.URL, stubTokens{}).GetAvailability(context.Background(), d, d)
	if err == nil || !strings.Contains(err.Error(), "HTTP 400 (Date range exceeds 62 days)") || !strings.Contains(err.Error(), "2026-06-01..2026-06-01") {
		t.Errorf("err = %v", err)
	}
}

// TestBlockInventory: a 20-night read is split in two (14 + 6 nights); a room type without
// inventory on a night is left out (counts as 0).
func TestBlockInventory(t *testing.T) {
	var reqs []*http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqs = append(reqs, r)
		d := r.URL.Query().Get("arrivalDate")
		fmt.Fprintf(w, `{"blockAvailability":{"blockAvailability":[{"stayDate":%q,"roomInfo":[{"roomType":"DXTB","inventory":2},{"roomType":"DXKB"}]}]}}`, d)
	}))
	defer srv.Close()
	from := time.Date(2025, 11, 21, 0, 0, 0, 0, time.UTC)
	got, err := newTestClient(t, srv.URL, stubTokens{}).BlockInventory(context.Background(), "159098", from, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(reqs) != 2 || reqs[0].URL.Query().Get("nights") != "14" || reqs[1].URL.Query().Get("arrivalDate") != "2025-12-05" || reqs[1].URL.Query().Get("nights") != "6" {
		t.Errorf("requests %v", reqs)
	}
	if !strings.HasSuffix(reqs[0].URL.Path, "/blocks/159098/availability") || reqs[0].Method != http.MethodGet {
		t.Errorf("request %s %s", reqs[0].Method, reqs[0].URL)
	}
	if got["DXTB"]["2025-11-21"] != 2 || got["DXTB"]["2025-12-05"] != 2 || len(got["DXKB"]) != 0 {
		t.Errorf("inventory %v", got)
	}
}

// TestBlockRates (phase 36c): the Rates grid is read with getBlock (RateGrid, Rates), 14 nights
// per call; the Initial group and nights without a rate are not rates.
func TestBlockRates(t *testing.T) {
	var reqs []*http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqs = append(reqs, r)
		d := r.URL.Query().Get("startDate")
		fmt.Fprintf(w, `{"blocks":{"blockInfo":[{"block":{"roomAllocations":{"roomAllocationType":[`+
			`{"allocation":"Initial","roomAllocationInfo":[{"stayDate":%q,"roomGridDetails":[{"roomType":"DXKB","inventory":{"onePerson":2}}]}]},`+
			`{"allocation":"Rates","roomAllocationInfo":[{"stayDate":%q,"roomGridDetails":[{"roomType":"DXKB","rate":{"onePerson":150,"twoPerson":170,"threePerson":0,"fourPerson":0}},{"roomType":"DXTB"}]}]}]}}}]}}`, d, d)
	}))
	defer srv.Close()
	from := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	got, err := newTestClient(t, srv.URL, stubTokens{}).BlockRates(context.Background(), "164611", from, 16)
	if err != nil {
		t.Fatal(err)
	}
	q := reqs[0].URL.Query()
	if len(reqs) != 2 || reqs[0].Method != http.MethodGet || !strings.HasSuffix(reqs[0].URL.Path, "/blocks/164611") ||
		q.Get("numberOfDays") != "14" || q.Get("roomAllocationCriteria") != "Rates" || !strings.Contains(reqs[0].URL.RawQuery, "RateGrid") ||
		reqs[1].URL.Query().Get("startDate") != "2026-12-29" || reqs[1].URL.Query().Get("numberOfDays") != "2" {
		t.Errorf("requests %v", reqs)
	}
	if got["DXKB"]["2026-12-15"] != (BlockRate{150, 170, 0, 0}) || len(got["DXTB"]) != 0 || len(got) != 1 {
		t.Errorf("rates %v", got)
	}
}

// TestBlockGrid (phase 59j): getBlock with the asked allocation criteria, 14 nights per call;
// occupancies are summed, other groups and room types without inventory are left out. The
// answer's shape is the one read on UAT 168573 (2026-12-10).
func TestBlockGrid(t *testing.T) {
	var reqs []*http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqs = append(reqs, r)
		d := r.URL.Query().Get("startDate")
		fmt.Fprintf(w, `{"blocks":{"blockInfo":[{"block":{"roomAllocations":{"roomAllocationType":[`+
			`{"allocation":"Initial","roomAllocationInfo":[{"stayDate":"%sT00:00:00","roomGridDetails":[{"roomType":"DXKB","inventory":{"onePerson":2}}]}]},`+
			`{"allocation":"Pickup","roomAllocationInfo":[{"stayDate":%q,"roomGridDetails":[{"roomType":"DXKB","inventory":{"onePerson":1,"twoPerson":1,"threePerson":0,"fourPerson":0}},{"roomType":"DXTB"}]}]},`+
			`{"allocation":"Available","roomAllocationInfo":[{"stayDate":%q,"roomGridDetails":[{"roomType":"DXKB","inventory":{"onePerson":9}}]}]}]}}}]}}`, d, d, d)
	}))
	defer srv.Close()
	from := time.Date(2027, 8, 17, 0, 0, 0, 0, time.UTC)
	got, err := newTestClient(t, srv.URL, stubTokens{}).BlockGrid(context.Background(), "168573", from, 15, "Initial", "Pickup")
	if err != nil {
		t.Fatal(err)
	}
	q := reqs[0].URL.Query()
	if len(reqs) != 2 || reqs[0].Method != http.MethodGet || !strings.HasSuffix(reqs[0].URL.Path, "/blocks/168573") ||
		q.Get("numberOfDays") != "14" || strings.Join(q["roomAllocationCriteria"], ",") != "Initial,Pickup" || q.Get("startDate") != "2027-08-17" ||
		reqs[1].URL.Query().Get("startDate") != "2027-08-31" || reqs[1].URL.Query().Get("numberOfDays") != "1" {
		t.Errorf("requests %v", reqs)
	}
	if got["Initial"]["DXKB"]["2027-08-17"] != 2 || got["Pickup"]["DXKB"]["2027-08-17"] != 2 || got["Pickup"]["DXKB"]["2027-08-31"] != 2 ||
		len(got["Pickup"]["DXTB"]) != 0 || len(got) != 2 {
		t.Errorf("grid %v", got)
	}
}
