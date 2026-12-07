package ohip

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"

	"oxi2ohip/internal/ohip/gen/ars"
)

// ARAccount is what the AR step needs from an existing account.
type ARAccount struct {
	ID        string
	AccountNo string
	ProfileID string
	Name      string // accountName (AR ledger: sent with an old balance)
}

// FindARAccounts returns the hotel's AR accounts with this account number.
// Operation getAccounts in docs/ohip-specs/property/v1/ars.json.
func (c *Client) FindARAccounts(ctx context.Context, accountNo string) ([]ARAccount, error) {
	nos := []string{accountNo}
	accs, _, err := c.arAccountsPage(ctx, &ars.GetAccountsParams{AccountNo: &nos}, 0)
	return accs, err
}

// arListLimit is the page size of getAccounts: UAT refuses more than 20 (HTTP 400
// OPERAWS-ODE09998, 2026-10-26).
const arListLimit = 20

// ListARAccounts returns the hotel's AR accounts, page by page (getAccounts, read-only); accountNo
// and name narrow the list when set (OPERA matches the name as it does in the AR search screen).
func (c *Client) ListARAccounts(ctx context.Context, accountNo, name string) ([]ARAccount, error) {
	var out []ARAccount
	for offset := 0; ; offset += arListLimit {
		p := &ars.GetAccountsParams{}
		if accountNo != "" {
			p.AccountNo = &[]string{accountNo}
		}
		if name != "" {
			p.AccountName = &name
		}
		page, more, err := c.arAccountsPage(ctx, p, offset)
		if err != nil {
			return nil, err
		}
		out = append(out, page...)
		// A page shorter than asked ends the list too: a server that leaves hasMore out cannot loop.
		if !more || len(page) < arListLimit {
			return out, nil
		}
	}
}

// arAccountsPage reads one page of getAccounts for the hotel; more is the answer's hasMore.
func (c *Client) arAccountsPage(ctx context.Context, p *ars.GetAccountsParams, offset int) ([]ARAccount, bool, error) {
	const op = "getAccounts"
	hotels, limit := []string{c.cfg.HotelID}, arListLimit
	p.HotelIds, p.Limit = &hotels, &limit
	if offset > 0 {
		p.Offset = &offset
	}
	var body struct {
		AccountsDetails []struct {
			AccountID   *idEntry `json:"accountId"`
			AccountNo   string   `json:"accountNo"`
			AccountName string   `json:"accountName"`
			ProfileID   *idEntry `json:"profileId"`
		} `json:"accountsDetails"`
		HasMore bool `json:"hasMore"`
	}
	resp, err := c.ars.GetAccounts(ctx, p)
	if resp != nil && resp.StatusCode == 204 {
		resp.Body.Close()
		return nil, false, nil
	}
	if err := decode(op, &body)(resp, err); err != nil {
		return nil, false, err
	}
	var out []ARAccount
	for _, a := range body.AccountsDetails {
		acc := ARAccount{AccountNo: a.AccountNo, Name: a.AccountName}
		if a.AccountID != nil {
			acc.ID = a.AccountID.ID
		}
		if a.ProfileID != nil {
			acc.ProfileID = a.ProfileID.ID
		}
		out = append(out, acc)
	}
	return out, body.HasMore, nil
}

// CreateARAccount posts an AR account body (JSON, built by transform.ARAccount) and
// returns the new account ID from the Location header. Operation postAccount in ars.json.
func (c *Client) CreateARAccount(ctx context.Context, body []byte) (string, error) {
	ctx = tagged(ctx, "postAccount", body, "")
	return created("postAccount")(c.ars.PostAccountWithBody(ctx, c.cfg.HotelID, "application/json", bytes.NewReader(body)))
}

// DeleteARAccount removes an AR account of this hotel by its cloud ID (deleteAccount, phase 59d:
// an AR number changed in V5, decision Q4). Path only, no body.
func (c *Client) DeleteARAccount(ctx context.Context, accountID string) error {
	ctx = tagged(ctx, "deleteAccount", nil, accountID)
	const op = "deleteAccount"
	resp, err := c.ars.DeleteAccount(ctx, c.cfg.HotelID, accountID)
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &HTTPError{Op: op, Status: resp.StatusCode, Detail: problemText(b)}
	}
	return nil
}

// GetARAccount reads one AR account with its comments (getAccount, fetchInstructions Account and
// Comments), as OPERA Cloud returns it: Update missing data, AR type and AR note (phase 44).
func (c *Client) GetARAccount(ctx context.Context, accountID string) (json.RawMessage, error) {
	fetch := []ars.GetAccountParamsFetchInstructions{"Account", "Comments"}
	var raw json.RawMessage
	err := decode("getAccount", &raw)(c.ars.GetAccount(ctx, c.cfg.HotelID, accountID, &ars.GetAccountParams{FetchInstructions: &fetch}))
	return raw, err
}

// UpdateARAccount sends a putAccount body (transform.ARAccountTypeBody, phase 44a). Never
// repeated by Retry: the next check reads OPERA Cloud first.
func (c *Client) UpdateARAccount(ctx context.Context, accountID string, body []byte) error {
	ctx = tagged(NoRepeat(ctx), "putAccount", body, accountID)
	return noContent("putAccount")(c.ars.PutAccountWithBody(ctx, c.cfg.HotelID, accountID, "application/json", bytes.NewReader(body)))
}

// AddARNote posts one AR_NOTES comment (transform.ARNoteBody, phase 44b); never repeated by Retry.
func (c *Client) AddARNote(ctx context.Context, accountID string, body []byte) error {
	ctx = tagged(NoRepeat(ctx), "postAccountComment", body, accountID)
	return noContent("postAccountComment")(c.ars.PostAccountCommentWithBody(ctx, c.cfg.HotelID, accountID, "application/json", bytes.NewReader(body)))
}
