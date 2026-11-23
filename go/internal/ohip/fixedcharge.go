package ohip

import (
	"bytes"
	"context"
	"fmt"
	"io"

	"oxi2ohip/internal/ohip/gen/csh"
)

// FixedChargeKey is what makes two fixed charges of a reservation the same: transaction code,
// schedule and amount.
type FixedChargeKey struct {
	Code      string
	Start     string
	End       string
	Frequency string
	Amount    float64
}

// ReservationFixedCharges reads the fixed charges of a cloud reservation (getFixedCharges in
// csh.json), for the duplicate check before postFixedCharges and the read-back after it. HTTP
// 204 is taken as none. The spec calls type optional, but UAT answers "Reservation Id was not
// found" (OPERAWS-RSV00060) without type=Reservation (checked 2026-10-26).
func (c *Client) ReservationFixedCharges(ctx context.Context, reservationID string) ([]FixedChargeKey, error) {
	const op = "getFixedCharges"
	idContext, typ := "OPERA", "Reservation"
	params := &csh.GetFixedChargesParams{IdContext: &idContext, Type: &typ}
	var body struct {
		FixedCharges []struct {
			Charge struct {
				Transaction  struct{ Code string } `json:"transaction"`
				ChargeAmount struct {
					Amount float64 `json:"amount"`
				} `json:"chargeAmount"`
			} `json:"charge"`
			Schedule struct {
				Start     string `json:"start"`
				End       string `json:"end"`
				Frequency string `json:"frequency"`
			} `json:"schedule"`
		} `json:"fixedCharges"`
	}
	if _, err := decodeOptional(op, &body)(c.csh.GetFixedCharges(ctx, c.cfg.HotelID, reservationID, params)); err != nil {
		return nil, err
	}
	var out []FixedChargeKey
	for _, f := range body.FixedCharges {
		out = append(out, FixedChargeKey{
			Code: f.Charge.Transaction.Code, Amount: f.Charge.ChargeAmount.Amount,
			Start: firstN(f.Schedule.Start, 10), End: firstN(f.Schedule.End, 10), Frequency: f.Schedule.Frequency,
		})
	}
	return out, nil
}

// CreateFixedCharge sends one postFixedCharges body (transform.FixedChargeRequest).
func (c *Client) CreateFixedCharge(ctx context.Context, reservationID string, body []byte) error {
	ctx = tagged(ctx, "postFixedCharges", body, reservationID)
	const op = "postFixedCharges"
	resp, err := c.csh.PostFixedChargesWithBody(ctx, c.cfg.HotelID, reservationID, "application/json", bytes.NewReader(body))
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

func firstN(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
