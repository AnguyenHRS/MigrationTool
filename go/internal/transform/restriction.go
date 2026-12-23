package transform

import (
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"oxi2ohip/internal/oxi"
)

// Restriction transformer (phase 14, decisions.md 2026-10-25). V5 RAVR files are change
// events: they are replayed in OXI label order per scope (block, rate code) and restriction
// kind, and only the closings still in force at the end become postRestriction or
// postBlockRestriction bodies. An opening or a clear only cancels an earlier closing of the same
// export; clearAllRestrictions and deleteRestriction are never sent, so what the hotel set in
// OPERA Cloud stays. Field names were checked against docs/ohip-specs/property/v1/par.json
// (createRestriction) and blk.json (blockRestriction).

const (
	mapRestriction = "RestrictionCodesMapping"
	// ravrAllotRate is the V5 placeholder rate code of an allotment restriction, not a rate.
	ravrAllotRate = "****allot_restr****"
	// ravrClearAll cancels every closing of its scope; it is a V5 replay event, not mapped.
	ravrClearAll = "CLEAR_ALL"
	// ravrStayOpen is not in the mapping and its meaning is not confirmed: reported, no effect
	// until the user maps it.
	ravrStayOpen = "S_OPEN"
)

// restrictionOpens gives, per OHIP opening code, the closing it cancels.
var restrictionOpens = map[string]string{
	"Open":             "Closed",
	"OpenForArrival":   "ClosedForArrival",
	"OpenForDeparture": "ClosedForDeparture",
}

// restrictionClosings are the OHIP closing codes (par.json restrictionStatusesType). The value
// says why it cannot be sent yet, "" when it can: the codes with a unit or LOS days need a V5
// value whose RAVR field is not confirmed (`days` maybe), and a value is never guessed.
var restrictionClosings = map[string]string{
	"Closed":                "",
	"ClosedForArrival":      "",
	"ClosedForDeparture":    "",
	"MinimumStayThrough":    "needs a unit; the RAVR field holding it is not confirmed",
	"MaximumStayThrough":    "needs a unit; the RAVR field holding it is not confirmed",
	"MinimumLengthOfStay":   "needs a unit; the RAVR field holding it is not confirmed",
	"MaximumLengthOfStay":   "needs a unit; the RAVR field holding it is not confirmed",
	"MinimumAdvanceBooking": "needs a unit; the RAVR field holding it is not confirmed",
	"MaximumAdvanceBooking": "needs a unit; the RAVR field holding it is not confirmed",
	"LOSNotAvailable":       "needs the LOS days; the RAVR field holding them is not confirmed",
}

// RestrictionNotMigrated lists the RAVR fields that are read but not sent, with the reason.
var RestrictionNotMigrated = map[string]string{
	"days": "meaning not confirmed (0 on CLEAR_ALL, 1-3 on S_OPEN); maybe the LOS unit",
	"RavrDetails/RavrDetail/@roomAvailability": "repeats the restriction code",
	"rateCode ****allot_restr****":             "V5 placeholder of an allotment restriction, not a rate code",
}

// RestrictionOptions configure the restriction transformer.
type RestrictionOptions struct {
	Resolver Resolver
	HotelID  string
	// BusinessDate (YYYY-MM-DD): dates before it are left out with a warning. "" = no check.
	BusinessDate string
	// BlockID gives the cloud block ID for a V5 block code. Nil, or "" from it: {{block:<code>}}.
	BlockID func(code string) string
}

// RestrictionResult is what one replay gives: the bodies to post and, per file that gives none,
// why. Lists are never nil, so they print as [].
type RestrictionResult struct {
	BlockRestrictions []BlockRestrictionBody `json:"blockRestrictions"`
	Restrictions      []RestrictionBody      `json:"restrictions"`
	Skipped           []RestrictionSkip      `json:"skipped"`
	// Openings are the dates V5 opened or cleared (phase 62f): the post names those it closed
	// earlier and OPERA Cloud still holds. Nothing is built from them.
	Openings []RestrictionOpening `json:"-"`
}

// RestrictionOpening is one opening or clear file: the block or rate plan (cloud code) it acts
// on, "" for the hotel; the closing code it opens, "" for every kind (clear); its dates.
type RestrictionOpening struct {
	Block, Rate, Code string
	Dates             []string
	File              string
}

