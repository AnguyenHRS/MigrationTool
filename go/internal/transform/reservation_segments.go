package transform

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"oxi2ohip/internal/oxi"
)

// segment is one roomRates entry inside a plan period (phase 43a): neighbouring V5 rate periods
// with the same key, on the nights start..departure (exclusive). key is the rate the entry's
// market, source, guest counts, child ages and room type to charge are read from.
type segment struct {
	rates            []oxi.Rate
	key              *oxi.Rate
	start, departure string
}

// datedRate is a V5 rate period with its nights, read without reporting problems: b.rates
// reports a broken period once, when the rows are built.
type datedRate struct {
	rate             *oxi.Rate
	start, departure string
}

// segments splits a plan period at every V5 rate period whose key changes (segmentKey). Rate
// periods that do not cover the plan period night by night (a gap, an overlap, a period without
// dates) leave the plan one entry, as before 43a: the 37l cover check stays the only error.
func (b *builder) segments(plan *oxi.RatePlan, rs *oxi.RoomStay, start, departure string, disc discountRule) []segment {
	whole := []segment{{rates: plan.Rates, start: start, departure: departure}}
	if len(plan.Rates) > 0 {
		whole[0].key = &plan.Rates[0]
	}
	dated := make([]datedRate, 0, len(plan.Rates))
	for i := range plan.Rates {
		s, d, ok := rateNights(&plan.Rates[i])
		if !ok {
			return whole
		}
		s, d = max(s, start), min(d, departure)
		if s >= d {
			continue // before the (moved) arrival or after the plan's nights
		}
		dated = append(dated, datedRate{rate: &plan.Rates[i], start: s, departure: d})
	}
	slices.SortFunc(dated, func(a, c datedRate) int { return strings.Compare(a.start, c.start) })
	at := start
	for _, r := range dated {
		if r.start != at {
			return whole
		}
		at = r.departure
	}
	if at != departure || len(dated) == 0 {
		return whole
	}
	var out []segment
	for _, r := range dated {
		if n := len(out); n > 0 && segmentKey(out[n-1].key, plan, rs, disc) == segmentKey(r.rate, plan, rs, disc) {
			out[n-1].rates = append(out[n-1].rates, *r.rate)
			out[n-1].departure = r.departure
			continue
		}
		out = append(out, segment{rates: []oxi.Rate{*r.rate}, key: r.rate, start: r.start, departure: r.departure})
	}
	return out
}

// rateNights gives a V5 rate period's first night and its departure (exclusive), quietly.
func rateNights(r *oxi.Rate) (string, string, bool) {
	if r.TimeSpan == nil || r.Amount == nil {
		return "", "", false
	}
	start, err := time.Parse(time.DateOnly, firstN(trim(r.TimeSpan.StartTime), 10))
	if err != nil {
		return "", "", false
	}
	n, err := strconv.Atoi(trim(r.TimeSpan.NumberOfTimeUnits))
	if err != nil || n < 1 {
		return "", "", false
	}
	return start.Format(time.DateOnly), start.AddDate(0, 0, n).Format(time.DateOnly), true
}

// segmentKey is what OPERA Cloud holds once per roomRates entry and V5 per night: market and
// source (rate period → plan → room stay), room type to charge, adults, children per bucket and
// child ages. The rate code is the plan's, the same within a period. V5 values, compared trimmed
// and upper-cased, so one V5 code is never split from itself. While discounts are sent, the
// discount reason too (phase 43b, discountKey).
func segmentKey(r *oxi.Rate, plan *oxi.RatePlan, rs *oxi.RoomStay, disc discountRule) string {
	market, _ := marketOf(r, plan, rs)
	source, _ := sourceOf(r, plan, rs)
	ages := make([]string, len(r.ChildAges))
	for i, a := range r.ChildAges {
		ages[i] = trim(a.Age)
	}
	parts := []string{market, source, trim(r.RateRoomType), count0(r.Adults), count0(r.Children),
		count0(r.Children1), count0(r.Children2), count0(r.Children3), count0(r.Children4), count0(r.Children5), strings.Join(ages, ","), discountKey(r, disc)}
	return strings.ToUpper(strings.Join(parts, "|"))
}

// count0 reads an empty V5 count as 0, so "" and "0" are one key.
func count0(v string) string {
	if v = trim(v); v == "" {
		return "0"
	}
	return v
}

// marketOf is the V5 market of a rate period and the field it came from: the rate period's
// (V5 holds it per night, user 2026-11-27), then the plan's, then the room stay's.
func marketOf(r *oxi.Rate, plan *oxi.RatePlan, rs *oxi.RoomStay) (string, string) {
	switch {
	case r != nil && trim(r.MarketCode) != "":
		return trim(r.MarketCode), "Rate/mfMarketCode"
	case plan != nil && trim(plan.MarketCode) != "":
		return trim(plan.MarketCode), "RatePlan/mfMarketCode"
	}
	return trim(rs.MarketSegmentCode), "RoomStay/marketSegmentCode"
}

// sourceOf is marketOf for the source code.
func sourceOf(r *oxi.Rate, plan *oxi.RatePlan, rs *oxi.RoomStay) (string, string) {
	switch {
	case r != nil && trim(r.SourceCode) != "":
		return trim(r.SourceCode), "Rate/mfsourceCode"
	case plan != nil && trim(plan.SourceCode) != "":
		return trim(plan.SourceCode), "RatePlan/mfsourceCode"
	}
	return trim(rs.SourceCode), "RoomStay/mfsourceCode"
}

// lastRate is the rate period that starts last (a due-out's last night, as dayUseRate), else
// the first one.
func lastRate(in []oxi.Rate) *oxi.Rate {
	if len(in) == 0 {
		return nil
	}
	last, lastStart := &in[0], ""
	for i := range in {
		if s, _, ok := rateNights(&in[i]); ok && s > lastStart {
			last, lastStart = &in[i], s
		}
	}
	return last
}

// checkExtras warns when extra beds or cribs change during the stay: OPERA Cloud has no
// roomRates field for them (they go as XBED/CRIB items), so the change is not split.
func (b *builder) checkExtras(segs []segment) {
	for _, f := range []struct {
		field string
		get   func(*oxi.Rate) string
	}{
		{"Rate/mfExtraBeds", func(r *oxi.Rate) string { return r.ExtraBeds }},
		{"Rate/mfCribs", func(r *oxi.Rate) string { return r.Cribs }},
	} {
		seen := map[string]bool{}
		var vals []string
		for _, s := range segs {
			for i := range s.rates {
				if v := count0(f.get(&s.rates[i])); !seen[v] {
					seen[v] = true
					vals = append(vals, v)
				}
			}
		}
		if len(vals) > 1 {
			b.ps.add(SeverityWarning, f.field, strings.Join(vals, ","), "changes during the stay ("+strings.Join(vals, ", ")+
				"): not split, OPERA Cloud has no room rate field for it; the reservation's XBED/CRIB items are sent as they are")
		}
	}
}
