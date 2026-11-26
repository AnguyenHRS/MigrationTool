package ohip

import (
	"bytes"
	"context"
	"encoding/json"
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
	ctx = tagged(ctx, "postRatePlan", body, "")
	return noContent("postRatePlan")(c.rtp.PostRatePlanWithBody(ctx, c.cfg.HotelID, "application/json", bytes.NewReader(body)))
}

// CreateRatePlanSchedules posts the schedules of a rate plan.
func (c *Client) CreateRatePlanSchedules(ctx context.Context, code string, body []byte) error {
	ctx = tagged(ctx, "postRatePlanSchedules", body, code)
	return noContent("postRatePlanSchedules")(c.rtp.PostRatePlanSchedulesWithBody(ctx, c.cfg.HotelID, code, "application/json", bytes.NewReader(body)))
}

// UpdateRatePlan sends the whole rate plan header (putRatePlan, phase 19d).
func (c *Client) UpdateRatePlan(ctx context.Context, code string, body []byte) error {
	ctx = tagged(ctx, "putRatePlan", body, code)
	return noContent("putRatePlan")(c.rtp.PutRatePlanWithBody(ctx, c.cfg.HotelID, code, "application/json", bytes.NewReader(body)))
}

// UpdateRatePlanSchedules changes schedules already in the cloud, each named by its
// ratePlanScheduleId (putRatePlanSchedules, phase 19d).
func (c *Client) UpdateRatePlanSchedules(ctx context.Context, code string, body []byte) error {
	ctx = tagged(ctx, "putRatePlanSchedules", body, code)
	return noContent("putRatePlanSchedules")(c.rtp.PutRatePlanSchedulesWithBody(ctx, c.cfg.HotelID, code, "application/json", bytes.NewReader(body)))
}

// RatePlanDetails is what `rate show` prints about a cloud rate plan: the flags that tell
// whether it can be a parent rate (advancedDailyBase) and what was stored by a post. Field
// names are those of rtp.json ratePlanType; only the ones read are decoded.
type RatePlanDetails struct {
	AdvancedDailyBase *bool                  `json:"advancedDailyBase,omitempty"`
	AdvancedDailyRate *bool                  `json:"advancedDailyRate,omitempty"`
	BasedOn           []RatePlanBasedOn      `json:"basedOn,omitempty"`
	BaseType          string                 `json:"baseType,omitempty"`
	Code              string                 `json:"code"`
	CurrencyCode      string                 `json:"currencyCode,omitempty"`
	Daily             *bool                  `json:"daily,omitempty"`
	ExchangePosting   string                 `json:"exchangePosting,omitempty"`
	MaximumOccupancy  *int                   `json:"maximumOccupancy,omitempty"`
	MinimumOccupancy  *int                   `json:"minimumOccupancy,omitempty"`
	SourceCode        string                 `json:"sourceCode,omitempty"`
	SchedulesDefined  *bool                  `json:"schedulesDefined,omitempty"`
	TotalSchedules    *int                   `json:"totalSchedules,omitempty"` // OPERA's totalResults
	Schedules         []RatePlanScheduleRead `json:"schedules"`
	StartSell         string                 `json:"startSellDate,omitempty"`
	EndSell           string                 `json:"endSellDate,omitempty"`
	SupressRate       *bool                  `json:"supressRate,omitempty"`
	// RoomTypes and RoomTransactionCodes as OPERA returns them (phase 40c read-back).
	RoomTypes            []string          `json:"roomTypeList,omitempty"`
	RoomTransactionCodes []json.RawMessage `json:"roomTransactionCodes,omitempty"`
}

// RatePlanBasedOn is one ratePlanBasedOnRates entry: its type and parent rate code.
type RatePlanBasedOn struct {
	Parent string `json:"parent,omitempty"`
	Type   string `json:"type,omitempty"`
}

