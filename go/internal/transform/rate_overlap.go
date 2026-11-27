package transform

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
)

// rateCodeMax is the longest rate code OPERA Cloud accepts (OPERAWS-PAR01288, phase 40m).
const rateCodeMax = 12

// resolveOverlaps applies the rules for V5 details that price a room type twice (phase 40m,
// user 2026-11-27). OPERA Cloud refuses a schedule that overlaps another one of the same room
// type ("Pricing schedule already defined", PAR01495) and then creates none of the rate's
// schedules, so the export's double lines are settled here, before posting:
//
//  1. A room type with a line of its own and a line shared with other room types (VRIRH
//     M3EBO25K-AI: "BV" 383.76 and "SBV, BV" 406.80) for the same nights and days takes the
//     shared line's price: its own line is left out, with a warning.
//  2. Two lines with the same room types, nights and days where one only adds prices to the
//     other (VRIRH M2EBO15K-FB: SBV 390.10, and SBV 390.10 with child2 83) are one line: the
//     fuller one is kept, with a warning. Two identical lines keep the first.
//  3. Any other overlap of a room type is an error: which price is right is the hotel's call.
//
// The dates compared are the ones posted (a past start already moved to the business date).
// fields names each schedule's V5 detail, in the same order.
func (b *builder) resolveOverlaps(list []RateSchedule, fields []string) []RateSchedule {
	drop := make([]bool, len(list))
	// Rule 1: a one-room line under a shared line of the same nights and days.
	for i, own := range list {
		if len(own.RoomTypeList) != 1 {
			continue
		}
		rt := own.RoomTypeList[0]
		for j, shared := range list {
			if j == i || drop[j] || len(shared.RoomTypeList) < 2 || !slices.Contains(shared.RoomTypeList, rt) || !sameNights(own, shared) {
				continue
			}
			drop[i] = true
			b.ps.add(SeverityWarning, fields[i]+"/roomTypeList", rt, "room type "+rt+" "+own.Start+" to "+own.End+
				" is also in "+fields[j]+" ("+strings.Join(shared.RoomTypeList, ", ")+"): sent with that line's price, this line is not migrated")
			break
		}
	}
	// Rule 2: the same room types, nights and days, one line only adding to the other.
	for i := range list {
		for j := i + 1; j < len(list); j++ {
			if drop[i] || drop[j] || !sameRooms(list[i], list[j]) || !sameNights(list[i], list[j]) {
				continue
			}
			lesser, fuller := -1, -1
			switch {
			case covers(list[i], list[j]): // i holds everything j has: the first is kept
				lesser, fuller = j, i
			case covers(list[j], list[i]):
				lesser, fuller = i, j
			}
			if lesser < 0 {
				continue // prices differ: rule 3 reports it
			}
			drop[lesser] = true
			b.ps.add(SeverityWarning, fields[lesser], strings.Join(list[lesser].RoomTypeList, ","), "line "+list[lesser].Start+" to "+list[lesser].End+
				" repeats "+fields[fuller]+", which has the same prices and maybe more: not migrated, "+fields[fuller]+" is sent")
		}
	}
	// Rule 3: what is left may not overlap.
	for i := range list {
		for j := i + 1; j < len(list); j++ {
			if drop[i] || drop[j] || !overlaps(list[i], list[j]) {
				continue
			}
			rooms := sharedRooms(list[i], list[j])
			b.ps.add(SeverityError, fields[j], strings.Join(rooms, ","), "room type "+strings.Join(rooms, ", ")+" is priced twice: "+
				fields[i]+" "+list[i].Start+" to "+list[i].End+" and this line "+list[j].Start+" to "+list[j].End+
				" overlap on the same days; OPERA Cloud refuses the rate's prices (PAR01495): keep one line in the export")
		}
	}
	out := list[:0:0]
	for i, s := range list {
		if !drop[i] {
			out = append(out, s)
		}
	}
	return out
}

func scheduleDays(s RateSchedule) [7]bool {
	return [7]bool{s.Monday, s.Tuesday, s.Wednesday, s.Thursday, s.Friday, s.Saturday, s.Sunday}
}

func sameNights(a, b RateSchedule) bool {
	return a.Start == b.Start && a.End == b.End && scheduleDays(a) == scheduleDays(b)
}

func sameRooms(a, b RateSchedule) bool {
	x, y := slices.Clone(a.RoomTypeList), slices.Clone(b.RoomTypeList)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(x, y)
}

// sharedRooms is the room types both schedules price; a schedule without room types holds
// every room type.
func sharedRooms(a, b RateSchedule) []string {
	switch {
	case len(a.RoomTypeList) == 0:
		return b.RoomTypeList
	case len(b.RoomTypeList) == 0:
		return a.RoomTypeList
	}
	var out []string
	for _, r := range a.RoomTypeList {
		if slices.Contains(b.RoomTypeList, r) {
			out = append(out, r)
		}
	}
	return out
}

// overlaps: a room type in both, dates that cross (inclusive, ISO dates compare as text) and a
// day of the week in both.
func overlaps(a, b RateSchedule) bool {
	if a.Start > b.End || b.Start > a.End {
		return false
	}
	if len(a.RoomTypeList) > 0 && len(b.RoomTypeList) > 0 && len(sharedRooms(a, b)) == 0 {
		return false
	}
	da, db := scheduleDays(a), scheduleDays(b)
	for i := range da {
		if da[i] && db[i] {
			return true
		}
	}
	return false
}

// covers tells whether schedule a holds every value b has, with the same value (a may have
// more, such as a child price). Both are compared as the JSON that is posted.
func covers(a, b RateSchedule) bool {
	var ma, mb any
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	if json.Unmarshal(ja, &ma) != nil || json.Unmarshal(jb, &mb) != nil {
		return false
	}
	return subset(mb, ma)
}

// subset: every key of small is in big with a value that is itself a subset; anything that
// is not an object must be equal.
func subset(small, big any) bool {
	sm, ok1 := small.(map[string]any)
	bm, ok2 := big.(map[string]any)
	if !ok1 || !ok2 {
		return reflect.DeepEqual(small, big)
	}
	for k, v := range sm {
		w, ok := bm[k]
		if !ok || !subset(v, w) {
			return false
		}
	}
	return true
}
