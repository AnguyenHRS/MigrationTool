package ohip

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestBlockReservations: getHotelReservations with blockIds, page by page (limit 20, offset)
// until a short page; each reservation with its status.
func TestBlockReservations(t *testing.T) {
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		queries = append(queries, q.Get("blockIds")+" "+q.Get("limit")+" "+q.Get("offset"))
		n := 20
		if q.Get("offset") == "20" {
			n = 1
		}
		var infos []string
		for i := 0; i < n; i++ {
			infos = append(infos, fmt.Sprintf(`{"reservationIdList":[{"id":"C%s-%d","type":"Confirmation"},{"id":"%s-%d","type":"Reservation"}],"reservationStatus":"Reserved"}`, q.Get("offset"), i, q.Get("offset"), i))
		}
		io.WriteString(w, `{"reservations":{"reservationInfo":[`+strings.Join(infos, ",")+`]}}`)
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, stubTokens{})
	got, err := c.BlockReservations(context.Background(), "159564")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 21 || got[0] != (BlockReservation{ID: "0-0", Status: "Reserved"}) || got[20].ID != "20-0" {
		t.Errorf("got %d: %+v", len(got), got)
	}
	if strings.Join(queries, "|") != "159564 20 0|159564 20 20" {
		t.Errorf("queries %v", queries)
	}
}
