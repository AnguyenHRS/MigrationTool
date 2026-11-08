package utility

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/v5report"
)

// Room status and OO/OS against the V5 Room Status report (phase 20e, decisions.md 2026-11-08).
// The report is a snapshot of every room on the day it was printed, taken as the hotel's
// business date. Statuses are shown as the V5 codes on all three sides.

// hkCodes turns OPERA Cloud's housekeeping status into the V5 code.
var hkCodes = map[string]string{"Clean": "CL", "Dirty": "DI", "Inspected": "IP", "Pickup": "PU", "OutOfOrder": "OO", "OutOfService": "OS"}

// roomStatusOrder is the order of the status totals.
var roomStatusOrder = []string{"CL", "DI", "IP", "PU", "OO", "OS"}

// cloudRoomOf maps a V5 room to its cloud room through RoomsMapping ("" when it does not resolve
// to a room OPERA Cloud has).
func cloudRoomOf(rooms *mapping.File, room string, inCloud func(string) bool) string {
	if rooms == nil {
		rooms = &mapping.File{Name: "RoomsMapping.json"}
	}
	res, err := rooms.Resolve(room, inCloud, false)
	if err != nil || !inCloud(res.Code) {
		return ""
	}
	return res.Code
}

// summarize counts the rows per outcome.
func summarize(rows []CompareRow) map[string]int {
	s := map[string]int{}
	for _, r := range rows {
		s[r.Status]++
	}
	return s
}

// CompareRoomStatus matches each room of the report with its line of the room-status export
// (checked by CheckRoomStatus) and its housekeeping status in OPERA Cloud. A room the report
// shows out of order or out of service is left to the OO/OS utility (Ignored).
func CompareRoomStatus(rep []v5report.RoomLine, results []Result, rooms *mapping.File, cloud map[string]ohip.RoomHK) Comparison {
	inCloud := func(code string) bool { _, ok := cloud[code]; return ok }
	csvCode := func(r Result) string {
		if c, ok := hkCodes[r.Target]; ok {
			return c
		}
		return r.Code // a status the check refused
	}
	byRoom := map[string]int{}
	for i, r := range results {
		if _, dup := byRoom[r.Key]; !dup {
			byRoom[r.Key] = i
		}
	}
	used := map[int]bool{}
	var rows []CompareRow
	for _, l := range rep {
		row := CompareRow{Key: l.Room, Report: l.Status}
		room := cloudRoomOf(rooms, l.Room, inCloud)
		if room != "" {
			row.CloudID, row.Cloud = room, cloudCode(cloud[room].Status)
		}
		i, inCSV := byRoom[l.Room]
		var r Result
		if inCSV {
			r = results[i]
			used[i] = true
			row.CSV, row.Lines = csvCode(r), []int{r.Line}
		}
		switch {
		case l.Status == "OO" || l.Status == "OS":
			row.Status, row.Problem = Ignored, "out of order or out of service on the report: compared by the Out of order / service utility"
		case roomStatuses[l.Status] == "":
			row.Status, row.Problem = Error, fmt.Sprintf("ROOM_STATUS %q on the report is not one of CL, DI, IP, PU, OO, OS", l.Status)
		case !inCSV:
			row.Status = MissingInCSV
		case r.Status == Error:
			row.Status, row.Problem = Error, r.Problem
		case row.CSV != l.Status:
			row.Status = CSVDiffers
		case room == "":
			row.Status, row.Problem = NotInCloud, fmt.Sprintf("room %s is not in OPERA Cloud and not in RoomsMapping.json", l.Room)
		case row.Cloud != l.Status:
			row.Status = CloudDiffers
			switch {
			case cloud[room].OutOfOrder():
				row.Problem = "room is " + cloud[room].Status + " in OPERA Cloud: it keeps that status"
			case r.Status == Ready:
				row.Problem = "not posted yet"
			}
		default:
			row.Status = Match
		}
		rows = append(rows, row)
	}
	for i, r := range results {
		if used[i] {
			continue
		}
		row := CompareRow{Key: r.Key, CSV: csvCode(r), Lines: []int{r.Line}, CloudID: r.Room, Status: OnlyInCSV, Problem: r.Problem}
		if r.Room != "" {
			row.Cloud = cloudCode(cloud[r.Room].Status)
		}
		rows = append(rows, row)
	}

	count := map[string][3]int{} // report, CSV, cloud
	for _, l := range rep {
		c := count[l.Status]
		c[0]++
		count[l.Status] = c
	}
	for _, r := range results {
		code := csvCode(r)
		c := count[code]
		c[1]++
		count[code] = c
	}
	for _, hk := range cloud {
		code := cloudCode(hk.Status)
		c := count[code]
		c[2]++
		count[code] = c
	}
	return Comparison{Rows: rows, Summary: summarize(rows), Totals: statusTotals(count)}
}

// cloudCode is the V5 code of a cloud housekeeping status (the status itself when unknown).
func cloudCode(status string) string {
	if c, ok := hkCodes[status]; ok {
		return c
	}
	return status
}

// statusTotals lists the room counts per status (report, CSV, cloud) in the usual order.
func statusTotals(count map[string][3]int) []CompareTotal {
	var out []CompareTotal
	for _, code := range roomStatusOrder {
		c := count[code]
		out = append(out, CompareTotal{Label: code, Report: strconv.Itoa(c[0]), CSV: strconv.Itoa(c[1]), Cloud: strconv.Itoa(c[2])})
	}
	return out
}

// ooRoom is what the report, the export and OPERA Cloud say about one room on the business date.
type ooRoom struct {
	v5         string // the V5 room
	report     string // the report's status ("" when the room is not on the report)
	reportLine bool
	open       *OOORow // the export's range open on the business date
	later      []OOORow
	errs       []OOORow
	cloud      *ohip.OutOfOrderRange
}

