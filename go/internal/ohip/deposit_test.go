package ohip

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestDeposit: the state comes from getReservation with TotalDepositPaid and RevenuesAndBalances
// (currency from the stay's total, else a rate's, else the balances); the deposit is posted to the
// reservation's depositPayments with the body as built.
func TestDeposit(t *testing.T) {
	var got []string
	answer := `{"reservations":{"reservation":[{"roomStay":{"arrivalDate":"2025-12-01","roomRates":[{"total":{"amount":300,"currencyCode":"SGD"}}]},
		"cashiering":{"revenuesAndBalances":{"totalDepositPaid":{"amount":10.5},"balance":{"amount":0,"currencyCode":"SGD"}}}}]}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery+" "+string(b))
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusCreated)
			return
		}
		io.WriteString(w, answer)
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, stubTokens{})
	d, err := c.DepositState(context.Background(), "901")
	if err != nil || d != (Deposit{Paid: 10.5, Currency: "SGD", Arrival: "2025-12-01"}) {
		t.Errorf("state %+v %v", d, err)
	}
	if !strings.Contains(got[0], "/rsv/v1/hotels/AJM/reservations/901?") || !strings.Contains(got[0], "fetchInstructions=TotalDepositPaid") || !strings.Contains(got[0], "fetchInstructions=RevenuesAndBalances") {
		t.Errorf("read %s", got[0])
	}
	body, err := DepositBody("AJM", "901", 7, "CA", 147601.24, "BTN", "MIG-DEP 323443", "V5 deposit paid 2026-07-30")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.PostDeposit(context.Background(), "901", body); err != nil {
		t.Fatal(err)
	}
	want := `POST /csh/v1/hotels/AJM/reservations/901/depositPayments? {"criteria":{"hotelId":"AJM","reservationId":{"id":"901","type":"Reservation"},"paymentMethod":{"paymentMethod":"CA"},"postingAmount":{"amount":147601.24,"currencyCode":"BTN"},"postingReference":"MIG-DEP 323443","postingRemark":"V5 deposit paid 2026-07-30","folioWindowNo":1,"cashierId":7}}`
	if got[1] != want {
		t.Errorf("post\n%s\nwant\n%s", got[1], want)
	}
}
