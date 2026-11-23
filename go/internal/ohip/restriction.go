package ohip

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"oxi2ohip/internal/ohip/gen/blk"
	"oxi2ohip/internal/ohip/gen/par"
)

// Restrictions (phase 14): hotel restrictions with par postRestriction, block restrictions with
// blk postBlockRestriction; each is read first (getRestrictionsByDateRange,
// getBlockRestrictions) so a lost answer is never posted twice. Operations in
// docs/ohip-operations.md; field names checked in par.json (restrictionSetType) and blk.json
// (blockRestrictionType).

// RestrictionHit is one restriction OPERA Cloud holds. Days are Monday to Sunday.
type RestrictionHit struct {
	Code         string  `json:"code"`
	End          string  `json:"end"`
	House        bool    `json:"house,omitempty"`
	RatePlanCode string  `json:"ratePlanCode,omitempty"`
	RoomClass    string  `json:"roomClass,omitempty"`
	RoomType     string  `json:"roomType,omitempty"`
	Start        string  `json:"start"`
	Days         [7]bool `json:"days"`
}

// weekdays is the weekday part of restrictionSetType and timeSpanDaysOfWeekType.
type weekdays struct {
	Monday    bool `json:"monday"`
	Tuesday   bool `json:"tuesday"`
	Wednesday bool `json:"wednesday"`
	Thursday  bool `json:"thursday"`
	Friday    bool `json:"friday"`
	Saturday  bool `json:"saturday"`
	Sunday    bool `json:"sunday"`
}

func (w weekdays) days() [7]bool {
	return [7]bool{w.Monday, w.Tuesday, w.Wednesday, w.Thursday, w.Friday, w.Saturday, w.Sunday}
}

type restrictionStatus struct {
	Code string `json:"code"`
}

// GetRestrictions reads the hotel restrictions from start to end (YYYY-MM-DD), of one rate plan
// when ratePlanCode is set. HTTP 204 is "none".
func (c *Client) GetRestrictions(ctx context.Context, start, end, ratePlanCode string) ([]RestrictionHit, error) {
	return inWindows("getRestrictionsByDateRange", start, end, func(from, to openapi_types.Date) ([]RestrictionHit, error) {
		return c.getRestrictions(ctx, from, to, ratePlanCode)
	})
}

func (c *Client) getRestrictions(ctx context.Context, from, to openapi_types.Date, ratePlanCode string) ([]RestrictionHit, error) {
	const op = "getRestrictionsByDateRange"
	params := &par.GetRestrictionsByDateRangeParams{RestrictionSearchCriteriaStartDate: &from, End: &to}
	if ratePlanCode != "" {
		params.RatePlanCode = &ratePlanCode
	}
	// The answer nests restrictionsByDateRange twice (fetchRestrictionsByDateRangeRSType, then
	// restrictionsByDateRangeType; confirmed on UAT 2026-10-25). start/end are cut to the
	// query window; actualTimeSpan is the restriction's own span.
	var body struct {
		Outer struct {
			Inner struct {
				RestrictionSets []struct {
					weekdays
					RestrictionControl struct {
						House        bool   `json:"house"`
						RatePlanCode string `json:"ratePlanCode"`
						RoomClass    string `json:"roomClass"`
						RoomType     string `json:"roomType"`
					} `json:"restrictionControl"`
					RestrictionStatus restrictionStatus `json:"restrictionStatus"`
					ActualTimeSpan    struct {
						StartDate string `json:"startDate"`
						EndDate   string `json:"endDate"`
					} `json:"actualTimeSpan"`
					Start string `json:"start"`
					End   string `json:"end"`
				} `json:"restrictionSets"`
			} `json:"restrictionsByDateRange"`
		} `json:"restrictionsByDateRange"`
	}
	found, err := decodeOptional(op, &body)(c.par.GetRestrictionsByDateRange(ctx, c.cfg.HotelID, params))
	if err != nil || !found {
		return nil, err
	}
	var out []RestrictionHit
	for _, s := range body.Outer.Inner.RestrictionSets {
		rc := s.RestrictionControl
		start, end := s.ActualTimeSpan.StartDate, s.ActualTimeSpan.EndDate
		if start == "" || end == "" {
			start, end = s.Start, s.End
		}
		out = append(out, RestrictionHit{Code: s.RestrictionStatus.Code, Start: start, End: end, Days: s.days(),
			House: rc.House, RatePlanCode: rc.RatePlanCode, RoomClass: rc.RoomClass, RoomType: rc.RoomType})
	}
	return out, nil
}

// CreateRestriction posts one hotel restriction (createRestriction body).
func (c *Client) CreateRestriction(ctx context.Context, body []byte) error {
	ctx = tagged(ctx, "postRestriction", body, "")
	return noContent("postRestriction")(c.par.PostRestrictionWithBody(ctx, c.cfg.HotelID, "application/json", bytes.NewReader(body)))
}