// RestrictionSkip names a file that gives no request and why.
type RestrictionSkip struct {
	File   string `json:"file"`
	Label  int64  `json:"label"`
	Reason string `json:"reason"`
}

// RestrictionBody is the postRestriction body (par.json createRestriction).
type RestrictionBody struct {
	Restriction HotelRestriction `json:"restriction"`
	// Files are the paths of the RAVR files whose closings the body holds, in label order;
	// for the job store and the run report, never sent.
	Files []string `json:"-"`
}

// HotelRestriction is createRestrictionType; only the fields V5 fills.
type HotelRestriction struct {
	End               string            `json:"end"`
	Friday            bool              `json:"friday"`
	HotelID           string            `json:"hotelId"`
	Monday            bool              `json:"monday"`
	RatePlanCodes     []string          `json:"ratePlanCodes,omitempty"`
	RestrictionStatus RestrictionStatus `json:"restrictionStatus"`
	Saturday          bool              `json:"saturday"`
	Start             string            `json:"start"`
	Sunday            bool              `json:"sunday"`
	Thursday          bool              `json:"thursday"`
	Tuesday           bool              `json:"tuesday"`
	Wednesday         bool              `json:"wednesday"`
}

// RestrictionStatus is restrictionStatusType; unit and LOS days wait for a confirmed V5 field.
type RestrictionStatus struct {
	Code string `json:"code"`
}

// BlockRestrictionBody is the postBlockRestriction body (blk.json blockRestriction).
type BlockRestrictionBody struct {
	CreateBlockRestriction BlockRestriction `json:"createBlockRestriction"`
	// BlockCode is the V5 block code and Files the RAVR files of the body; never sent.
	BlockCode string   `json:"-"`
	Files     []string `json:"-"`
}

// BlockRestriction is createBlockRestrictionType; only the fields V5 fills.
type BlockRestriction struct {
	BlockID           IDRef             `json:"blockId"`
	End               string            `json:"end"`
	Friday            bool              `json:"friday"`
	HotelID           string            `json:"hotelId"`
	Monday            bool              `json:"monday"`
	RestrictionStatus RestrictionStatus `json:"restrictionStatus"`
	Saturday          bool              `json:"saturday"`
	Start             string            `json:"start"`
	Sunday            bool              `json:"sunday"`
	Thursday          bool              `json:"thursday"`
	Tuesday           bool              `json:"tuesday"`
	Wednesday         bool              `json:"wednesday"`
}

// restrictionScope is what an opening or a clear acts on: the same block and rate code only.
type restrictionScope struct {
	block, rate string
}

// replay holds the closings in force while the files are replayed: scope -> OHIP closing code
// -> date -> index of the file that set it.
type replay struct {
	files  []oxi.RavrFile
	state  map[restrictionScope]map[string]map[string]int
	reason map[int]string // file index -> why it gives no request (set while replaying)
	ended  map[int]string // closing file index -> what removed its dates
	opens  []openingEvent
}

// openingEvent is an opening or clear as read, its rate still the V5 code.
type openingEvent struct {
	scope restrictionScope
	code  string
	dates []string
	file  string
}

// Restrictions replays the RAVR files and builds the bodies of the closings left. Codes that
// cannot be mapped are error problems and are left out, never sent empty.
func Restrictions(files []oxi.RavrFile, opt RestrictionOptions) (*RestrictionResult, []Problem) {
	b := &builder{res: opt.Resolver}
	sorted := append([]oxi.RavrFile(nil), files...)
	oxi.SortRavr(sorted)
	rp := &replay{files: sorted, state: map[restrictionScope]map[string]map[string]int{}, reason: map[int]string{}, ended: map[int]string{}}
	for i := range sorted {
		rp.apply(b, i)
	}
	rp.cutBefore(b, opt.BusinessDate)

	out := &RestrictionResult{BlockRestrictions: []BlockRestrictionBody{}, Restrictions: []RestrictionBody{}, Skipped: []RestrictionSkip{}}
	used := rp.build(b, opt, out)
	out.Openings = rp.openings(opt)
	for i, f := range sorted {
		if used[i] {
			continue
		}
		reason := rp.reason[i]
		if reason == "" {
			reason = rp.ended[i]
		}
		if reason == "" {
			reason = "nothing left to post" // a mapping problem on its scope is reported
		}
		out.Skipped = append(out.Skipped, RestrictionSkip{File: filepath.Base(f.Path), Label: f.Ravr.Label, Reason: reason})
	}
	return out, b.ps
}

