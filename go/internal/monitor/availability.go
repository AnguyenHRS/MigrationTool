package monitor

import (
	"errors"
	"sort"
	"strings"
	"time"

	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/v5avail"
)

// Availability monitoring (phase 20g1): the V5 availability report next to OPERA Cloud's
// AvailableRooms per cloud room type and night. AvailableRooms counts up to the sell limit,
// overbooking included, and is compared as it is: a different overbooking setup in OPERA Cloud
// shows as a difference (user decision 2026-11-08). V5 room types are put through the room type
// mapping; several V5 types mapped to one cloud type are summed. Nights before the business
// date are left out. Pure: the CLI reads the report, the store and the catalogue.

// AvailabilityInput is what the comparison reads.
type AvailabilityInput struct {
	Report     *v5avail.Report
	Cloud      []store.CloudAvailability // the saved read-back
	Ranges     []store.AvailabilityRange // the Refreshes, oldest first
	RoomTypes  *mapping.File             // RoomTypesMapping; nil: V5 codes are the cloud codes
	InCloud    func(code string) bool    // the cloud room type list (catalogue); nil: none
	UseDefault bool                      // the setting useDefaultMappingValue
	From, To   string                    // optional limits (YYYY-MM-DD, "" for none)
	Today      string                    // used as the business date when no Refresh gave one
}

// Cell is one cloud room type on one night. OC and Diff are absent while the night was never
// read back. Diff is OPERA Cloud minus V5: positive when OPERA Cloud has more rooms to sell.
type Cell struct {
	RoomType string `json:"roomType"`
	V5       int    `json:"v5"`
	OC       *int   `json:"oc,omitempty"`
	Diff     *int   `json:"diff,omitempty"`
}

// AvailabilityNight is every cloud room type of one night.
type AvailabilityNight struct {
	Night string `json:"night"`
	Cells []Cell `json:"cells"`
}

// Difference is one room type and night where V5 and OPERA Cloud differ.
type Difference struct {
	Night    string `json:"night"`
	RoomType string `json:"roomType"`
	V5Types  string `json:"v5Types"` // the V5 room types summed, joined with "+"
	V5       int    `json:"v5"`
	OC       int    `json:"oc"`
	Diff     int    `json:"diff"`
}

// CloudRoomType is one column of the comparison.
type CloudRoomType struct {
	Code         string   `json:"code"`
	V5Types      []string `json:"v5Types"`               // empty for a type only in OPERA Cloud
	OnlyInCloud  bool     `json:"onlyInCloud,omitempty"` // no V5 room type is mapped to it
	NightsDiffer int      `json:"nightsDiffer"`
	Net          int      `json:"net"`        // sum of the differences (OPERA Cloud minus V5)
	Difference   int      `json:"difference"` // room nights of difference (sizes added)
}

// Unmapped is a V5 room type the mapping gives no single cloud type: its rooms are in no column.
type Unmapped struct {
	V5Type     string `json:"v5Type"`
	Problem    string `json:"problem"`
	RoomNights int    `json:"roomNights"` // its V5 rooms over the compared nights
}

// AvailabilitySummary counts the comparison.
type AvailabilitySummary struct {
	Nights       int `json:"nights"`
	RoomTypes    int `json:"roomTypes"`
	Cells        int `json:"cells"`
	Same         int `json:"same"`
	Differ       int `json:"differ"`
	NotRead      int `json:"notRead"`    // cells of nights no Refresh read
	Difference   int `json:"difference"` // room nights of difference (sizes added)
	Unmapped     int `json:"unmapped"`
	PastNights   int `json:"pastNights"`   // report nights before the business date, left out
	OutsideRange int `json:"outsideRange"` // report nights outside --from/--to, left out
}

// AvailabilityResult is the whole comparison.
type AvailabilityResult struct {
	ReportFirst  string                    `json:"reportFirst"`
	ReportLast   string                    `json:"reportLast"`
	From         string                    `json:"from"` // nights compared; empty when none
	To           string                    `json:"to"`
	BusinessDate string                    `json:"businessDate"`
	DateSource   string                    `json:"dateSource"` // "cloud" (from the last Refresh) or "today"
	Summary      AvailabilitySummary       `json:"summary"`
	RoomTypes    []CloudRoomType           `json:"roomTypes"`
	Unmapped     []Unmapped                `json:"unmapped"`
	Differences  []Difference              `json:"differences"`
	Nights       []AvailabilityNight       `json:"nights"`
	Ranges       []store.AvailabilityRange `json:"readback"`
}

// NeedsAttention tells whether anything is not confirmed equal: a difference, an unmapped V5
// room type or a night not read back.
func (r AvailabilityResult) NeedsAttention() bool {
	return r.Summary.Differ > 0 || r.Summary.Unmapped > 0 || r.Summary.NotRead > 0
}