// GetBlockRestrictions reads the restrictions of a block from start to end. HTTP 204 is "none".
func (c *Client) GetBlockRestrictions(ctx context.Context, blockID, start, end string) ([]RestrictionHit, error) {
	return inWindows("getBlockRestrictions", start, end, func(from, to openapi_types.Date) ([]RestrictionHit, error) {
		return c.getBlockRestrictions(ctx, blockID, from, to)
	})
}

func (c *Client) getBlockRestrictions(ctx context.Context, blockID string, from, to openapi_types.Date) ([]RestrictionHit, error) {
	const op = "getBlockRestrictions"
	hotel := c.cfg.HotelID
	params := &blk.GetBlockRestrictionsParams{HotelId: &hotel, StartDate: &from, EndDate: &to}
	var body struct {
		BlockRestrictions struct {
			BlockRestriction []struct {
				RestrictionDate struct {
					weekdays
					TimeSpan struct {
						StartDate string `json:"startDate"`
						EndDate   string `json:"endDate"`
					} `json:"timeSpan"`
				} `json:"restrictionDate"`
				RoomType               string            `json:"roomType"`
				BlockRestrictionStatus restrictionStatus `json:"blockRestrictionStatus"`
				ActualTimeSpan         struct {
					StartDate string `json:"startDate"`
					EndDate   string `json:"endDate"`
				} `json:"actualTimeSpan"`
			} `json:"blockRestriction"`
		} `json:"blockRestrictions"`
	}
	found, err := decodeOptional(op, &body)(c.blk.GetBlockRestrictions(ctx, blockID, params))
	if err != nil || !found {
		return nil, err
	}
	var out []RestrictionHit
	for _, r := range body.BlockRestrictions.BlockRestriction {
		d := r.RestrictionDate
		start, end := r.ActualTimeSpan.StartDate, r.ActualTimeSpan.EndDate // the restriction's own span
		if start == "" || end == "" {
			start, end = d.TimeSpan.StartDate, d.TimeSpan.EndDate
		}
		out = append(out, RestrictionHit{Code: r.BlockRestrictionStatus.Code, Start: start, End: end, Days: d.days(), RoomType: r.RoomType})
	}
	return out, nil
}

// CreateBlockRestriction posts one block restriction (blockRestriction body).
func (c *Client) CreateBlockRestriction(ctx context.Context, blockID string, body []byte) error {
	ctx = tagged(ctx, "postBlockRestriction", body, blockID)
	return noContent("postBlockRestriction")(c.blk.PostBlockRestrictionWithBody(ctx, blockID, "application/json", bytes.NewReader(body)))
}

// restrictionWindowDays is the longest date range the restriction reads accept: UAT answers
// HTTP 400 OPERAWS-ODE09998 "The time span allowed by this API is 90 only" beyond it
// (2025-11-20..2026-02-17, 90 days counting both ends, is accepted; checked 2026-10-25).
const restrictionWindowDays = 90

// inWindows reads start..end in windows of at most restrictionWindowDays and joins the hits,
// dropping exact repeats (a restriction across two windows comes back in both).
func inWindows(op, start, end string, read func(from, to openapi_types.Date) ([]RestrictionHit, error)) ([]RestrictionHit, error) {
	from, to, err := dateRange(op, start, end)
	if err != nil {
		return nil, err
	}
	if to.Time.Before(from.Time) {
		return nil, fmt.Errorf("%s: end %s is before start %s", op, end, start)
	}
	var out []RestrictionHit
	seen := map[RestrictionHit]bool{}
	for w := from.Time; !w.After(to.Time); w = w.AddDate(0, 0, restrictionWindowDays) {
		last := w.AddDate(0, 0, restrictionWindowDays-1)
		if last.After(to.Time) {
			last = to.Time
		}
		hits, err := read(openapi_types.Date{Time: w}, openapi_types.Date{Time: last})
		if err != nil {
			return nil, err
		}
		for _, h := range hits {
			if !seen[h] {
				seen[h] = true
				out = append(out, h)
			}
		}
	}
	return out, nil
}

func dateRange(op, start, end string) (openapi_types.Date, openapi_types.Date, error) {
	from, err := time.Parse(time.DateOnly, start)
	if err != nil {
		return openapi_types.Date{}, openapi_types.Date{}, fmt.Errorf("%s: start %q is not a date", op, start)
	}
	to, err := time.Parse(time.DateOnly, end)
	if err != nil {
		return openapi_types.Date{}, openapi_types.Date{}, fmt.Errorf("%s: end %q is not a date", op, end)
	}
	return openapi_types.Date{Time: from}, openapi_types.Date{Time: to}, nil
}

// decodeOptional is decode with HTTP 204 as "nothing found" instead of an error.
func decodeOptional(op string, out any) func(*http.Response, error) (bool, error) {
	return func(resp *http.Response, err error) (bool, error) {
		if err == nil && resp.StatusCode == http.StatusNoContent {
			resp.Body.Close()
			return false, nil
		}
		return true, decode(op, out)(resp, err)
	}
}
