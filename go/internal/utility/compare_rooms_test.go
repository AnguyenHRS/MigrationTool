package utility

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/v5report"
)

// TestCompareRoomStatus: each outcome once. Rooms go through RoomsMapping (V5 0109 is cloud
// 109); a report room out of order is left to the OO/OS utility.
func TestCompareRoomStatus(t *testing.T) {
	rep := []v5report.RoomLine{
		{Room: "0101", Status: "DI"}, // match
		{Room: "0102", Status: "IP"}, // the CSV says CL
		{Room: "0103", Status: "DI"}, // not posted yet: cloud Clean, CSV line Ready
		{Room: "0104", Status: "CL"}, // not in the CSV
		{Room: "0105", Status: "OO"}, // left to the OO/OS utility
		{Room: "0106", Status: "XX"}, // unknown code on the report
		{Room: "0107", Status: "DI"}, // cloud keeps OutOfOrder
		{Room: "0109", Status: "IP"}, // mapped room
		{Room: "0110", Status: "DI"}, // CSV line in error
	}
	cloud := map[string]ohip.RoomHK{"0101": {Status: "Dirty"}, "0102": {Status: "Clean"}, "0103": {Status: "Clean"}, "0104": {Status: "Clean"},
		"0105": {Status: "OutOfOrder"}, "0106": {Status: "Clean"}, "0107": {Status: "OutOfOrder"}, "109": {Status: "Inspected"}, "0110": {Status: "Clean"}, "0111": {Status: "Dirty"}}
	results := []Result{
		{Key: "0101", Line: 2, Room: "0101", Target: "Dirty", Status: Done},
		{Key: "0102", Line: 3, Room: "0102", Target: "Clean", Status: Done},
		{Key: "0103", Line: 4, Room: "0103", Target: "Dirty", Status: Ready},
		{Key: "0107", Line: 5, Room: "0107", Target: "Dirty", Status: Ignore},
		{Key: "0109", Line: 6, Room: "109", Target: "Inspected", Status: Done},
		{Key: "0110", Line: 7, Code: "ZZ", Status: Error, Problem: `ROOM_STATUS "ZZ" is not one of CL, DI, IP, PU`},
		{Key: "0111", Line: 8, Room: "0111", Target: "Dirty", Status: Done}, // not on the report
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "RoomsMapping.json"), []byte(`{"defaultValue":"","migrateAsIs":false,"collection":{"109":["0109"]}}`), 0o644)
	set, err := mapping.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	rooms := set.File("RoomsMapping")
	c := CompareRoomStatus(rep, results, rooms, cloud)
	want := map[string]string{
		"0101": "Match|DI|DI|DI",
		"0102": "CSV differs|IP|CL|CL",
		"0103": "Cloud differs|DI|DI|CL",
		"0104": "Missing in CSV|CL||CL",
		"0105": "Ignored|OO||OO",
		"0106": "Error|XX||CL",
		"0107": "Cloud differs|DI|DI|OO",
		"0109": "Match|IP|IP|IP",
		"0110": "Error|DI|ZZ|CL",
		"0111": "Only in CSV||DI|DI",
	}
	if got := byKey(c); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("rows\n got %v\nwant %v", got, want)
	}
	for _, r := range c.Rows {
		if r.Key == "0103" && r.Problem != "not posted yet" || r.Key == "0107" && r.Problem == "" {
			t.Errorf("problem of %s: %q", r.Key, r.Problem)
		}
	}
	tot := map[string]string{}
	for _, x := range c.Totals {
		tot[x.Label] = x.Report + "/" + x.CSV + "/" + x.Cloud
	}
	if tot["DI"] != "4/4/2" || tot["CL"] != "1/1/5" || tot["IP"] != "2/1/1" || tot["OO"] != "1/0/2" || len(c.Totals) != 6 {
		t.Errorf("totals %v", tot)
	}
	if c.Summary[Match] != 2 || c.Summary[CloudDiffers] != 2 || !c.HasDifferences() {
		t.Errorf("summary %v", c.Summary)
	}
}

