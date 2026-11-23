package ohip

import (
	"bytes"
	"context"

	"oxi2ohip/internal/ohip/gen/crm"
)

// CashieringDetail is one entry of a profile's cashiering details at a hotel (phase 31a): its
// billing codes (profile routing), payment method and tax type.
type CashieringDetail struct {
	HotelID       string
	PaymentMethod string
	TaxType       string
	Codes         []string
	AutoPopulate  bool
}

// ProfileCashiering reads a cloud profile's cashiering details at this hotel
// (getCashieringDetails with fetchRoutingInstruction and fetchPaymentMethod), for the check
// before changeProfileCashieringDetails and the read-back after it. HTTP 204 is taken as none.
// An entry of another hotel is left out.
func (c *Client) ProfileCashiering(ctx context.Context, profileID string) ([]CashieringDetail, error) {
	const op = "getCashieringDetails"
	var body struct {
		List []struct {
			HotelID       string `json:"hotelId"`
			TaxType       string `json:"taxType"`
			PaymentMethod struct {
				Code string `json:"code"`
			} `json:"paymentMethod"`
			RoutingInstructions struct {
				BillingInstructions []struct {
					BillingCode string `json:"billingCode"`
				} `json:"billingInstructions"`
				AutoPopulateRouting bool `json:"autoPopulateRouting"`
			} `json:"routingInstructions"`
		} `json:"profileCashieringDetailList"`
	}
	yes := true
	hotels := []string{c.cfg.HotelID}
	params := &crm.GetCashieringDetailsParams{FetchRoutingInstruction: &yes, FetchPaymentMethod: &yes, HotelIds: &hotels}
	if _, err := decodeOptional(op, &body)(c.crm.GetCashieringDetails(ctx, profileID, params)); err != nil {
		return nil, err
	}
	var out []CashieringDetail
	for _, e := range body.List {
		if e.HotelID != "" && e.HotelID != c.cfg.HotelID {
			continue
		}
		d := CashieringDetail{HotelID: e.HotelID, PaymentMethod: e.PaymentMethod.Code, TaxType: e.TaxType, AutoPopulate: e.RoutingInstructions.AutoPopulateRouting}
		for _, b := range e.RoutingInstructions.BillingInstructions {
			if b.BillingCode != "" {
				d.Codes = append(d.Codes, b.BillingCode)
			}
		}
		out = append(out, d)
	}
	return out, nil
}

// ChangeProfileCashiering sends one changeProfileCashieringDetails body
// (transform.ProfileRoutingBody).
func (c *Client) ChangeProfileCashiering(ctx context.Context, profileID string, body []byte) error {
	ctx = tagged(ctx, "changeProfileCashieringDetails", body, profileID)
	const op = "changeProfileCashieringDetails"
	resp, err := c.crm.ChangeProfileCashieringDetailsWithBody(ctx, profileID, "application/json", bytes.NewReader(body))
	return commissionAnswer(op, resp, err)
}
