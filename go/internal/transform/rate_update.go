package transform

import (
	"sort"
	"strconv"
	"strings"

	"oxi2ohip/internal/oxi"
)

// Rate update (phase 19d, decisions.md 2026-10-31): a rate plan in the cloud whose export
// changed gets the whole V5 header (putRatePlan) and its details paired with the cloud
// schedules (putRatePlanSchedules with each schedule's ratePlanScheduleId); details without a
// partner are added (postRatePlanSchedules); cloud schedules V5 no longer has are left with a
// warning. Schedule packages are not sent in the PUT (user decision 2026-11-03): UAT accepted
// three putRatePlanSchedules with packages (Oracle shape, + packageGroups, +
// originalRatePlanScheduleDetail) and each time stored the schedule without them. A difference
// between the V5 packages and the cloud's is a warning; added schedules keep their packages. Pairing (user decision 2026-11-03): same start and end first, then the rest in
// start order, so a season whose dates moved keeps its schedule instead of overlapping it.

// rateScheduleIDType is the ratePlanScheduleId type of Oracle's sample "Update a Rate Plan
// Schedule".
const rateScheduleIDType = "RateSetId"

// RateVersion is the version of a rate plan kept in job step update: header and schedules
// built without the business date, so the day the export is posted on does not make a new
// version (only V5 content does).
type RateVersion struct {
	Plan      *RatePlanBody      `json:"plan"`
	Schedules *RateSchedulesBody `json:"schedules,omitempty"`
}

// RateVersionOf builds the version of a V5 rate; nil when its header does not transform.
func RateVersionOf(x *oxi.RateHeader, opt RateOptions) *RateVersion {
	opt.BusinessDate = ""
	plan, ps := RatePlanCreate(x, opt)
	if plan == nil || HasErrors(ps) {
		return nil
	}
	sched, _ := RateSchedules(x, opt)
	return &RateVersion{Plan: plan, Schedules: sched}
}

// CloudSchedule is one rate plan schedule as getRatePlanSchedules returns it, with what the
// read-back compares.
type CloudSchedule struct {
	ID        string
	Start     string
	End       string
	RoomTypes []string
	Base      string             // advancedDailyBaseRatePlanCode
	Weekdays  map[string]bool    // monday..sunday
	Packages  []string           // rateSchedulePackages.packages[].code
	Groups    []string           // rateSchedulePackages.packageGroups[].code (phase 40f)
	Offset    *float64           // advancedBaseRateOffset.offset
	FlatOrPct string             // advancedBaseRateOffset.flatOrPercentage
	Amounts   map[string]float64 // rateAmounts, keyed as AmountsOf (phase 40a); nil = none
}

// AmountsOf lists a schedule's prices by name (onePersonRate.., extraPersonRate,
// extraChildRate, oneChildRate, and "bucket <min>-<max>" per age bucket), so the read-back compares what
// was sent with what OPERA Cloud holds, whatever the order of the age buckets.
func AmountsOf(a *RateAmounts) map[string]float64 {
	if a == nil {
		return nil
	}
	out := map[string]float64{}
	for name, v := range map[string]*float64{"onePersonRate": a.OnePersonRate, "twoPersonRate": a.TwoPersonRate,
		"threePersonRate": a.ThreePersonRate, "fourPersonRate": a.FourPersonRate, "fivePersonRate": a.FivePersonRate,
		"extraPersonRate": a.ExtraPersonRate, "extraChildRate": a.ExtraChildRate, "oneChildRate": a.OneChildRate} {
		if v != nil {
			out[name] = *v
		}
	}
	for _, bk := range a.RateByAgeBuckets {
		// A bucket sent without ages (no cloud bucket, phase 40i) cannot be matched: not compared.
		if bk.RateAmount != nil && bk.MinimumAge != nil && bk.MaximumAge != nil {
			out["bucket "+strconv.Itoa(*bk.MinimumAge)+"-"+strconv.Itoa(*bk.MaximumAge)] = *bk.RateAmount
		}
	}
	return out
}

// RateScheduleID is ratePlanScheduleId (uniqueID_Type).
type RateScheduleID struct {
	ID   string `json:"id"`
	Type string `json:"type"`
}

// RateScheduleChange is one updateRatePlanSchedulesType entry.
type RateScheduleChange struct {
	RatePlanScheduleDetail RateSchedule   `json:"ratePlanScheduleDetail"`
	RatePlanScheduleID     RateScheduleID `json:"ratePlanScheduleId"`
}