// RatePlanScheduleRead is one schedule as getRatePlanSchedules returns it
// (ratePlanScheduleDetailType); json.RawMessage keeps the sub-objects as OPERA sent them.
type RatePlanScheduleRead struct {
	// ID is ratePlanScheduleId.id (type RateSetId), the key putRatePlanSchedules needs.
	ID                            string          `json:"id,omitempty"`
	AdvancedBaseRateOffset        json.RawMessage `json:"advancedBaseRateOffset,omitempty"`
	AdvancedDailyBaseRatePlanCode string          `json:"advancedDailyBaseRatePlanCode,omitempty"`
	End                           string          `json:"end,omitempty"`
	RateAmounts                   json.RawMessage `json:"rateAmounts,omitempty"`
	RateSchedulePackages          json.RawMessage `json:"rateSchedulePackages,omitempty"`
	RoomTypeList                  []string        `json:"roomTypeList,omitempty"`
	Start                         string          `json:"start,omitempty"`
	Weekdays                      map[string]bool `json:"weekdays,omitempty"`
}

// Schedule pages of ReadRatePlan: the spec allows at most 500 rows per page with an offset;
// 40 pages cover more than ten years of daily schedules.
const (
	rateSchedulePageSize = 500
	rateSchedulePages    = 40
)

