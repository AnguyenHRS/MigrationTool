package ohip

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"

	"oxi2ohip/internal/ohip/gen/ars"
)

// ARPosting is an invoice or old balance of an AR account (getInvoicesPayments).
type ARPosting struct {
	Reference     string // as sent: OPERA's "[Folio No. :<n>] " prefix and the spaces removed
	TransactionNo int64
	Amount        float64
	InvoiceType   string // Normal, OldBalance, ...
}

// folioPrefix is what OPERA puts in front of an old balance's reference (UAT 2026-10-26: sent
// "MIG-AR UAT16E1", stored "[Folio No. :99160001] MIG-AR UAT16E1 ").
var folioPrefix = regexp.MustCompile(`^\[Folio No\. ?:\s*\d*\]\s*`)

// ARReference is a stored reference as it was sent.
func ARReference(stored string) string {
	return strings.TrimSpace(folioPrefix.ReplaceAllString(strings.TrimSpace(stored), ""))
}

// arInvoiceLimit is the page size of getInvoicesPayments (the spec's maximum).
const arInvoiceLimit = 50

// ARPostings returns every invoice of an AR account, zero balances included, page by page
// (getInvoicesPayments); the AR ledger finds its MIG-AR old balances in it. The server's
// reference filter is not used: it matches the stored reference exactly, and OPERA rewrites an
// old balance's reference (folioPrefix), so the filter never finds one.
func (c *Client) ARPostings(ctx context.Context, accountID string) ([]ARPosting, error) {
	var out []ARPosting
	for offset := 0; ; offset += arInvoiceLimit {
		page, more, err := c.arInvoicesPage(ctx, accountID, offset)
		if err != nil {
			return nil, err
		}
		out = append(out, page...)
		if !more || len(page) < arInvoiceLimit {
			return out, nil
		}
	}
}

func (c *Client) arInvoicesPage(ctx context.Context, accountID string, offset int) ([]ARPosting, bool, error) {
	const op = "getInvoicesPayments"
	hotels, incl, limit := []string{c.cfg.HotelID}, true, arInvoiceLimit
	fetch := []ars.GetInvoicesPaymentsParamsFetchInstructions{ars.GetInvoicesPaymentsParamsFetchInstructionsInvoices}
	p := &ars.GetInvoicesPaymentsParams{HotelIds: &hotels, InclZeroBalance: &incl, Limit: &limit, FetchInstructions: &fetch}
	if offset > 0 {
		p.Offset = &offset
	}
	var body struct {
		Details []struct {
			Invoices []struct {
				Reference     string `json:"reference"`
				TransactionNo int64  `json:"transactionNo"`
				InvoiceType   string `json:"invoiceType"`
				Amount        struct {
					Amount float64 `json:"amount"`
				} `json:"amount"`
			} `json:"invoices"`
		} `json:"details"`
		HasMore bool `json:"hasMore"`
	}
	resp, err := c.ars.GetInvoicesPayments(ctx, accountID, p)
	if resp != nil && resp.StatusCode == http.StatusNoContent {
		resp.Body.Close()
		return nil, false, nil
	}
	if err := decode(op, &body)(resp, err); err != nil {
		return nil, false, err
	}
	var out []ARPosting
	for _, d := range body.Details {
		for _, in := range d.Invoices {
			out = append(out, ARPosting{Reference: ARReference(in.Reference), TransactionNo: in.TransactionNo, Amount: in.Amount.Amount, InvoiceType: in.InvoiceType})
		}
	}
	return out, body.HasMore, nil
}

// PostOldBalance posts the body of OldBalanceBody (postAROldBalances; the hotel is in the body).
func (c *Client) PostOldBalance(ctx context.Context, body []byte) error {
	ctx = tagged(ctx, "postAROldBalances", body, "")
	return noContent("postAROldBalances")(c.ars.PostAROldBalancesWithBody(ctx, "application/json", bytes.NewReader(body)))
}

// OldBalance is one V5 open invoice for an AR account.
type OldBalance struct {
	HotelID   string
	Account   ARAccount
	Reference string // MIG-AR <invoice number>
	Date      string // YYYY-MM-DD
	FolioNo   int64
	Amount    float64 // the open balance
	Currency  string
	CashierID int
}

// OldBalanceBody is the postAROldBalances body as the hotel's template
// (docs/ohip-templates/postAROldBalances.jsonc): the open balance as the amount, `paid`, `aging`
// and `taxCodes` empty, the account with its profile (idContext OPERA), ID (type AccountId),
// number and name, the cashier, and the empty top-level links and warnings.
func OldBalanceBody(b OldBalance) ([]byte, error) {
	type uid struct {
		Type      string `json:"type"`
		IDContext string `json:"idContext,omitempty"`
		ID        string `json:"id"`
	}
	type money struct {
		Amount       float64 `json:"amount"`
		CurrencyCode string  `json:"currencyCode"`
	}
	type item struct {
		AccountID struct {
			HotelID     string `json:"hotelId"`
			ProfileID   uid    `json:"profileId"`
			AccountID   uid    `json:"accountId"`
			AccountNo   string `json:"accountNo"`
			AccountName string `json:"accountName"`
		} `json:"accountId"`
		Posting struct {
			PostingReference string            `json:"postingReference"`
			PostingRemark    string            `json:"postingRemark"`
			Date             string            `json:"date"`
			FolioNo          int64             `json:"folioNo"`
			Amount           money             `json:"amount"`
			TaxCodes         []json.RawMessage `json:"taxCodes"`
			Paid             struct{}          `json:"paid"`
		} `json:"posting"`
		Aging     struct{} `json:"aging"`
		CashierID int      `json:"cashierId"`
	}
	var it item
	a := &it.AccountID
	a.HotelID, a.AccountNo, a.AccountName = b.HotelID, b.Account.AccountNo, b.Account.Name
	a.ProfileID = uid{Type: "Profile", IDContext: "OPERA", ID: b.Account.ProfileID}
	a.AccountID = uid{Type: "AccountId", ID: b.Account.ID}
	ps := &it.Posting
	ps.PostingReference, ps.Date, ps.FolioNo = b.Reference, b.Date, b.FolioNo
	ps.Amount, ps.TaxCodes = money{b.Amount, b.Currency}, []json.RawMessage{}
	it.CashierID = b.CashierID
	return json.Marshal(struct {
		OldBalances []item            `json:"oldBalances"`
		Links       []json.RawMessage `json:"links"`
		Warnings    []json.RawMessage `json:"warnings"`
	}{[]item{it}, []json.RawMessage{}, []json.RawMessage{}})
}