// PutRateSchedulesBody is the putRatePlanSchedules body.
type PutRateSchedulesBody struct {
	HotelID              string               `json:"hotelId"`
	RatePlanCode         string               `json:"ratePlanCode"`
	RatePlanScheduleList []RateScheduleChange `json:"ratePlanScheduleList"`
}

// RateScheduleUpdate pairs the V5 schedules (built with the business date) with the cloud
// ones. Cloud schedules that ended before the business date are history: never paired or
// changed. A paired cloud schedule that started before the business date keeps its start when
// the V5 one was moved to the business date, so the nights already sold stay as they are.
func RateScheduleUpdate(v5 *RateSchedulesBody, cloud []CloudSchedule, businessDate string) (*PutRateSchedulesBody, *RateSchedulesBody, []Problem) {
	var ps problems
	var open []CloudSchedule
	for _, c := range cloud {
		if businessDate != "" && c.End != "" && c.End < businessDate {
			continue
		}
		if c.ID == "" {
			ps.add(SeverityError, "ratePlanScheduleId", "", "schedule "+c.Start+" to "+c.End+" in OPERA Cloud came without its ratePlanScheduleId; the rate plan cannot be updated")
			continue
		}
		open = append(open, c)
	}
	if v5 == nil {
		v5 = &RateSchedulesBody{}
	}
	used := make([]bool, len(open))
	partner := make([]int, len(v5.RatePlanScheduleList))
	for i := range partner {
		partner[i] = -1
	}
	// Pass 1: same start and end.
	for i, s := range v5.RatePlanScheduleList {
		for j, c := range open {
			if !used[j] && c.Start == s.Start && c.End == s.End {
				partner[i], used[j] = j, true
				break
			}
		}
	}
	// Pass 2: the rest in start order.
	var restV, restC []int
	for i := range v5.RatePlanScheduleList {
		if partner[i] < 0 {
			restV = append(restV, i)
		}
	}
	for j := range open {
		if !used[j] {
			restC = append(restC, j)
		}
	}
	sort.SliceStable(restV, func(a, b int) bool {
		return v5.RatePlanScheduleList[restV[a]].Start < v5.RatePlanScheduleList[restV[b]].Start
	})
	sort.SliceStable(restC, func(a, b int) bool { return open[restC[a]].Start < open[restC[b]].Start })
	for k := 0; k < len(restV) && k < len(restC); k++ {
		partner[restV[k]], used[restC[k]] = restC[k], true
	}

	put := &PutRateSchedulesBody{HotelID: v5.HotelID, RatePlanCode: v5.RatePlanCode}
	post := &RateSchedulesBody{HotelID: v5.HotelID, RatePlanCode: v5.RatePlanCode}
	for i, s := range v5.RatePlanScheduleList {
		if partner[i] < 0 {
			post.RatePlanScheduleList = append(post.RatePlanScheduleList, s)
			continue
		}
		c := open[partner[i]]
		if businessDate != "" && c.Start < businessDate && s.Start <= businessDate {
			s.Start = c.Start
		}
		if v5p := packageCodes(s.RateSchedulePackages); !sameSet(v5p, c.Packages) {
			ps.add(SeverityWarning, "rateSchedulePackages", c.ID, "schedule "+c.ID+" ("+c.Start+" to "+c.End+"): packages in OPERA Cloud "+
				listOrNone(c.Packages)+", in V5 "+listOrNone(v5p)+"; a rate update does not send schedule packages (OPERA Cloud drops them): change them in OPERA Cloud")
		}
		s.RateSchedulePackages = nil
		put.RatePlanScheduleList = append(put.RatePlanScheduleList, RateScheduleChange{
			RatePlanScheduleDetail: s, RatePlanScheduleID: RateScheduleID{ID: c.ID, Type: rateScheduleIDType}})
	}
	for j, c := range open {
		if !used[j] {
			ps.add(SeverityWarning, "ratePlanScheduleId", c.ID, "schedule "+c.Start+" to "+c.End+" in OPERA Cloud has no V5 detail any more; left as it is")
		}
	}
	if len(put.RatePlanScheduleList) == 0 {
		put = nil
	}
	if len(post.RatePlanScheduleList) == 0 {
		post = nil
	}
	return put, post, ps
}

