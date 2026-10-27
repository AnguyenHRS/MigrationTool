package transform

import (
	"fmt"
	"sort"
	"strconv"
	"time"

	"oxi2ohip/internal/oxi"
)

const mapRouting = "RoutingCodesMapping"

// routing builds the routing requests of a room stay, one per payee + folio window, for the
// call after the create (decisions.md, 2026-10-09 and 2026-10-10):
//   - one folio entry per payee + folio window, never one per V5 row (known bug 2);
//   - inside it one instruction per billing code and date range, billing codes only;
//   - an undated V5 row covers arrival..departure; dated rows are clipped to that window
//     and merged into continuous ranges; rows wholly outside the stay are dropped.
//
// arrival and departure are the stay dates (YYYY-MM-DD); routing needs both. rid and guestID
// are the V5 reservation and guest profile IDs: the request names the reservation as
// {{reservation:<rid>}} until it has a cloud ID, and the guest like any profile.
func (b *builder) routing(in []oxi.RouteToProfile, arrival, departure, rid, guestID string, opt ReservationOptions) []RoutingRequest {
	if len(in) == 0 {
		return nil
	}
	from, err1 := time.Parse(time.DateOnly, arrival)
	to, err2 := time.Parse(time.DateOnly, departure)
	if err1 != nil || err2 != nil {
		return nil // the stay dates are already reported
	}

	type codeDays struct {
		code    string
		whole   bool
		days    map[time.Time]bool
		dropped int
	}
	type group struct {
		payee string
		folio int
		codes []*codeDays
	}
	var groups []*group
	byKey := map[string]*group{}

	for i, r := range in {
		f := fmt.Sprintf("RouteToProfiles/RouteToProfile[%d]", i+1)
		if !b.routeRowSupported(f, r) {
			continue
		}
		payee := trim(r.ResortProfileID)
		if payee == "" {
			b.ps.add(SeverityError, f+"/mfResortProfileID", "", "routing has no payee profile")
			continue
		}
		folio, err := strconv.Atoi(trim(r.Folio))
		if err != nil || folio < 1 {
			b.ps.add(SeverityError, f+"/@folio", trim(r.Folio), "folio window is not a positive number")
			continue
		}
		code := b.code(mapRouting, f+"/@code", r.Code, SeverityError)
		if code == "" {
			if trim(r.Code) == "" {
				b.ps.add(SeverityError, f+"/@code", "", "routing has no billing code")
			}
			continue
		}

		key := payee + "\x00" + strconv.Itoa(folio)
		g := byKey[key]
		if g == nil {
			g = &group{payee: payee, folio: folio}
			byKey[key] = g
			groups = append(groups, g)
		}
		var cd *codeDays
		for _, c := range g.codes {
			if c.code == code {
				cd = c
			}
		}
		if cd == nil {
			cd = &codeDays{code: code, days: map[time.Time]bool{}}
			g.codes = append(g.codes, cd)
		}

		if trim(r.BeginDate) == "" {
			cd.whole = true
			continue
		}
		begin, end, ok := b.routeDates(f, r)
		if !ok {
			continue
		}
		kept := false
		for d := maxDate(begin, from); !d.After(end) && !d.After(to); d = d.AddDate(0, 0, 1) {
			cd.days[d], kept = true, true
		}
		if !kept {
			cd.dropped++
		}
	}

	var out []RoutingRequest
	for _, g := range groups {
		var rules []RoutingRule
		for _, c := range g.codes {
			if c.dropped > 0 {
				b.ps.add(SeverityWarning, "RouteToProfiles/RouteToProfile", c.code,
					fmt.Sprintf("%d dated row(s) outside the stay %s..%s dropped", c.dropped, arrival, departure))
			}
			spans := [][2]time.Time{{from, to}}
			if !c.whole {
				spans = dayRanges(c.days)
			}
			if len(spans) == 0 {
				b.ps.add(SeverityWarning, "RouteToProfiles/RouteToProfile", c.code, "no routing row inside the stay; code not routed")
			}
			for _, s := range spans {
				rules = append(rules, RoutingRule{
					BillingInstructions: []BillingInstruction{{BillingCode: c.code}},
					Duration: allDays(RoutingTimeSpan{
						EndDate: s[1].Format(time.DateOnly), StartDate: s[0].Format(time.DateOnly),
					}),
				})
			}
		}
		if len(rules) == 0 {
			continue
		}
		if guestID == "" {
			continue // "reservation has no guest profile" is already reported
		}
		out = append(out, RoutingRequest{Criteria: RoutingCriteria{
			Folio: FolioRouting{
				FolioWindowNo: g.folio,
				GuestInfo:     RoutingGuestInfo{ProfileIDList: []IDRef{{ID: profileRef(opt, guestID), Type: "Profile"}}},
				Instructions:  rules,
				PayeeInfo:     PayeeInfo{PayeeID: IDRef{ID: profileRef(opt, g.payee), Type: "Profile"}},
			},
			HotelID:       opt.HotelID,
			RefreshFolio:  true,
			ReservationID: IDRef{ID: ReservationPlaceholder(rid), Type: "Reservation"},
		}})
	}
	return out
}