// openings gives the openings with cloud rate codes. A rate that does not map is left out
// without a problem: an opening sends nothing, and no closing was ever posted on such a rate.
func (rp *replay) openings(opt RestrictionOptions) []RestrictionOpening {
	var out []RestrictionOpening
	for _, o := range rp.opens {
		rate := o.scope.rate
		if rate != "" {
			if rate = (&builder{res: opt.Resolver}).code(mapRatePlan, "", rate, SeverityError); rate == "" {
				continue
			}
		}
		out = append(out, RestrictionOpening{Block: o.scope.block, Rate: rate, Code: o.code, Dates: o.dates, File: o.file})
	}
	return out
}

// apply replays one file.
func (rp *replay) apply(b *builder, i int) {
	f := rp.files[i]
	r := f.Ravr
	name := filepath.Base(f.Path)
	if len(f.Unknown) > 0 {
		// An unread room type or class would make a closing wider than V5 meant.
		b.ps.add(SeverityError, name, "", "elements not read: "+strings.Join(f.Unknown, ", ")+"; the restriction is not migrated")
		rp.reason[i] = "elements not read: " + strings.Join(f.Unknown, ", ")
		return
	}
	scope, ok := rp.scope(b, name, r)
	if !ok {
		rp.reason[i] = "invalid rate code on a block restriction"
		return
	}
	dates, ok := ravrDates(b, name, r)
	if !ok {
		rp.reason[i] = "invalid dates"
		return
	}
	v5 := strings.ToUpper(trim(r.Code))
	switch {
	case v5 == "":
		b.ps.add(SeverityError, name+"/currentRestrictionCode", "", "restriction has no code")
		rp.reason[i] = "no restriction code"
		return
	case v5 == ravrClearAll:
		rp.opens = append(rp.opens, openingEvent{scope, "", dates, f.Path})
		rp.reason[i] = "clear: " + rp.cancel(i, scope, "", dates)
		return
	}
	cloud, err := restrictionCode(b.res, v5)
	if err != nil {
		if v5 == ravrStayOpen {
			b.ps.add(SeverityWarning, name+"/currentRestrictionCode", v5, "meaning not confirmed (decisions.md 2026-10-25); no effect until it is mapped")
			rp.reason[i] = "S_OPEN: meaning not confirmed; no effect"
			return
		}
		b.ps.add(SeverityError, name+"/currentRestrictionCode", v5, err.Error())
		rp.reason[i] = "unmapped restriction code " + v5
		return
	}
	if closes, ok := restrictionOpens[cloud]; ok {
		rp.opens = append(rp.opens, openingEvent{scope, closes, dates, f.Path})
		rp.reason[i] = "open: " + rp.cancel(i, scope, closes, dates)
		return
	}
	why, ok := restrictionClosings[cloud]
	if !ok {
		b.ps.add(SeverityError, name+"/currentRestrictionCode", v5, "mapped to "+cloud+", which is not an OHIP restriction code")
		rp.reason[i] = "restriction code " + v5 + " mapped to an unknown OHIP code"
		return
	}
	if why != "" {
		b.ps.add(SeverityError, name+"/currentRestrictionCode", v5, cloud+" "+why+"; not migrated")
		rp.reason[i] = cloud + " " + why
		return
	}
	kinds := rp.state[scope]
	if kinds == nil {
		kinds = map[string]map[string]int{}
		rp.state[scope] = kinds
	}
	if kinds[cloud] == nil {
		kinds[cloud] = map[string]int{}
	}
	label := strconv.FormatInt(r.Label, 10)
	for _, d := range dates {
		if prev, ok := kinds[cloud][d]; ok && prev != i {
			rp.ended[prev] = "repeated by label " + label
		}
		kinds[cloud][d] = i
	}
}

// cancel removes the closings of scope on dates set by earlier files: one kind, or every kind
// when closes is "". It returns the reason recorded for the opening or clearing file.
func (rp *replay) cancel(i int, scope restrictionScope, closes string, dates []string) string {
	label := strconv.FormatInt(rp.files[i].Ravr.Label, 10)
	cancelled := map[int64]bool{}
	for kind, byDate := range rp.state[scope] {
		if closes != "" && kind != closes {
			continue
		}
		for _, d := range dates {
			if owner, ok := byDate[d]; ok {
				delete(byDate, d)
				cancelled[rp.files[owner].Ravr.Label] = true
				rp.ended[owner] = "cancelled by label " + label
			}
		}
	}
	if len(cancelled) == 0 {
		return "no earlier closing in this export on these dates; OPERA Cloud is not cleared"
	}
	var labels []string
	for l := range cancelled {
		labels = append(labels, strconv.FormatInt(l, 10))
	}
	sort.Strings(labels)
	return "cancels the closing of label " + strings.Join(labels, ", ")
}

