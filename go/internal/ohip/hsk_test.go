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
