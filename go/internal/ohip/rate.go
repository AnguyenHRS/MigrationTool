package ohip

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strings"

	"oxi2ohip/internal/ohip/gen/rtp"
)

// Rate plans (phase 13): a V5 rate code is created with postRatePlan, then its schedules
// with postRatePlanSchedules. Operations in docs/ohip-operations.md; spec rtp.json.

// RatePlanHit is what getRatePlan tells about an existing rate plan.
type RatePlanHit struct {
	Found bool
	// SchedulesDefined is ratePlanScheduleInfo.schedulesDefined: the plan has schedules. It
	// tells whether a schedules post whose answer was lost arrived, without a second post.
	SchedulesDefined bool
}

// GetRatePlan reads one rate plan of the hotel by code. A 404, or an answer without that
// rate plan, is "not found" (no error).
func (c *Client) GetRatePlan(ctx context.Context, code string) (RatePlanHit, error) {
	const op = "getRatePlan"
	fetch := []rtp.GetRatePlanParamsFetchInstructions{"PrimaryDetails"}
	var body rtp.RatePlanInfo
	err := decode(op, &body)(c.rtp.GetRatePlan(ctx, c.cfg.HotelID, code, &rtp.GetRatePlanParams{FetchInstructions: &fetch}))
	var he *HTTPError
	if errors.As(err, &he) && he.Status == http.StatusNotFound {
		return RatePlanHit{}, nil
	}
	if err != nil {
		return RatePlanHit{}, err
	}
	if body.RatePlans == nil {
		return RatePlanHit{}, nil
	}
	for _, p := range *body.RatePlans {
		// Only an exact match counts, as for blocks.
		if p.RatePlanCode == nil || !strings.EqualFold(*p.RatePlanCode, code) {
			continue
		}
		hit := RatePlanHit{Found: true}
		if p.RatePlanScheduleInfo != nil && p.RatePlanScheduleInfo.SchedulesDefined != nil {
			hit.SchedulesDefined = *p.RatePlanScheduleInfo.SchedulesDefined
		}
		return hit, nil
	}
	return RatePlanHit{}, nil
}

// CreateRatePlan posts a rate plan. The cloud key of a rate plan is its code, so no ID is
// read from the answer.
func (c *Client) CreateRatePlan(ctx context.Context, body []byte) error {
	return noContent("postRatePlan")(c.rtp.PostRatePlanWithBody(ctx, c.cfg.HotelID, "application/json", bytes.NewReader(body)))
}

// CreateRatePlanSchedules posts the schedules of a rate plan.
func (c *Client) CreateRatePlanSchedules(ctx context.Context, code string, body []byte) error {
	return noContent("postRatePlanSchedules")(c.rtp.PostRatePlanSchedulesWithBody(ctx, c.cfg.HotelID, code, "application/json", bytes.NewReader(body)))
}