// ReadRatePlan reads a rate plan and its schedules (getRatePlan, getRatePlanSchedules). Nil
// when the hotel has no such rate plan. Read only.
func (c *Client) ReadRatePlan(ctx context.Context, code string) (*RatePlanDetails, error) {
	var plan struct {
		RatePlans []struct {
			RatePlanCode      string `json:"ratePlanCode"`
			AdvancedDailyBase *bool  `json:"advancedDailyBase"`
			AdvancedDailyRate *bool  `json:"advancedDailyRate"`
			Daily             *bool  `json:"daily"`
			SupressRate       *bool  `json:"supressRate"`
			PrimaryDetails    struct {
				BaseType      string `json:"baseType"`
				StartSellDate string `json:"startSellDate"`
				EndSellDate   string `json:"endSellDate"`
			} `json:"primaryDetails"`
			TransactionDetails struct {
				ExchangePosting      string            `json:"exchangePosting"`
				CurrencyCode         string            `json:"currencyCode"`
				RoomTransactionCodes []json.RawMessage `json:"roomTransactionCodes"`
			} `json:"transactionDetails"`
			RoomTypeList []struct {
				Code string `json:"code"`
			} `json:"roomTypeList"`
			Classifications struct {
				SourceCode string `json:"sourceCode"`
			} `json:"classifications"`
			Controls struct {
				Sell struct {
					MinimumOccupancy *int `json:"minimumOccupancy"`
					MaximumOccupancy *int `json:"maximumOccupancy"`
				} `json:"sell"`
			} `json:"controls"`
			RatePlanBasedOnRates []struct {
				BasedOnRatePlanType     string `json:"basedOnRatePlanType"`
				AdvancedDynamicBaseRate struct {
					BasedOnRatePlan string `json:"basedOnRatePlan"`
				} `json:"advancedDynamicBaseRate"`
				BaseRate struct {
					BasedOnRatePlan string `json:"basedOnRatePlan"`
				} `json:"baseRate"`
				DynamicBaseRate struct {
					DynamicBasedOnRatePlan string `json:"dynamicBasedOnRatePlan"`
				} `json:"dynamicBaseRate"`
			} `json:"ratePlanBasedOnRates"`
			RatePlanScheduleInfo struct {
				SchedulesDefined *bool `json:"schedulesDefined"`
			} `json:"ratePlanScheduleInfo"`
		} `json:"ratePlans"`
	}
	fetch := []rtp.GetRatePlanParamsFetchInstructions{"PrimaryDetails", "TransactionDetails", "RateControls", "Packages"}
	err := decode("getRatePlan", &plan)(c.rtp.GetRatePlan(ctx, c.cfg.HotelID, code, &rtp.GetRatePlanParams{FetchInstructions: &fetch}))
	var he *HTTPError
	if errors.As(err, &he) && he.Status == http.StatusNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out *RatePlanDetails
	for _, p := range plan.RatePlans {
		if !strings.EqualFold(p.RatePlanCode, code) {
			continue
		}
		out = &RatePlanDetails{
			Code: p.RatePlanCode, AdvancedDailyBase: p.AdvancedDailyBase, AdvancedDailyRate: p.AdvancedDailyRate,
			Daily: p.Daily, SupressRate: p.SupressRate, BaseType: p.PrimaryDetails.BaseType,
			StartSell: p.PrimaryDetails.StartSellDate, EndSell: p.PrimaryDetails.EndSellDate,
			ExchangePosting: p.TransactionDetails.ExchangePosting, CurrencyCode: p.TransactionDetails.CurrencyCode, SchedulesDefined: p.RatePlanScheduleInfo.SchedulesDefined,
			Schedules:        []RatePlanScheduleRead{},
			SourceCode:       p.Classifications.SourceCode,
			MinimumOccupancy: p.Controls.Sell.MinimumOccupancy, MaximumOccupancy: p.Controls.Sell.MaximumOccupancy,
			RoomTransactionCodes: p.TransactionDetails.RoomTransactionCodes,
		}
		for _, r := range p.RoomTypeList {
			out.RoomTypes = append(out.RoomTypes, r.Code)
		}
		for _, b := range p.RatePlanBasedOnRates {
			parent := b.AdvancedDynamicBaseRate.BasedOnRatePlan
			if parent == "" {
				parent = b.BaseRate.BasedOnRatePlan
			}
			if parent == "" {
				parent = b.DynamicBaseRate.DynamicBasedOnRatePlan
			}
			out.BasedOn = append(out.BasedOn, RatePlanBasedOn{Type: b.BasedOnRatePlanType, Parent: parent})
		}
		break
	}
	if out == nil {
		return nil, nil
	}

	// A daily rate has one schedule per day, so the schedules come in pages. The offset is
	// taken as rows already read; a page that repeats the previous one ends the read, and
	// totalResults shows whether everything was read.
	seen := map[string]bool{}
	for offset, page := 0, 0; page < rateSchedulePages; page++ {
		var sched struct {
			RatePlanScheduleList struct {
				HasMore          *bool `json:"hasMore"`
				TotalResults     *int  `json:"totalResults"`
				RatePlanSchedule []struct {
					RatePlanScheduleID struct {
						ID string `json:"id"`
					} `json:"ratePlanScheduleId"`
					RatePlanScheduleDetail struct {
						RatePlanScheduleRead
						Monday    bool `json:"monday"`
						Tuesday   bool `json:"tuesday"`
						Wednesday bool `json:"wednesday"`
						Thursday  bool `json:"thursday"`
						Friday    bool `json:"friday"`
						Saturday  bool `json:"saturday"`
						Sunday    bool `json:"sunday"`
					} `json:"ratePlanScheduleDetail"`
				} `json:"ratePlanSchedule"`
			} `json:"ratePlanScheduleList"`
		}
		limit, off := rateSchedulePageSize, offset
		err = decode("getRatePlanSchedules", &sched)(c.rtp.GetRatePlanSchedules(ctx, c.cfg.HotelID, out.Code,
			&rtp.GetRatePlanSchedulesParams{Limit: &limit, Offset: &off}))
		if errors.As(err, &he) && he.Status == http.StatusNotFound {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		l := sched.RatePlanScheduleList
		if l.TotalResults != nil {
			out.TotalSchedules = l.TotalResults
		}
		added := 0
		for _, s := range l.RatePlanSchedule {
			d := s.RatePlanScheduleDetail
			r := d.RatePlanScheduleRead
			r.ID = s.RatePlanScheduleID.ID
			key := r.ID + "|" + r.Start + "|" + r.End + "|" + strings.Join(r.RoomTypeList, ",") + "|" + string(r.RateAmounts)
			if seen[key] {
				continue
			}
			seen[key] = true
			added++
			r.Weekdays = map[string]bool{"monday": d.Monday, "tuesday": d.Tuesday, "wednesday": d.Wednesday,
				"thursday": d.Thursday, "friday": d.Friday, "saturday": d.Saturday, "sunday": d.Sunday}
			out.Schedules = append(out.Schedules, r)
		}
		if added == 0 || len(l.RatePlanSchedule) < limit || (l.HasMore != nil && !*l.HasMore) {
			break
		}
		offset += len(l.RatePlanSchedule)
	}
	return out, nil
}