func packageCodes(p *RatePackages) []string {
	var codes []string
	if p != nil {
		for _, c := range p.Packages {
			codes = append(codes, c.Code)
		}
	}
	return codes
}

func listOrNone(codes []string) string {
	if len(codes) == 0 {
		return "none"
	}
	return strings.Join(codes, ",")
}

// CloudRatePlan is what the read-back of a rate update compares.
type CloudRatePlan struct {
	BaseType        string
	StartSell       string
	EndSell         string
	CurrencyCode    string
	ExchangePosting string
	Schedules       []CloudSchedule
}

// CheckRateUpdate lists what the read-back lacks: the header fields sent that getRatePlan
// returns, and every schedule sent (a changed one by its id, an added one by its dates) with
// its dates, weekdays, room types and base rate.
func CheckRateUpdate(plan *RatePlanBody, put *PutRateSchedulesBody, post *RateSchedulesBody, got CloudRatePlan) []string {
	var diff []string
	cmp := func(field, want, have string) {
		if want != "" && !strings.EqualFold(want, have) {
			diff = append(diff, field+" "+have+", sent "+want)
		}
	}
	if plan != nil {
		p := plan.RatePlan
		cmp("baseType", p.PrimaryDetails.BaseType, got.BaseType)
		cmp("startSellDate", p.PrimaryDetails.StartSellDate, got.StartSell)
		cmp("endSellDate", p.PrimaryDetails.EndSellDate, got.EndSell)
		if t := p.TransactionDetails; t != nil {
			cmp("currencyCode", t.CurrencyCode, got.CurrencyCode)
			cmp("exchangePosting", t.ExchangePosting, got.ExchangePosting)
		}
	}
	if put != nil {
		for _, c := range put.RatePlanScheduleList {
			if s, ok := findSchedule(got.Schedules, func(s CloudSchedule) bool { return s.ID == c.RatePlanScheduleID.ID }); !ok {
				diff = append(diff, "schedule "+c.RatePlanScheduleID.ID+" is gone")
			} else {
				diff = append(diff, scheduleDiff("schedule "+c.RatePlanScheduleID.ID, c.RatePlanScheduleDetail, s)...)
			}
		}
	}
	if post != nil {
		for _, w := range post.RatePlanScheduleList {
			if s, ok := findSchedule(got.Schedules, func(s CloudSchedule) bool { return s.Start == w.Start && s.End == w.End }); !ok {
				diff = append(diff, "added schedule "+w.Start+" to "+w.End+" not found")
			} else {
				diff = append(diff, scheduleDiff("added schedule "+w.Start, w, s)...)
			}
		}
	}
	return diff
}

// CheckSchedulesCreated lists what OPERA Cloud does not hold of the schedules a create sent
// (phase 40e, user 2026-11-26): each one is found by its dates and room types and compared as
// a rate update's are, prices included. UAT HRSSG accepted an extraChildRate and stored
// nothing (phase 40b): only a read-back sees that.
func CheckSchedulesCreated(sent *RateSchedulesBody, got []CloudSchedule) []string {
	var diff []string
	if sent == nil {
		return nil
	}
	for _, w := range sent.RatePlanScheduleList {
		name := "schedule " + w.Start + " to " + w.End + " " + strings.Join(w.RoomTypeList, ",")
		s, ok := findSchedule(got, func(s CloudSchedule) bool {
			return s.Start == w.Start && s.End == w.End && sameSet(w.RoomTypeList, s.RoomTypes)
		})
		if !ok {
			diff = append(diff, name+" is not in OPERA Cloud")
			continue
		}
		diff = append(diff, scheduleDiff(name, w, s)...)
	}
	return diff
}

// MissingSchedules lists the schedules of sent that OPERA Cloud does not hold yet (phase 40k):
// each cloud schedule answers for one sent schedule with the same dates, room types and
// weekdays. A post that stopped between schedule batches sends only these on the next run, so
// nothing is created twice.
func MissingSchedules(sent *RateSchedulesBody, got []CloudSchedule) []RateSchedule {
	if sent == nil {
		return nil
	}
	used := make([]bool, len(got))
	var missing []RateSchedule
	for _, w := range sent.RatePlanScheduleList {
		days := map[string]bool{"monday": w.Monday, "tuesday": w.Tuesday, "wednesday": w.Wednesday,
			"thursday": w.Thursday, "friday": w.Friday, "saturday": w.Saturday, "sunday": w.Sunday}
		found := false
		for i, g := range got {
			if used[i] || g.Start != w.Start || g.End != w.End || !sameSet(w.RoomTypeList, g.RoomTypes) {
				continue
			}
			if g.Weekdays != nil && !sameDays(days, g.Weekdays) {
				continue
			}
			used[i], found = true, true
			break
		}
		if !found {
			missing = append(missing, w)
		}
	}
	return missing
}

