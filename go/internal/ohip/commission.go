package ohip

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"

	"oxi2ohip/internal/ohip/gen/crm"
)

// CommissionAccountKey is one commission account of a cloud profile: hotel, bank account ID and
// commission code.
type CommissionAccountKey struct {
	HotelID     string
	BankAccount string
	Code        string
}

// ProfileCommissionAccounts reads a cloud profile's commission accounts at this hotel
// (getProfileCommissionAccount, hotelIds), for the check before setProfileCommissionAccount and
// the read-back after it. HTTP 204 is taken as none. UAT 2026-11-04: an agent without one
// answers 200 with an empty profileCommissionAccountInfoList.
func (c *Client) ProfileCommissionAccounts(ctx context.Context, profileID string) ([]CommissionAccountKey, error) {
	const op = "getProfileCommissionAccount"
	var body struct {
		List []struct {
			BankAccount struct {
				HotelID       string `json:"hotelId"`
				BankAccountID struct {
					ID string `json:"id"`
				} `json:"bankAccountId"`
			} `json:"bankAccount"`
			CommissionCode struct {
				Code string `json:"code"`
			} `json:"commissionCode"`
		} `json:"profileCommissionAccountInfoList"`
	}
	hotels := []string{c.cfg.HotelID}
	if _, err := decodeOptional(op, &body)(c.crm.GetProfileCommissionAccount(ctx, profileID, &crm.GetProfileCommissionAccountParams{HotelIds: &hotels})); err != nil {
		return nil, err
	}
	var out []CommissionAccountKey
	for _, a := range body.List {
		out = append(out, CommissionAccountKey{HotelID: a.BankAccount.HotelID, BankAccount: a.BankAccount.BankAccountID.ID, Code: a.CommissionCode.Code})
	}
	return out, nil
}

// AddProfileCommissionAccount sends one postProfileCommissionAccount body
// (transform.CommissionAccountBody): a profile without a commission account at the hotel. UAT
// 2026-11-04: the PUT answers HTTP 400 "Profile commission account not found." for such a profile.
func (c *Client) AddProfileCommissionAccount(ctx context.Context, profileID string, body []byte) error {
	ctx = tagged(ctx, "postProfileCommissionAccount", body, profileID)
	const op = "postProfileCommissionAccount"
	resp, err := c.crm.PostProfileCommissionAccountWithBody(ctx, profileID, "application/json", bytes.NewReader(body))
	return commissionAnswer(op, resp, err)
}

// SetProfileCommissionAccount sends one setProfileCommissionAccount body: it changes the
// profile's existing commission account at the hotel.
func (c *Client) SetProfileCommissionAccount(ctx context.Context, profileID string, body []byte) error {
	ctx = tagged(ctx, "setProfileCommissionAccount", body, profileID)
	const op = "setProfileCommissionAccount"
	resp, err := c.crm.SetProfileCommissionAccountWithBody(ctx, profileID, "application/json", bytes.NewReader(body))
	return commissionAnswer(op, resp, err)
}

// DeleteProfileCommissionAccount removes the profile's commission account k (the user's request
// 2026-11-05): the PUT does not change the bank account, so a new one is deleted, then posted.
// The query uses the values getProfileCommissionAccount returns (the user's decision), with
// profileType and profileContext from its profileId. UAT 2026-11-05 without those two: HTTP 400
// "Profile commission account not found." (with or without bankAccountIdType and validatePending);
// without hotelId: HTTP 400 "Invalid Webservice Request".
func (c *Client) DeleteProfileCommissionAccount(ctx context.Context, profileID string, k CommissionAccountKey) error {
	ctx = tagged(ctx, "deleteProfileCommissionAccount", nil, profileID)
	const op = "deleteProfileCommissionAccount"
	// The types and context getProfileCommissionAccount returns for the profile and bank account.
	profileType, profileContext, bankType := "Profile", "OPERA", "BankAccountId"
	resp, err := c.crm.DeleteProfileCommissionAccount(ctx, profileID, &crm.DeleteProfileCommissionAccountParams{
		HotelId: &k.HotelID, ProfileType: &profileType, ProfileContext: &profileContext,
		BankAccountId: &k.BankAccount, BankAccountIdType: &bankType, CommissionCode: &k.Code,
	})
	return commissionAnswer(op, resp, err)
}

func commissionAnswer(op string, resp *http.Response, err error) error {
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
