package ohip

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestARLedger: the account lookup keeps the name; the invoices are read by reference (zero
// balances included) and matched trimmed; the old balance goes to /ars/v1/oldBalances in the
// shape of the hotel's template.
func TestARLedger(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery+" "+string(b))
		switch {
		case r.Method == http.MethodPost:
			w.WriteHeader(http.StatusCreated)
		case r.URL.Path == "/ars/v1/accounts":
			io.WriteString(w, `{"accountsDetails":[{"accountId":{"id":"4021","type":"AccountId"},"accountNo":"CO001","accountName":"AR Others","profileId":{"id":"77","type":"Profile"}}]}`)
		default:
			// As UAT stores an old balance (2026-10-26): the folio number put in front, a space after.
			io.WriteString(w, `{"details":[{"invoices":[{"reference":"[Folio No. :13190876] MIG-AR 41193 ","transactionNo":4792238,"invoiceType":"OldBalance","amount":{"amount":10}},{"reference":"OTHER","amount":{"amount":5}}]}],"hasMore":false}`)
		}
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, stubTokens{})
	ctx := context.Background()
	accs, err := c.FindARAccounts(ctx, "CO001")
	if err != nil || len(accs) != 1 || accs[0] != (ARAccount{ID: "4021", AccountNo: "CO001", ProfileID: "77", Name: "AR Others"}) {
		t.Fatalf("accounts %+v %v", accs, err)
	}
	ps, err := c.ARPostings(ctx, "4021")
	if err != nil || len(ps) != 2 || ps[0] != (ARPosting{Reference: "MIG-AR 41193", TransactionNo: 4792238, Amount: 10, InvoiceType: "OldBalance"}) || ps[1].Reference != "OTHER" {
		t.Errorf("postings %+v %v", ps, err)
	}
	if !strings.Contains(got[1], "/ars/v1/invoicePayments/accounts/4021?") || strings.Contains(got[1], "reference=") || !strings.Contains(got[1], "inclZeroBalance=true") {
		t.Errorf("read %s", got[1])
	}
	body, err := OldBalanceBody(OldBalance{HotelID: "AJM", Account: accs[0], Reference: "MIG-AR 41193", Date: "2026-08-12",
		FolioNo: 13190876, Amount: 10.5, Currency: "SGD", CashierID: 24})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.PostOldBalance(ctx, body); err != nil {
		t.Fatal(err)
	}
	want := `POST /ars/v1/oldBalances? {"oldBalances":[{"accountId":{"hotelId":"AJM","profileId":{"type":"Profile","idContext":"OPERA","id":"77"},"accountId":{"type":"AccountId","id":"4021"},"accountNo":"CO001","accountName":"AR Others"},"posting":{"postingReference":"MIG-AR 41193","postingRemark":"","date":"2026-08-12","folioNo":13190876,"amount":{"amount":10.5,"currencyCode":"SGD"},"taxCodes":[],"paid":{}},"aging":{},"cashierId":24}],"links":[],"warnings":[]}`
	if got[2] != want {
		t.Errorf("post\n%s\nwant\n%s", got[2], want)
	}
}