// CompareAvailability puts the report next to the saved read-back.
func CompareAvailability(in AvailabilityInput) AvailabilityResult {
	out := AvailabilityResult{ReportFirst: in.Report.First, ReportLast: in.Report.Last,
		RoomTypes: []CloudRoomType{}, Unmapped: []Unmapped{}, Differences: []Difference{}, Nights: []AvailabilityNight{},
		Ranges: in.Ranges}
	if out.Ranges == nil {
		out.Ranges = []store.AvailabilityRange{}
	}
	out.BusinessDate, out.DateSource = in.Today, "today"
	if n := len(in.Ranges); n > 0 && in.Ranges[n-1].BusinessDate != "" {
		out.BusinessDate, out.DateSource = in.Ranges[n-1].BusinessDate, "cloud"
	}

	// The nights compared: the report's, from the business date on, inside --from/--to.
	nightSet := map[string]bool{}
	for _, n := range in.Report.Nights {
		nightSet[n.Date] = true
	}
	var nights []string
	for d := range nightSet {
		switch {
		case d < out.BusinessDate:
			out.Summary.PastNights++
		case (in.From != "" && d < in.From) || (in.To != "" && d > in.To):
			out.Summary.OutsideRange++
		default:
			nights = append(nights, d)
		}
	}
	sort.Strings(nights)
	if len(nights) > 0 {
		out.From, out.To = nights[0], nights[len(nights)-1]
	}
	compared := map[string]bool{}
	for _, d := range nights {
		compared[d] = true
	}

	// The cloud room types read back over the compared nights; they count as "in the cloud" for
	// the mapping's same-code rule, as the catalogue's list does.
	cloud := map[[2]string]int{}
	readTypes := map[string]bool{}
	for _, c := range in.Cloud {
		if compared[c.Night] {
			cloud[[2]string{c.Night, c.RoomType}] = c.Available
			readTypes[c.RoomType] = true
		}
	}
	inCloud := func(code string) bool { return readTypes[code] || (in.InCloud != nil && in.InCloud(code)) }

	// V5 type → cloud type; columns in report order, types only in OPERA Cloud after them.
	toCloud := map[string]string{}
	columns := map[string]*CloudRoomType{}
	var order []string
	for _, v5 := range in.Report.RoomTypes {
		code, problem := resolveRoomType(in.RoomTypes, v5, inCloud, in.UseDefault)
		if problem != "" {
			out.Unmapped = append(out.Unmapped, Unmapped{V5Type: v5, Problem: problem})
			continue
		}
		toCloud[v5] = code
		if columns[code] == nil {
			columns[code] = &CloudRoomType{Code: code}
			order = append(order, code)
		}
		columns[code].V5Types = append(columns[code].V5Types, v5)
	}
	var extra []string
	for code := range readTypes {
		if columns[code] == nil {
			columns[code] = &CloudRoomType{Code: code, V5Types: []string{}, OnlyInCloud: true}
			extra = append(extra, code)
		}
	}
	sort.Strings(extra)
	order = append(order, extra...)

	v5 := map[[2]string]int{}
	unmappedNights := map[string]int{}
	for _, n := range in.Report.Nights {
		if !compared[n.Date] {
			continue
		}
		if code, ok := toCloud[n.RoomType]; ok {
			v5[[2]string{n.Date, code}] += n.Rooms
		} else {
			unmappedNights[n.RoomType] += n.Rooms
		}
	}
	for i := range out.Unmapped {
		out.Unmapped[i].RoomNights = unmappedNights[out.Unmapped[i].V5Type]
	}

	for _, d := range nights {
		read := covered(in.Ranges, d)
		night := AvailabilityNight{Night: d, Cells: make([]Cell, 0, len(order))}
		for _, code := range order {
			col := columns[code]
			c := Cell{RoomType: code, V5: v5[[2]string{d, code}]}
			out.Summary.Cells++
			if !read {
				out.Summary.NotRead++
				night.Cells = append(night.Cells, c)
				continue
			}
			oc := cloud[[2]string{d, code}] // a type OPERA Cloud did not return on a read night has none
			diff := oc - c.V5
			c.OC, c.Diff = &oc, &diff
			if diff == 0 {
				out.Summary.Same++
			} else {
				out.Summary.Differ++
				out.Summary.Difference += abs(diff)
				col.NightsDiffer++
				col.Net += diff
				col.Difference += abs(diff)
				out.Differences = append(out.Differences, Difference{Night: d, RoomType: code,
					V5Types: strings.Join(col.V5Types, "+"), V5: c.V5, OC: oc, Diff: diff})
			}
			night.Cells = append(night.Cells, c)
		}
		out.Nights = append(out.Nights, night)
	}
	for _, code := range order {
		out.RoomTypes = append(out.RoomTypes, *columns[code])
	}
	out.Summary.Nights, out.Summary.RoomTypes, out.Summary.Unmapped = len(nights), len(order), len(out.Unmapped)
	return out
}

// resolveRoomType maps a V5 room type as the post does (hard rule 4); problem is set when the
// mapping gives no single cloud type.
func resolveRoomType(f *mapping.File, v5 string, inCloud func(string) bool, useDefault bool) (code, problem string) {
	if f == nil {
		return v5, ""
	}
	res, err := f.Resolve(v5, inCloud, useDefault)
	switch {
	case err == nil:
		return res.Code, ""
	case errors.Is(err, mapping.ErrAmbiguous):
		return "", "listed under several cloud room types in RoomTypesMapping"
	default:
		return "", "no cloud room type: not in RoomTypesMapping and not an OPERA Cloud room type"
	}
}

// covered tells whether a Refresh read the night.
func covered(ranges []store.AvailabilityRange, night string) bool {
	for _, r := range ranges {
		if night >= r.From && night <= r.To {
			return true
		}
	}
	return false
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// Today is the local date as YYYY-MM-DD.
func Today() string { return time.Now().Format(time.DateOnly) }
