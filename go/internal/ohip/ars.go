package ohip

import (
	"bytes"
	"context"

	"oxi2ohip/internal/ohip/gen/ars"
)

// ARAccount is what the AR step needs from an existing account.
type ARAccount struct {
	ID        string
	AccountNo string
	ProfileID string
}

// FindARAccounts returns the hotel's AR accounts with this account number.
// Operation getAccounts in docs/ohip-specs/property/v1/ars.json.
func (c *Client) FindARAccounts(ctx context.Context, accountNo string) ([]ARAccount, error) {
	const op = "getAccounts"
	hotels, nos, limit := []string{c.cfg.HotelID}, []string{accountNo}, searchLimit
	var body struct {
		AccountsDetails []struct {
			AccountID *idEntry `json:"accountId"`
			AccountNo string   `json:"accountNo"`
			ProfileID *idEntry `json:"profileId"`
		} `json:"accountsDetails"`
	}
	resp, err := c.ars.GetAccounts(ctx, &ars.GetAccountsParams{HotelIds: &hotels, AccountNo: &nos, Limit: &limit})
	if resp != nil && resp.StatusCode == 204 {
		resp.Body.Close()
		return nil, nil
	}
	if err := decode(op, &body)(resp, err); err != nil {
		return nil, err
	}
	var out []ARAccount
	for _, a := range body.AccountsDetails {
		acc := ARAccount{AccountNo: a.AccountNo}
		if a.AccountID != nil {
			acc.ID = a.AccountID.ID
		}
		if a.ProfileID != nil {
			acc.ProfileID = a.ProfileID.ID
		}
		out = append(out, acc)
	}
	return out, nil
}

// CreateARAccount posts an AR account body (JSON, built by transform.ARAccount) and
// returns the new account ID from the Location header. Operation postAccount in ars.json.
func (c *Client) CreateARAccount(ctx context.Context, body []byte) (string, error) {
	return created("postAccount")(c.ars.PostAccountWithBody(ctx, c.cfg.HotelID, "application/json", bytes.NewReader(body)))
}
