package transform

import (
	"fmt"

	"oxi2ohip/internal/oxi"
)

// NegotiatedLink is one resolved V5 negotiated rate of a profile (phase 17g): cloud rate plan,
// inclusive dates (End "" = open) and the commission code, if mapped.
type NegotiatedLink struct {
	RatePlan   string
	Start      string
	End        string
	Commission string
}

// negotiatedRates resolves the profile's V5 negotiated rates, sent after the rate plans with
// postNegotiatedRates (decisions.md 2026-10-27). ResortNegotiatedRates and mfNegotiatedRates
// hold the same links in every export, so both are read and repeats dropped
// (preferredRatePlanCode repeats the codes and is not read again). The rate code goes through
// the tool's own rate plan of the run (created) or RatePlanMapping; an unmapped code leaves
// that link out with a warning and the profile is still posted (user decision). A link that
// ended before the business date is left out with a warning. An unmapped commission code is
// left out of its link with a warning (decisions.md 2026-10-09).
func (b *builder) negotiatedRates(p *oxi.Profile, businessDate string, created func(string) string) []NegotiatedLink {
	type src struct {
		field string
		r     oxi.NegotiatedRate
	}
	var in []src
	for i, r := range p.NegotiatedRates {
		in = append(in, src{fmt.Sprintf("ResortNegotiatedRates/NegotiatedRate[%d]", i+1), r})
	}
	for i, r := range p.MfNegotiatedRates {
		in = append(in, src{fmt.Sprintf("mfNegotiatedRates/NegotiatedRate[%d]", i+1), r})
	}
	var out []NegotiatedLink
	seen := map[[3]string]bool{}
	for _, s := range in {
		v5 := trim(s.r.RateCode)
		begin, end := firstN(trim(s.r.BeginDate), 10), firstN(trim(s.r.EndDate), 10)
		key := [3]string{v5, begin, end}
		if v5 == "" || seen[key] {
			continue
		}
		seen[key] = true
		start := b.date(s.field+"/rateBeginDate", begin)
		if start == "" {
			b.ps.add(SeverityWarning, s.field+"/rateBeginDate", v5, "negotiated rate has no begin date: not migrated")
			continue
		}
		if end != "" {
			if end = b.date(s.field+"/rateEndDate", end); end == "" {
				continue
			}
			if businessDate != "" && end < businessDate {
				b.ps.add(SeverityWarning, s.field+"/rateEndDate", v5, "negotiated rate ended "+end+", before the business date "+businessDate+": not migrated")
				continue
			}
		}
		code := ""
		if created != nil {
			code = created(v5)
		}
		if code == "" {
			code = b.code(mapRatePlan, s.field+"/rateCode", v5, SeverityWarning)
		}
		if code == "" {
			continue
		}
		link := NegotiatedLink{RatePlan: code, Start: start, End: end}
		if c := trim(s.r.CommissionPlanCode); c != "" {
			link.Commission = b.code(mapCommission, s.field+"/commissionPlanCode", c, SeverityWarning)
		}
		out = append(out, link)
	}
	return out
}

// NegotiatedRatesBody is the postNegotiatedRates body, as Oracle's Postman sample "post
// Negotiated Rates": one entry per rate plan, each with this profile and its periods.
type NegotiatedRatesBody struct {
	NegotiatedRates []NegotiatedRatePlan `json:"negotiatedRates"`
}

type NegotiatedRatePlan struct {
	NegotiatedProfile []NegotiatedProfile `json:"negotiatedProfile"`
	RatePlanCode      string              `json:"ratePlanCode"`
}

type NegotiatedProfile struct {
	ProfileIDList []IDRef              `json:"profileIdList"`
	RateInfoList  []NegotiatedRateInfo `json:"rateInfoList"`
}

type NegotiatedRateInfo struct {
	CommissionCode string `json:"commissionCode,omitempty"`
	// NegotiatedRateOrder is the order among the profile's negotiated rates (Update missing
	// data ORDER_BY, phase 24f, as the collection sends it); nil = left out, as the migration.
	NegotiatedRateOrder *int           `json:"negotiatedRateOrder,omitempty"`
	NewTimeSpan         NegotiatedSpan `json:"newTimeSpan"`
}

// NegotiatedSpan is timeSpanType; no endDate = open-ended.
type NegotiatedSpan struct {
	EndDate   string `json:"endDate,omitempty"`
	StartDate string `json:"startDate"`
}

// NewNegotiatedRatesBody builds the postNegotiatedRates body linking cloud profile profileID
// to its rate plans, in the order of links.
func NewNegotiatedRatesBody(profileID string, links []NegotiatedLink) NegotiatedRatesBody {
	var b NegotiatedRatesBody
	index := map[string]int{}
	for _, l := range links {
		i, ok := index[l.RatePlan]
		if !ok {
			i = len(b.NegotiatedRates)
			index[l.RatePlan] = i
			b.NegotiatedRates = append(b.NegotiatedRates, NegotiatedRatePlan{
				RatePlanCode:      l.RatePlan,
				NegotiatedProfile: []NegotiatedProfile{{ProfileIDList: []IDRef{{ID: profileID, Type: "Profile"}}}},
			})
		}
		np := &b.NegotiatedRates[i].NegotiatedProfile[0]
		np.RateInfoList = append(np.RateInfoList, NegotiatedRateInfo{CommissionCode: l.Commission, NewTimeSpan: NegotiatedSpan{StartDate: l.Start, EndDate: l.End}})
	}
	return b
}

// NegotiatedRates resolves a profile's negotiated rates for the step after the rates, with
// created giving the cloud code of a rate plan the tool made (nil: hard rule 4 only).
func NegotiatedRates(p *oxi.Profile, opt ProfileOptions, created func(string) string) ([]NegotiatedLink, []Problem) {
	b := &builder{res: opt.Resolver, loc: opt.Location}
	links := b.negotiatedRates(p, opt.BusinessDate, created)
	return links, b.ps
}
