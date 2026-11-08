package ohip

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestReservationsByArrival: one search per calendar month (arrival range, PMSID asked for),
// 100 a page until hasMore is false; 204 is an empty month; only GETs. The answer's shape is the
// one UAT HRSSG gave on 2026-11-08.
func TestReservationsByArrival(t *testing.T) {
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		q := r.URL.Query()
		queries = append(queries, q.Get("arrivalStartDate")+".."+q.Get("arrivalEndDate")+" "+q.Get("limit")+" "+q.Get("offset")+" "+q.Get("resvExternalReferencesToFetch"))
		switch q.Get("arrivalStartDate") {
		case "2024-10-01":
			w.WriteHeader(http.StatusNoContent)
			return
		case "2024-11-01":
			io.WriteString(w, `{"reservations":{"reservationInfo":[],"hasMore":false}}`)
			return
		}
		n, more := 100, true
		if q.Get("offset") == "100" {
			n, more = 1, false
		}
		var infos []string
		for i := 0; i < n; i++ {
			infos = append(infos, fmt.Sprintf(`{"reservationIdList":[{"id":"%s-%d","type":"Reservation"},{"id":"C%d","idExtension":1,"type":"Confirmation"}],
				"externalReferences":[{"id":"C%d","idContext":"OPERA","idExtension":1},{"id":"79%05d","idContext":"PMSID","idExtension":1}],
				"reservationStatus":"Reserved","sharedGuests":[{"firstName":"x","lastName":"y","profileId":{"id":"1","type":"Profile"}}],
				"roomStay":{"arrivalDate":"2024-09-27","departureDate":"2024-09-29","roomType":"DXKB","roomTypeCharged":"DXTB","ratePlanCode":"BAR",
				"reservationBlock":{"blockIdList":[{"id":"162317","type":"Block"},{"id":"BLKA","type":"BlockCode"}],"blockName":"Demo"}}}`, q.Get("offset"), i, i, i, i))
		}
		fmt.Fprintf(w, `{"reservations":{"reservationInfo":[%s],"hasMore":%v}}`, strings.Join(infos, ","), more)
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, stubTokens{})
	from := time.Date(2024, 9, 26, 0, 0, 0, 0, time.UTC)
	to := time.Date(2024, 11, 3, 0, 0, 0, 0, time.UTC)
	got, err := c.ReservationsByArrival(context.Background(), from, to)
	if err != nil {
		t.Fatal(err)
	}
	want := TrackedReservation{ID: "0-0", Confirmation: "C0", PMSID: "7900000", Arrival: "2024-09-27", Departure: "2024-09-29",
		RoomType: "DXKB", RoomTypeCharged: "DXTB", RateCode: "BAR", BlockCode: "BLKA", Status: "Reserved", Shared: 1}
	if len(got) != 101 || got[0] != want || got[100].ID != "100-0" {
		t.Errorf("got %d: %+v", len(got), got[0])
	}
	wantQ := "2024-09-26..2024-09-30 100 0 PMSID|2024-09-26..2024-09-30 100 100 PMSID|2024-10-01..2024-10-31 100 0 PMSID|2024-11-01..2024-11-03 100 0 PMSID"
	if strings.Join(queries, "|") != wantQ {
		t.Errorf("queries\n%s\nwant\n%s", strings.Join(queries, "|"), wantQ)
	}
}

// A reservation without block, share or PMSID (made in OPERA Cloud) leaves them empty.
func TestTrackedWithoutLinks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"reservations":{"reservationInfo":[{"reservationIdList":[{"id":"788201","type":"Reservation"}],
			"externalReferences":[{"id":"26586835","idContext":"OPERA","idExtension":1}],"reservationStatus":"Requested","sharedGuests":[],
			"roomStay":{"arrivalDate":"2026-11-11","departureDate":"2026-11-14","roomType":"DXKB","roomTypeCharged":"DXKB","ratePlanCode":"NEWRATE"}}],"hasMore":false}}`)
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, stubTokens{})
	d := time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC)
	got, err := c.ReservationsByArrival(context.Background(), d, d)
	if err != nil || len(got) != 1 {
		t.Fatal(got, err)
	}
	if g := got[0]; g.PMSID != "" || g.BlockCode != "" || g.Shared != 0 || g.Status != "Requested" || g.ID != "788201" {
		t.Errorf("%+v", g)
	}
}