// cutBefore drops the dates before the business date, with one warning per file that had some.
func (rp *replay) cutBefore(b *builder, businessDate string) {
	if businessDate == "" {
		return
	}
	// OPERA Cloud takes restriction dates up to five years after the business date (OPERA
	// Cloud help, Managing Restrictions); later dates are cut off rather than refused.
	last := ""
	if bd, err := time.Parse(time.DateOnly, businessDate); err == nil {
		last = bd.AddDate(restrictionMaxYears, 0, 0).Format(time.DateOnly)
	}
	cut, late := map[int]bool{}, map[int]bool{}
	for _, kinds := range rp.state {
		for _, byDate := range kinds {
			for d, owner := range byDate {
				switch {
				case d < businessDate:
					delete(byDate, d)
					cut[owner] = true
					rp.ended[owner] = "dates before the business date " + businessDate
				case last != "" && d > last:
					delete(byDate, d)
					late[owner] = true
					rp.ended[owner] = "dates after " + last + ", the last date OPERA Cloud takes"
				}
			}
		}
	}
	for i := range rp.files {
		name := filepath.Base(rp.files[i].Path) + "/TimeSpan"
		if cut[i] {
			b.ps.add(SeverityWarning, name, "", "dates before the business date "+businessDate+" are not migrated")
		}
		if late[i] {
			b.ps.add(SeverityWarning, name, "", "dates after "+last+" (business date + 5 years, the OPERA Cloud limit) are not migrated")
		}
	}
}

// firstFile names the first file (in label order) whose closings are left on a scope, so a
// problem of the scope's rate code points at a file.
func (rp *replay) firstFile(kinds map[string]map[string]int) string {
	first := -1
	for _, byDate := range kinds {
		for _, owner := range byDate {
			if first < 0 || owner < first {
				first = owner
			}
		}
	}
	if first < 0 {
		return ""
	}
	return filepath.Base(rp.files[first].Path)
}

// restrictionMaxYears is how far after the business date OPERA Cloud takes restriction dates.
const restrictionMaxYears = 5

// build turns the closings left into bodies: per scope and kind, one body per run of
// consecutive dates, every weekday set (a weekday left out in V5 splits the run). It returns the
// files that gave a body.
func (rp *replay) build(b *builder, opt RestrictionOptions, out *RestrictionResult) map[int]bool {
	used := map[int]bool{}
	scopes := make([]restrictionScope, 0, len(rp.state))
	for s := range rp.state {
		scopes = append(scopes, s)
	}
	sort.Slice(scopes, func(i, j int) bool {
		if scopes[i].block != scopes[j].block {
			return scopes[i].block < scopes[j].block
		}
		return scopes[i].rate < scopes[j].rate
	})
	for _, s := range scopes {
		kinds := rp.state[s]
		names := make([]string, 0, len(kinds))
		for k, byDate := range kinds {
			if len(byDate) > 0 {
				names = append(names, k)
			}
		}
		if len(names) == 0 {
			continue
		}
		sort.Strings(names)
		var rates []string
		if s.rate != "" {
			c := b.code(mapRatePlan, rp.firstFile(kinds)+"/rateCode", s.rate, SeverityError)
			if c == "" {
				continue // the problem is reported; never a restriction on every rate instead
			}
			rates = []string{c}
		}
		for _, k := range names {
			for _, run := range dateRuns(kinds[k]) {
				owners := map[int]bool{}
				for _, d := range run {
					used[kinds[k][d]] = true
					owners[kinds[k][d]] = true
				}
				var files []string
				for i := range rp.files {
					if owners[i] {
						files = append(files, rp.files[i].Path)
					}
				}
				start, end := run[0], run[len(run)-1]
				status := RestrictionStatus{Code: k}
				if s.block == "" {
					out.Restrictions = append(out.Restrictions, RestrictionBody{Restriction: HotelRestriction{
						Start: start, End: end, HotelID: opt.HotelID, RatePlanCodes: rates, RestrictionStatus: status,
						Monday: true, Tuesday: true, Wednesday: true, Thursday: true, Friday: true, Saturday: true, Sunday: true,
					}, Files: files})
					continue
				}
				id := ""
				if opt.BlockID != nil {
					id = opt.BlockID(s.block)
				}
				if id == "" {
					id = BlockPlaceholder(s.block)
				}
				out.BlockRestrictions = append(out.BlockRestrictions, BlockRestrictionBody{CreateBlockRestriction: BlockRestriction{
					BlockID: IDRef{ID: id, Type: "Block"}, Start: start, End: end, HotelID: opt.HotelID, RestrictionStatus: status,
					Monday: true, Tuesday: true, Wednesday: true, Thursday: true, Friday: true, Saturday: true, Sunday: true,
				}, BlockCode: s.block, Files: files})
			}
		}
	}
	return used
}