// TestCompareOutOfOrder: the rooms OO or OS on the business date in any source; only the kind is
// compared; a range of the export starting later is Ignored; a range ended or completed in V5 is
// not open; rooms in service everywhere give no row.
func TestCompareOutOfOrder(t *testing.T) {
	bd := "2026-11-08"
	rep := []v5report.RoomLine{
		{Room: "0201", Status: "OO"}, // match
		{Room: "0202", Status: "OS"}, // CSV says OO
		{Room: "0203", Status: "OO"}, // not in the CSV
		{Room: "0204", Status: "OO"}, // not posted yet
		{Room: "0205", Status: "IP"}, // CSV range starts later
		{Room: "0206", Status: "IP"}, // CSV open today, report says in service
		{Room: "0207", Status: "OO"}, // cloud has OS
		{Room: "0208", Status: "IP"}, // in service everywhere: no row
		{Room: "0209", Status: "DI"}, // CSV range completed in V5: not open
		{Room: "9999", Status: "OO"}, // not in OPERA Cloud
	}
	open := func(line int, room, kind, start, end string, status string) OOORow {
		return OOORow{Result: Result{Key: room, Line: line, Room: room, Status: status}, Kind: kind, Reason: "RN", Start: start, End: end, V5Start: start}
	}
	lines := []OOORow{
		open(2, "0201", "OO", bd, "2026-11-20", Done),
		open(3, "0202", "OO", bd, "2026-11-20", Ready),
		open(4, "0204", "OO", "2026-11-01", "2026-11-09", Ready),
		open(5, "0205", "OO", "2026-12-01", "2026-12-03", Ready),
		open(6, "0206", "OS", bd, bd, Ready),
		open(7, "0207", "OO", bd, "2026-11-09", Error),
		open(8, "0209", "OO", "2026-11-01", "2026-11-30", Ignore),
		open(9, "0210", "OO", bd, bd, Ready), // not on the report
	}
	lines[5].Problem = "room 0207 is already OS RN 2026-11-01..2026-11-30 in OPERA Cloud"
	in := OOOInput{BusinessDate: bd, CloudRooms: map[string]bool{}, Ranges: []ohip.OutOfOrderRange{
		{Room: "0201", Kind: "OO", Reason: "RN", Start: bd, End: "2026-11-20"},
		{Room: "0202", Kind: "OO", Reason: "RN", Start: bd, End: "2026-11-20"},
		{Room: "0203", Kind: "OO", Reason: "RN", Start: "2026-11-01", End: "2026-11-30"},
		{Room: "0207", Kind: "OS", Reason: "RN", Start: "2026-11-01", End: "2026-11-30"},
		{Room: "0208", Kind: "OO", Reason: "RN", Start: "2026-12-01", End: "2026-12-02"}, // later: not today
	}}
	for _, r := range []string{"0201", "0202", "0203", "0204", "0205", "0206", "0207", "0208", "0209", "0210"} {
		in.CloudRooms[r] = true
	}
	c := CompareOutOfOrder(rep, lines, in)
	want := map[string]string{
		"0201": "Match|OO|OO RN 2026-11-08..2026-11-20|OO RN 2026-11-08..2026-11-20",
		"0202": "CSV differs|OS|OO RN 2026-11-08..2026-11-20|OO RN 2026-11-08..2026-11-20",
		"0203": "Missing in CSV|OO||OO RN 2026-11-01..2026-11-30",
		"0204": "Not in OPERA Cloud|OO|OO RN 2026-11-01..2026-11-09|",
		"0205": "Ignored|IP|OO RN 2026-12-01..2026-12-03|",
		"0206": "CSV differs|IP|OS RN 2026-11-08..2026-11-08|",
		"0207": "Error|OO||OS RN 2026-11-01..2026-11-30",
		"0210": "Only in CSV||OO RN 2026-11-08..2026-11-08|",
		"9999": "Not in OPERA Cloud|OO||",
	}
	if got := byKey(c); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("rows\n got %v\nwant %v", got, want)
	}
	tot := map[string]string{}
	for _, x := range c.Totals {
		tot[x.Label] = x.Report + "/" + x.CSV + "/" + x.Cloud
	}
	// A report room out of order whose export range starts later says so.
	c2 := CompareOutOfOrder([]v5report.RoomLine{{Room: "0205", Status: "OO"}}, lines[3:4], OOOInput{BusinessDate: bd, CloudRooms: in.CloudRooms})
	if len(c2.Rows) != 1 || c2.Rows[0].Status != MissingInCSV || !strings.Contains(c2.Rows[0].Problem, "starts after the report date") {
		t.Errorf("later range: %+v", c2.Rows)
	}
	c3 := CompareOutOfOrder(nil, nil, OOOInput{BusinessDate: bd, Ranges: in.Ranges[:1]})
	if len(c3.Rows) != 1 || c3.Rows[0].Status != CloudDiffers || c3.Rows[0].Problem != "room not on the report" {
		t.Errorf("cloud only: %+v", c3.Rows)
	}
	// Report OO: 0201 0203 0204 0207 9999; CSV open OO: 0201 0202 0204 0210; cloud today OO: 0201 0202 0203.
	if tot["OO"] != "5/4/3" || tot["OS"] != "1/1/1" {
		t.Errorf("totals %v", tot)
	}
}

// TestParseARDate: TRX_DATE as YYYY-MM-DD, DD-MON-YY and M/D/YYYY (export saved from Excel).
func TestParseARDate(t *testing.T) {
	for in, want := range map[string]string{"2026-07-22": "2026-07-22", "22-JUL-26": "2026-07-22", "7/22/2026": "2026-07-22", " 8/9/2026 ": "2026-08-09"} {
		if got, err := parseARDate(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"22/7/2026", "7/22/26", ""} {
		if _, err := parseARDate(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