func sameDays(a, b map[string]bool) bool {
	for _, d := range []string{"monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"} {
		if a[d] != b[d] {
			return false
		}
	}
	return true
}

func findSchedule(list []CloudSchedule, match func(CloudSchedule) bool) (CloudSchedule, bool) {
	for _, s := range list {
		if match(s) {
			return s, true
		}
	}
	return CloudSchedule{}, false
}

func scheduleDiff(name string, want RateSchedule, got CloudSchedule) []string {
	var diff []string
	if want.Start != got.Start || want.End != got.End {
		diff = append(diff, name+" dates "+got.Start+" to "+got.End+", sent "+want.Start+" to "+want.End)
	}
	days := map[string]bool{"monday": want.Monday, "tuesday": want.Tuesday, "wednesday": want.Wednesday,
		"thursday": want.Thursday, "friday": want.Friday, "saturday": want.Saturday, "sunday": want.Sunday}
	if got.Weekdays != nil {
		for _, d := range []string{"monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"} {
			if days[d] != got.Weekdays[d] {
				diff = append(diff, name+" "+d+" differs")
			}
		}
	}
	if len(want.RoomTypeList) > 0 && !sameSet(want.RoomTypeList, got.RoomTypes) {
		diff = append(diff, name+" room types "+strings.Join(got.RoomTypes, ",")+", sent "+strings.Join(want.RoomTypeList, ","))
	}
	if want.AdvancedDailyBaseRatePlanCode != "" && !strings.EqualFold(want.AdvancedDailyBaseRatePlanCode, got.Base) {
		diff = append(diff, name+" base rate "+got.Base+", sent "+want.AdvancedDailyBaseRatePlanCode)
	}
	if o := want.AdvancedBaseRateOffset; o != nil && o.Offset != nil {
		if got.Offset == nil || *got.Offset != *o.Offset {
			have := "none"
			if got.Offset != nil {
				have = strconv.FormatFloat(*got.Offset, 'f', -1, 64)
			}
			diff = append(diff, name+" offset "+have+", sent "+strconv.FormatFloat(*o.Offset, 'f', -1, 64))
		}
		if o.FlatOrPercentage != "" && got.FlatOrPct != "" && !strings.EqualFold(o.FlatOrPercentage, got.FlatOrPct) {
			diff = append(diff, name+" offset type "+got.FlatOrPct+", sent "+o.FlatOrPercentage)
		}
	}
	// Each price sent must be held as sent (phases 40a, 40e); a price not sent is not compared.
	// A cloud schedule without rateAmounts holds none of them.
	{
		sent := AmountsOf(want.RateAmounts)
		names := make([]string, 0, len(sent))
		for n := range sent {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			if have, ok := got.Amounts[n]; !ok || have != sent[n] {
				h := "none"
				if ok {
					h = strconv.FormatFloat(have, 'f', -1, 64)
				}
				diff = append(diff, name+" "+n+" "+h+", sent "+strconv.FormatFloat(sent[n], 'f', -1, 64))
			}
		}
	}
	// Packages are compared where they were sent: only an added schedule carries them.
	if codes := packageCodes(want.RateSchedulePackages); len(codes) > 0 && !sameSet(codes, got.Packages) {
		diff = append(diff, name+" packages "+listOrNone(got.Packages)+", sent "+strings.Join(codes, ","))
	}
	if want.RateSchedulePackages != nil {
		var groups []string
		for _, g := range want.RateSchedulePackages.PackageGroups {
			groups = append(groups, g.Code)
		}
		if len(groups) > 0 && !sameSet(groups, got.Groups) {
			diff = append(diff, name+" package groups "+listOrNone(got.Groups)+", sent "+strings.Join(groups, ","))
		}
	}
	return diff
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := map[string]int{}
	for _, x := range a {
		seen[strings.ToUpper(x)]++
	}
	for _, x := range b {
		seen[strings.ToUpper(x)]--
	}
	for _, n := range seen {
		if n != 0 {
			return false
		}
	}
	return true
}
