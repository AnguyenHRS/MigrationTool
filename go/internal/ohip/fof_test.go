package ohip

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestCheckIn: the stay is read from getReservation (room from currentRoomInfo, else the room
// rate), and the room assignment and check-in go to the fof paths with the body as given.
func TestCheckIn(t *testing.T) {
	var got []string
	var posted []string
	status := 201
	answer := `{"reservations":{"reservation":[{"reservationStatus":"Reserved","reservationIdList":[{"id":"904300","type":"Reservation"},{"id":"26729634","type":"Confirmation"}],"roomStay":{"currentRoomInfo":{"roomId":"0101"}}}]}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+r.URL.Path)
		if r.Method == http.MethodPost {
			b, _ := io.ReadAll(r.Body)
			posted = append(posted, string(b))
			w.WriteHeader(status)
			return
		}
		io.WriteString(w, answer)
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, stubTokens{})
	ctx := context.Background()
	if s, err := c.GetReservationStay(ctx, "904300"); err != nil || s != (ReservationStay{Status: "Reserved", Room: "0101", Confirmation: "26729634"}) {
		t.Errorf("stay %+v err %v", s, err)
	}
	answer = `{"reservations":{"reservation":[{"reservationStatus":"InHouse","roomStay":{"roomRates":[{"roomId":"0102"}]}}]}}`
	if s, err := c.GetReservationStay(ctx, "904300"); err != nil || s != (ReservationStay{Status: "InHouse", Room: "0102"}) {
		t.Errorf("stay from room rate %+v err %v", s, err)
	}
	if err := c.AssignRoom(ctx, "904300", []byte(`{"criteria":{}}`)); err != nil {
		t.Error(err)
	}
	if err := c.CheckIn(ctx, "904300", []byte(`{"reservation":{}}`)); err != nil {
		t.Error(err)
	}
	want := []string{
		"GET /rsv/v1/hotels/AJM/reservations/904300", "GET /rsv/v1/hotels/AJM/reservations/904300",
		"POST /fof/v1/hotels/AJM/reservations/904300/roomAssignments", "POST /fof/v1/hotels/AJM/reservations/904300/checkIns",
	}
	for i := range want {
		if i >= len(got) || got[i] != want[i] {
			t.Fatalf("calls %v", got)
		}
	}
	if posted[0] != `{"criteria":{}}` || posted[1] != `{"reservation":{}}` {
		t.Errorf("bodies %v", posted)
	}
	status = 400
	if err := c.CheckIn(ctx, "904300", []byte(`{}`)); !Definite(err) {
		t.Errorf("400: %v", err)
	}
}

// TestBlockLinkCalls: the room stay comes back raw from getReservation, and the link goes to
// putReservation with the body as given.
func TestBlockLinkCalls(t *testing.T) {
	var got []string
	var put string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+r.URL.Path)
		if r.Method == http.MethodPut {
			b, _ := io.ReadAll(r.Body)
			put = string(b)
			return
		}
		io.WriteString(w, `{"reservations":{"reservation":[{"roomStay":{"bookingMedium":"SM","roomRates":[{"start":"2025-11-21"}]}}]}}`)
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, stubTokens{})
	ctx := context.Background()
	stay, err := c.GetReservationRoomStay(ctx, "904252")
	if err != nil || string(stay) != `{"bookingMedium":"SM","roomRates":[{"start":"2025-11-21"}]}` {
		t.Errorf("stay %s err %v", stay, err)
	}
	if err := c.UpdateReservation(ctx, "904252", []byte(`{"reservations":[]}`)); err != nil {
		t.Error(err)
	}
	if len(got) != 2 || got[1] != "PUT /rsv/v1/hotels/AJM/reservations/904252" || put != `{"reservations":[]}` {
		t.Errorf("calls %v body %s", got, put)
	}
}
