package ohip

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestHousekeepingRooms: the overview is read page by page (limit 100, offset) until hasMore is
// false, and each room keeps its housekeeping status.
func TestHousekeepingRooms(t *testing.T) {
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/hsk/v1/hotels/AJM/housekeepingOverview" {
			t.Errorf("path %s", r.URL.Path)
		}
		queries = append(queries, r.URL.RawQuery)
		room := func(id, st string) string {
			return fmt.Sprintf(`{"roomId":%q,"housekeeping":{"housekeepingRoomStatus":{"housekeepingRoomStatus":%q}}}`, id, st)
		}
		if r.URL.Query().Get("offset") == "0" {
			fmt.Fprintf(w, `{"housekeepingRoomInfo":{"hasMore":true,"housekeepingRooms":{"room":[%s,%s]}}}`, room("0101", "Clean"), room("0102", "OutOfOrder"))
			return
		}
		fmt.Fprintf(w, `{"housekeepingRoomInfo":{"hasMore":false,"housekeepingRooms":{"room":[%s]}}}`, room("0103", "Dirty"))
	}))
	defer srv.Close()
	got, err := newTestClient(t, srv.URL, stubTokens{}).HousekeepingRooms(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]RoomHK{"0101": {"Clean"}, "0102": {"OutOfOrder"}, "0103": {"Dirty"}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("rooms %v", got)
	}
	if !got["0102"].OutOfOrder() || got["0101"].OutOfOrder() {
		t.Error("OutOfOrder")
	}
	if len(queries) != 2 || queries[0] != "limit=100&offset=0" || queries[1] != "limit=100&offset=100" {
		t.Errorf("queries %v", queries)
	}
}

// TestSetRoomStatus: one PUT with the room list and the status; a refusal is a definite error.
func TestSetRoomStatus(t *testing.T) {
	var got, body string
	status := 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Method + " " + r.URL.Path
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		w.WriteHeader(status)
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, stubTokens{})
	if err := c.SetRoomStatus(context.Background(), []string{"0101", "0102"}, "Dirty"); err != nil {
		t.Fatal(err)
	}
	if got != "PUT /hsk/v1/hotels/AJM/rooms/status" {
		t.Errorf("call %s", got)
	}
	if body != `{"roomList":[{"roomId":"0101"},{"roomId":"0102"}],"housekeepingRoomStatus":"Dirty"}` {
		t.Errorf("body %s", body)
	}
	status = 400
	if err := c.SetRoomStatus(context.Background(), []string{"0101"}, "Dirty"); !Definite(err) {
		t.Errorf("400: %v", err)
	}
}

// TestOutOfOrderRanges: the reads go in 90-day windows (startDate, endDate) to the OOO or OOS
// path; a range seen in two windows is kept once; 204 is an empty window; dates lose any time.
func TestOutOfOrderRanges(t *testing.T) {
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Path+"?"+r.URL.RawQuery)
		if r.URL.Query().Get("startDate") == "2026-03-01" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		fmt.Fprint(w, `{"housekeepingRooms":{"room":[{"roomId":"0101","outOfOrder":[{"reasonCode":"RN","start":"2026-01-20","end":"2026-02-10T00:00:00","returnStatus":"Dirty"}]}]}}`)
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, stubTokens{})
	got, err := c.OutOfOrderRanges(context.Background(), "OO", "2025-12-01", "2026-03-05")
	if err != nil {
		t.Fatal(err)
	}
	want := []OutOfOrderRange{{Room: "0101", Kind: "OO", Reason: "RN", Start: "2026-01-20", End: "2026-02-10", ReturnStatus: "Dirty"}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("ranges %v", got)
	}
	wantCalls := []string{
		"/hsk/v1/hotels/AJM/rooms/outOfOrderRooms?startDate=2025-12-01&endDate=2026-02-28",
		"/hsk/v1/hotels/AJM/rooms/outOfOrderRooms?startDate=2026-03-01&endDate=2026-03-05",
	}
	if fmt.Sprint(calls) != fmt.Sprint(wantCalls) {
		t.Errorf("calls %v", calls)
	}
	calls = nil
	if _, err := c.OutOfOrderRanges(context.Background(), "OS", "2025-12-01", "2025-12-02"); err != nil || len(calls) != 1 || calls[0][:43] != "/hsk/v1/hotels/AJM/rooms/outOfServiceRooms?" {
		t.Errorf("OS read %v %v", calls, err)
	}
}

// TestSetOutOfOrder: OO and OS go to their own POST path with the body as built.
func TestSetOutOfOrder(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, r.Method+" "+r.URL.Path+" "+string(b))
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, stubTokens{})
	body, err := OutOfOrderBody([]string{"0101", "0102"}, "RN", "Dirty", "2025-12-01", "2025-12-03", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetOutOfOrder(context.Background(), "OO", body); err != nil {
		t.Fatal(err)
	}
	if err := c.SetOutOfOrder(context.Background(), "OS", body); err != nil {
		t.Fatal(err)
	}
	b := `{"criteria":{"roomRangeList":{"roomIds":["0101","0102"],"roomOutOfOrder":{"reasonCode":"RN","returnStatus":"Dirty","start":"2025-12-01","end":"2025-12-03"}}}}`
	if len(got) != 2 || got[0] != "POST /hsk/v1/hotels/AJM/rooms/outOfOrderRooms "+b || got[1] != "POST /hsk/v1/hotels/AJM/rooms/outOfServiceRooms "+b {
		t.Errorf("calls %v", got)
	}
}