// CompareOutOfOrder matches the rooms that are out of order or out of service on the business
// date in the report, in the OO/OS export (a range not completed that covers the date) or in
// OPERA Cloud. Only the kind is compared: the report prints no reason and no dates. A range of
// the export that starts later is Ignored.
func CompareOutOfOrder(rep []v5report.RoomLine, lines []OOORow, in OOOInput) Comparison {
	bd := in.BusinessDate
	inCloud := func(c string) bool { return in.CloudRooms[c] }
	rooms := map[string]*ooRoom{}
	get := func(key, v5 string) *ooRoom {
		r, ok := rooms[key]
		if !ok {
			r = &ooRoom{v5: v5}
			rooms[key] = r
		}
		return r
	}
	var lost []CompareRow // report rooms out of order that OPERA Cloud does not know
	for _, l := range rep {
		room := cloudRoomOf(in.Rooms, l.Room, inCloud)
		if room == "" {
			if l.Status == "OO" || l.Status == "OS" {
				lost = append(lost, CompareRow{Key: l.Room, Report: l.Status, Status: NotInCloud,
					Problem: fmt.Sprintf("room %s is not in OPERA Cloud and not in RoomsMapping.json", l.Room)})
			}
			continue
		}
		r := get(room, l.Room)
		r.report, r.reportLine = l.Status, true
	}
	for i := range lines {
		l := lines[i]
		key := l.Room
		if key == "" {
			key = "v5:" + l.Key // not resolved: kept apart under the V5 room
		}
		r := get(key, l.Key)
		switch {
		case l.Status == Error:
			r.errs = append(r.errs, l)
		case l.Status == Ignore: // completed in V5 or ended before the business date
		case l.Start > bd:
			r.later = append(r.later, l)
		case l.Start <= bd && l.End >= bd && r.open == nil:
			r.open = &lines[i]
		}
	}
	cloudToday := map[string]bool{}
	for i, c := range in.Ranges {
		if c.Start <= bd && c.End >= bd && !cloudToday[c.Room] {
			cloudToday[c.Room] = true
			get(c.Room, "").cloud = &in.Ranges[i]
		}
	}

	keys := make([]string, 0, len(rooms))
	for k := range rooms {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var rows []CompareRow
	count := map[string][3]int{}
	for _, k := range keys {
		r := rooms[k]
		rep := ""
		if r.report == "OO" || r.report == "OS" {
			rep = r.report
		}
		csvKind, cloudKind := "", ""
		row := CompareRow{Key: r.v5, Report: r.report}
		if row.Key == "" {
			row.Key = k
		}
		if !strings.HasPrefix(k, "v5:") {
			row.CloudID = k
		}
		if r.open != nil {
			csvKind = r.open.Kind
			row.CSV = r.open.Kind + " " + r.open.span()
			row.Lines = []int{r.open.Line}
		}
		if r.cloud != nil {
			cloudKind = r.cloud.Kind
			row.Cloud = r.cloud.Kind + " " + r.cloud.Reason + " " + r.cloud.Start + ".." + r.cloud.End
		}
		for _, c := range []struct {
			kind string
			at   int
		}{{rep, 0}, {csvKind, 1}, {cloudKind, 2}} {
			if c.kind != "" {
				t := count[c.kind]
				t[c.at]++
				count[c.kind] = t
			}
		}
		if rep == "" && csvKind == "" && cloudKind == "" {
			switch {
			case len(r.errs) > 0:
				row.Status, row.Problem, row.Lines = Error, r.errs[0].Problem, []int{r.errs[0].Line}
			case len(r.later) > 0:
				l := r.later[0]
				row.Status, row.CSV, row.Lines = Ignored, l.Kind+" "+l.span(), []int{l.Line}
				row.Problem = "starts on " + l.Start + ", after the report date (business date " + bd + ")"
			default:
				continue // in service everywhere
			}
			rows = append(rows, row)
			continue
		}
		switch {
		case len(r.errs) > 0 && r.open == nil:
			row.Status, row.Problem, row.Lines = Error, r.errs[0].Problem, []int{r.errs[0].Line}
		case rep != csvKind && csvKind == "":
			row.Status = MissingInCSV
			if len(r.later) > 0 { // the export has the room, but from a later date
				l := r.later[0]
				row.Lines = []int{l.Line}
				row.Problem = "the export's range " + l.Kind + " " + l.span() + " starts after the report date (business date " + bd + ")"
			}
		case rep != csvKind && !r.reportLine:
			row.Status, row.Problem = OnlyInCSV, "room not on the report"
		case rep != csvKind:
			row.Status = CSVDiffers
		case rep != cloudKind && cloudKind == "":
			row.Status = NotInCloud
			if r.open != nil && r.open.Status == Ready {
				row.Problem = "not posted yet"
			}
		case rep != cloudKind:
			row.Status = CloudDiffers
			if !r.reportLine {
				row.Problem = "room not on the report"
			}
		default:
			row.Status = Match
		}
		rows = append(rows, row)
	}
	for _, l := range lost {
		t := count[l.Report]
		t[0]++
		count[l.Report] = t
	}
	rows = append(rows, lost...)
	var totals []CompareTotal
	for _, code := range []string{"OO", "OS"} {
		c := count[code]
		totals = append(totals, CompareTotal{Label: code, Report: strconv.Itoa(c[0]), CSV: strconv.Itoa(c[1]), Cloud: strconv.Itoa(c[2])})
	}
	return Comparison{Rows: rows, Summary: summarize(rows), Totals: totals}
}
