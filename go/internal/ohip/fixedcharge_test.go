package ohip

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestFixedCharges: a reservation's fixed charges are read with getFixedCharges (HTTP 204 =
// none) and one is POSTed to the cashiering fixedCharges path; a 4xx is definite.
func TestFixedCharges(t *testing.T) {
	var got []*http.Request
	var posted []byte
	get, post := 200, 201
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r)
		if r.Method == http.MethodPost {
			posted, _ = io.ReadAll(r.Body)
			w.WriteHeader(post)
			return
		}
		if get == 204 {
			w.WriteHeader(204)
			return
		}
		io.WriteString(w, `{"fixedCharges":[{"charge":{"transaction":{"code":"1034","description":"Tickets"},"quantity":1,
			"chargeAmount":{"amount":100,"currencyCode":"SGD"}},"schedule":{"start":"2025-12-25","end":"2025-12-26","frequency":"D"}}]}`)
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, stubTokens{})
	have, err := c.ReservationFixedCharges(context.Background(), "915989")
	want := FixedChargeKey{Code: "1034", Start: "2025-12-25", End: "2025-12-26", Frequency: "D", Amount: 100}
	if err != nil || len(have) != 1 || have[0] != want {
		t.Errorf("have %v err %v", have, err)
	}
	if q := got[0].URL.Query(); got[0].Method != http.MethodGet || got[0].URL.Path != "/csh/v1/hotels/AJM/reservations/915989/fixedCharges" || q.Get("type") != "Reservation" || q.Get("idContext") != "OPERA" {
		t.Errorf("GET %s", got[0].URL)
	}
	get = 204
	if have, err := c.ReservationFixedCharges(context.Background(), "915989"); err != nil || len(have) != 0 {
		t.Errorf("204: have %v err %v", have, err)
	}
	if err := c.CreateFixedCharge(context.Background(), "915989", []byte(`{"fixedCharges":{}}`)); err != nil {
		t.Error(err)
	}
	last := got[len(got)-1]
	if last.Method != http.MethodPost || last.URL.Path != "/csh/v1/hotels/AJM/reservations/915989/fixedCharges" || string(posted) != `{"fixedCharges":{}}` {
		t.Errorf("%s %s %s", last.Method, last.URL.Path, posted)
	}
	post = 400
	if err := c.CreateFixedCharge(context.Background(), "915989", []byte(`{}`)); err == nil || !Definite(err) {
		t.Errorf("400 must be a definite error: %v", err)
	}
}
