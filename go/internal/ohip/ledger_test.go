package ohip

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestLedger: the in-house search sends roomId and searchType InHouse and drops results in
// another room; the postings come back by reference prefix, those on a folio or an AR invoice
// asked for too (phase 62a), read without a wildcard filter (UAT refuses it) and trimmed (UAT adds
// a trailing space); a posting without the prefix is dropped, its window taken from the folio
// window when the posting has none; the charge and the payment go to their paths with the bodies
// as built.
func TestLedger(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery+" "+string(b))
		switch {
		case r.Method == http.MethodPost:
			w.WriteHeader(http.StatusCreated)
		case strings.HasSuffix(r.URL.Path, "/reservations"):
			io.WriteString(w, `{"reservations":{"reservationInfo":[{"reservationIdList":[{"id":"905155","type":"Reservation"}],"roomStay":{"roomId":"0101"}},
				{"reservationIdList":[{"id":"999","type":"Reservation"}],"roomStay":{"roomId":"0202"}}]}}`)
		default:
			io.WriteString(w, `{"reservationFolioInformation":[{"folioWindows":[{"folioWindowNo":2,"folios":[{"postings":[
				{"reference":"MIG-GL 293489/2 ","transactionCode":"9000","postedAmount":{"amount":-10},"transactionType":"Payment"},
				{"reference":"OTHER","postedAmount":{"amount":5}}]}]},
				{"folioWindowNo":1,"folios":[{"postings":[{"reference":"MIG-GL 293489/1","transactionCode":"9451","folioWindowNo":1,"postedAmount":{"amount":10},"transactionType":"Revenue"}]}]}]}]}`)
		}
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, stubTokens{})
	ctx := context.Background()
	ids, err := c.InHouseInRoom(ctx, "0101")
	if err != nil || len(ids) != 1 || ids[0] != "905155" || !strings.Contains(got[0], "roomId=0101") || !strings.Contains(got[0], "searchType=InHouse") {
		t.Errorf("in house %v %v %s", ids, err, got[0])
	}
	ps, err := c.GuestPostings(ctx, "905155", "MIG-GL ")
	if err != nil || len(ps) != 2 || ps[0] != (Posting{Window: 2, Reference: "MIG-GL 293489/2", TransactionCode: "9000", Amount: -10, Type: "Payment"}) || ps[1].Window != 1 {
		t.Errorf("postings %+v %v", ps, err)
	}
	if !strings.Contains(got[1], "/csh/v1/hotels/AJM/transactions?") || !strings.Contains(got[1], "reservationList=905155") || strings.Contains(got[1], "WildCard") ||
		!strings.Contains(got[1], "includeTransactionsWithFolioNo=true") || !strings.Contains(got[1], "includeTransactionsWithARInvoiceNo=true") {
		t.Errorf("read %s", got[1])
	}
	p := LedgerPosting{HotelID: "AJM", ReservationID: "905155", CashierID: 24, Window: 1, Amount: 10, Currency: "SGD", Reference: "MIG-GL 293489/1", Remark: "V5 guest balance"}
	cb, _ := ChargeBody(p, "9451")
	if err := c.PostCharge(ctx, "905155", cb); err != nil {
		t.Fatal(err)
	}
	p.Window, p.Reference = 2, "MIG-GL 293489/2"
	pb, _ := PaymentBody(p, "CA")
	if err := c.PostPayment(ctx, "905155", pb); err != nil {
		t.Fatal(err)
	}
	wantCharge := `POST /csh/v1/hotels/AJM/reservations/905155/charges? {"criteria":{"charges":{"postingQuantity":1,"usePackageAllowance":false,"price":{"amount":10,"currencyCode":"SGD"},"postingReference":"MIG-GL 293489/1","postingRemark":"MIG-GL 293489/1","folioWindowNo":1,"transactionCode":9451,"applyRoutingInstructions":false},"reservationId":{"idContext":"OPERA","id":"905155","type":"Reservation"},"cashierId":24,"hotelId":"AJM","postIt":false}}`
	wantPay := `POST /csh/v1/hotels/AJM/reservations/905155/payments? {"criteria":{"hotelId":"AJM","reservationId":{"id":"905155","type":"Reservation"},"cashierId":24,"paymentMethod":{"paymentMethod":"CA","folioView":2},"postingAmount":{"amount":10,"currencyCode":"SGD"},"postingReference":"MIG-GL 293489/2","postingRemark":"V5 guest balance","folioWindowNo":2,"action":"Billing"}}`
	if b, _ := ChargeBody(p, "MISC"); !strings.Contains(string(b), `"transactionCode":"MISC"`) {
		t.Errorf("non-numeric code %s", b)
	}
	if got[2] != wantCharge || got[3] != wantPay {
		t.Errorf("posts\n%s\n%s", got[2], got[3])
	}
}