// routeRowSupported rejects what the samples have not shown yet: a routing row limited to
// some weekdays, or with a credit, percentage or covers limit. Which V5 day is Sunday, and
// how limits map, is not guessed.
func (b *builder) routeRowSupported(f string, r oxi.RouteToProfile) bool {
	ok := true
	for i, d := range []string{r.Day1, r.Day2, r.Day3, r.Day4, r.Day5, r.Day6, r.Day7} {
		if v := trim(d); v != "" && v != "1" {
			b.ps.add(SeverityError, fmt.Sprintf("%s/day%d", f, i+1), v, "routing limited to some weekdays is not supported yet")
			ok = false
			break
		}
	}
	for name, v := range map[string]string{"creditLimit": r.CreditLimit, "routingPercent": r.RoutingPercent, "compCovers": r.CompCovers} {
		if n, err := strconv.ParseFloat(trim(v), 64); trim(v) != "" && (err != nil || n != 0) {
			b.ps.add(SeverityError, f+"/"+name, trim(v), "routing limits are not supported yet")
			ok = false
		}
	}
	return ok
}

func (b *builder) routeDates(f string, r oxi.RouteToProfile) (time.Time, time.Time, bool) {
	begin, err := time.Parse(time.DateOnly, firstN(trim(r.BeginDate), 10))
	if err != nil {
		b.ps.add(SeverityError, f+"/beginDate", trim(r.BeginDate), "not a date")
		return time.Time{}, time.Time{}, false
	}
	end := begin
	if v := trim(r.EndDate); v != "" {
		if end, err = time.Parse(time.DateOnly, firstN(v, 10)); err != nil || end.Before(begin) {
			b.ps.add(SeverityError, f+"/endDate", v, "not a date on or after beginDate")
			return time.Time{}, time.Time{}, false
		}
	}
	return begin, end, true
}

// dayRanges turns a set of days into sorted runs of consecutive days.
func dayRanges(days map[time.Time]bool) [][2]time.Time {
	var sorted []time.Time
	for d := range days {
		sorted = append(sorted, d)
	}
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Before(sorted[j]) })
	var out [][2]time.Time
	for _, d := range sorted {
		if n := len(out); n > 0 && d.Equal(out[n-1][1].AddDate(0, 0, 1)) {
			out[n-1][1] = d
		} else {
			out = append(out, [2]time.Time{d, d})
		}
	}
	return out
}