// scope reads the block and rate code of a file. A block restriction has no rate field in
// blk.json, so a real rate code on one is an error; the allotment placeholder is dropped.
func (rp *replay) scope(b *builder, name string, r *oxi.Ravr) (restrictionScope, bool) {
	s := restrictionScope{block: trim(r.BlockCode), rate: trim(r.RateCode)}
	if s.rate == ravrAllotRate {
		s.rate = ""
	}
	if s.block != "" && s.rate != "" {
		b.ps.add(SeverityError, name+"/rateCode", s.rate, "block restriction with a rate code; blk.json has no rate field")
		return s, false
	}
	return s, true
}

// restrictionCode maps a V5 restriction code through explicit entries only: RestrictionCodes
// has no cloud list and its defaultValue is not an OHIP code (decisions.md 2026-10-25).
func restrictionCode(res Resolver, v5 string) (string, error) {
	if res.Seen != nil {
		res.Seen(mapRestriction, v5)
	}
	if res.Mapping == nil {
		return "", fmt.Errorf("no mapping loaded for %s.json", mapRestriction)
	}
	f := res.Mapping.File(mapRestriction)
	if f == nil {
		return "", fmt.Errorf("mapping file %s.json is missing", mapRestriction)
	}
	r, err := f.Resolve(v5, nil, false)
	return r.Code, err
}

// ravrDates expands the time span to its dates (YYYY-MM-DD), keeping the weekdays V5 set. A
// file without DaysOfWeek covers every day.
func ravrDates(b *builder, name string, r *oxi.Ravr) ([]string, bool) {
	if r.TimeSpan == nil {
		b.ps.add(SeverityError, name+"/TimeSpan", "", "restriction has no dates")
		return nil, false
	}
	if u := strings.ToUpper(trim(r.TimeSpan.TimeUnitType)); u != "" && u != "DAY" {
		b.ps.add(SeverityError, name+"/TimeSpan/@timeUnitType", u, "only DAY time spans are known")
		return nil, false
	}
	start, n, ok := b.span(name+"/TimeSpan", r.TimeSpan)
	if !ok {
		return nil, false
	}
	flags := map[time.Weekday]string{
		time.Monday: r.Monday, time.Tuesday: r.Tuesday, time.Wednesday: r.Wednesday, time.Thursday: r.Thursday,
		time.Friday: r.Friday, time.Saturday: r.Saturday, time.Sunday: r.Sunday,
	}
	anySet := false
	for _, v := range flags {
		anySet = anySet || trim(v) != ""
	}
	var dates []string
	for d := range n {
		day := start.AddDate(0, 0, d)
		if !anySet || yes(flags[day.Weekday()]) {
			dates = append(dates, day.Format(time.DateOnly))
		}
	}
	return dates, true
}

// dateRuns splits a set of dates into sorted runs of consecutive days.
func dateRuns(byDate map[string]int) [][]string {
	dates := make([]string, 0, len(byDate))
	for d := range byDate {
		dates = append(dates, d)
	}
	sort.Strings(dates)
	var runs [][]string
	for _, d := range dates {
		if n := len(runs); n > 0 {
			last := runs[n-1][len(runs[n-1])-1]
			if p, err := time.Parse(time.DateOnly, last); err == nil && p.AddDate(0, 0, 1).Format(time.DateOnly) == d {
				runs[n-1] = append(runs[n-1], d)
				continue
			}
		}
		runs = append(runs, []string{d})
	}
	return runs
}
