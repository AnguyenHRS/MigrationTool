package ohip

import (
	"bytes"
	"context"
	"fmt"
	"io"

	"oxi2ohip/internal/ohip/gen/rtp"
)

// NegotiatedKey is one negotiated rate of a cloud profile: rate plan and dates (End "" = open).
type NegotiatedKey struct {
	RatePlan string
	Start    string
	End      string
}

// ProfileNegotiatedRates reads the negotiated rates of a cloud profile at this hotel
// (getNegotiatedRatesForGivenProfile), for the duplicate check before postNegotiatedRates and
// the read-back after it. HTTP 204 is taken as none. The dates are read from start/end or from
// newTimeSpan, whichever the answer carries.
func (c *Client) ProfileNegotiatedRates(ctx context.Context, profileID string) ([]NegotiatedKey, error) {
	const op = "getNegotiatedRatesForGivenProfile"
	hotel := c.cfg.HotelID
	var body struct {
		NegotiatedRates []struct {
			RatePlanCode      string `json:"ratePlanCode"`
			NegotiatedProfile []struct {
				RateInfoList []struct {
					Start       string `json:"start"`
					End         string `json:"end"`
					NewTimeSpan struct {
						StartDate string `json:"startDate"`
						EndDate   string `json:"endDate"`
					} `json:"newTimeSpan"`
				} `json:"rateInfoList"`
			} `json:"negotiatedProfile"`
		} `json:"negotiatedRates"`
	}
	if _, err := decodeOptional(op, &body)(c.rtp.GetNegotiatedRatesForGivenProfile(ctx, profileID, &rtp.GetNegotiatedRatesForGivenProfileParams{HotelCode: &hotel})); err != nil {
		return nil, err
	}
	var out []NegotiatedKey
	for _, r := range body.NegotiatedRates {
		for _, p := range r.NegotiatedProfile {
			for _, i := range p.RateInfoList {
				start, end := i.Start, i.End
				if start == "" {
					start, end = i.NewTimeSpan.StartDate, i.NewTimeSpan.EndDate
				}
				out = append(out, NegotiatedKey{RatePlan: r.RatePlanCode, Start: firstN(start, 10), End: firstN(end, 10)})
			}
		}
	}
	return out, nil
}

// NegotiatedRatesRaw returns getNegotiatedRatesForGivenProfile's answer at this hotel as OPERA
// sent it (probe negotiated, phase 59d: which IDs the answer carries for deleteNegotiatedRates).
// HTTP 204 gives nil. Read-only.
func (c *Client) NegotiatedRatesRaw(ctx context.Context, profileID string) ([]byte, error) {
	const op = "getNegotiatedRatesForGivenProfile"
	hotel := c.cfg.HotelID
	resp, err := c.rtp.GetNegotiatedRatesForGivenProfile(ctx, profileID, &rtp.GetNegotiatedRatesForGivenProfileParams{HotelCode: &hotel})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, &HTTPError{Op: op, Status: resp.StatusCode, Detail: problemText(b)}
	}
	return b, nil
}

// DeleteNegotiatedRate removes one negotiated rate of a profile at this hotel
// (deleteNegotiatedRates, phase 59d): the link of rate plan k.RatePlan that starts on k.Start.
// The path's ratePlanId is the rate plan code: getNegotiatedRatesForGivenProfile gives no other
// ID (UAT HRSSG 2026-12-07).
func (c *Client) DeleteNegotiatedRate(ctx context.Context, profileID string, k NegotiatedKey) error {
	ctx = tagged(ctx, "deleteNegotiatedRates", nil, profileID)
	const op = "deleteNegotiatedRates"
	resp, err := c.rtp.DeleteNegotiatedRates(ctx, c.cfg.HotelID, profileID, k.Start, k.RatePlan)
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

// CreateNegotiatedRates sends one postNegotiatedRates body (transform.NegotiatedRatesBody).
func (c *Client) CreateNegotiatedRates(ctx context.Context, body []byte) error {
	ctx = tagged(ctx, "postNegotiatedRates", body, "")
	const op = "postNegotiatedRates"
	resp, err := c.rtp.PostNegotiatedRatesWithBody(ctx, c.cfg.HotelID, "application/json", bytes.NewReader(body))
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