func maxDate(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// roomRouting builds the routing of a room stay to other reservations (phase 17l), one request
// per target with one instruction per billing code and date range, by the rules of routing:
// an undated row covers the stay, dated rows are clipped to it and merged. The target and its
// guest are placeholders the orchestrator fills once the target is in the cloud: OPERA wants
// the target's guest profile as guestNameId (working request of 2026-10-27).
func (b *builder) roomRouting(in []oxi.RouteToReservation, arrival, departure, rid string, opt ReservationOptions) []RoomRoutingRequest {
	if len(in) == 0 {
		return nil
	}
	from, err1 := time.Parse(time.DateOnly, arrival)
	to, err2 := time.Parse(time.DateOnly, departure)
	if err1 != nil || err2 != nil {
		return nil // the stay dates are already reported
	}
	type target struct {
		id    string
		codes []string
		whole map[string]bool
		days  map[string]map[time.Time]bool
	}
	var targets []*target
	byID := map[string]*target{}
	for i, r := range in {
		f := fmt.Sprintf("RouteToReservations/RouteToReservation[%d]", i+1)
		if !b.routeRowSupported(f, r.RouteToProfile) {
			continue
		}
		id := trim(r.ReservationID)
		switch {
		case id == "":
			b.ps.add(SeverityError, f+"/reservationID", "", "routing has no target reservation")
			continue
		case id == rid:
			b.ps.add(SeverityError, f+"/reservationID", id, "the reservation routes to itself")
			continue
		}
		code := b.code(mapRouting, f+"/@code", r.Code, SeverityError)
		if code == "" {
			if trim(r.Code) == "" {
				b.ps.add(SeverityError, f+"/@code", "", "routing has no billing code")
			}
			continue
		}
		t := byID[id]
		if t == nil {
			t = &target{id: id, whole: map[string]bool{}, days: map[string]map[time.Time]bool{}}
			byID[id] = t
			targets = append(targets, t)
		}
		if t.days[code] == nil {
			t.days[code] = map[time.Time]bool{}
			t.codes = append(t.codes, code)
		}
		if trim(r.BeginDate) == "" {
			t.whole[code] = true
			continue
		}
		begin, end, ok := b.routeDates(f, r.RouteToProfile)
		if !ok {
			continue
		}
		for d := maxDate(begin, from); !d.After(end) && !d.After(to); d = d.AddDate(0, 0, 1) {
			t.days[code][d] = true
		}
	}
	var out []RoomRoutingRequest
	for _, t := range targets {
		var rules []RoutingRule
		for _, code := range t.codes {
			spans := [][2]time.Time{{from, to}}
			if !t.whole[code] {
				spans = dayRanges(t.days[code])
			}
			if len(spans) == 0 {
				b.ps.add(SeverityWarning, "RouteToReservations/RouteToReservation", code, "no routing row inside the stay "+arrival+".."+departure+"; code not routed")
			}
			for _, s := range spans {
				rules = append(rules, RoutingRule{
					BillingInstructions: []BillingInstruction{{BillingCode: code}},
					Duration:            allDays(RoutingTimeSpan{EndDate: s[1].Format(time.DateOnly), StartDate: s[0].Format(time.DateOnly)}),
				})
			}
		}
		if len(rules) == 0 {
			continue
		}
		out = append(out, RoomRoutingRequest{Target: t.id, Criteria: RoomRoutingCriteria{
			HotelID:       opt.HotelID,
			RefreshFolio:  true,
			ReservationID: IDRef{ID: ReservationPlaceholder(rid), Type: "Reservation"},
			Room: RoomRouting{
				GuestNameID:       IDRef{ID: ReservationGuestPlaceholder(t.id), Type: "Profile"},
				Instructions:      rules,
				ReservationNameID: IDRef{ID: ReservationPlaceholder(t.id), Type: "Reservation"},
			},
		}})
	}
	return out
}

// ReservationPlaceholder stands for the cloud ID of a reservation that is not created yet.
func ReservationPlaceholder(v5 string) string {
	return "{{reservation:" + v5 + "}}"
}

// ReservationGuestPlaceholder stands for the cloud guest profile of a V5 reservation, read
// from the cloud reservation once it exists.
func ReservationGuestPlaceholder(v5 string) string {
	return "{{reservationGuest:" + v5 + "}}"
}
