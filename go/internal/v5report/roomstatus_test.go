package v5report

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// rsHeader is the header of the V5 Room Status report as delimited data.
const rsHeader = "ROOM_RESV_STATUS_ORD\tROOM_RESV_STATUS_DESC\tOROOM\tROOM\tRESORT\tASSIGN_TYPE\tHK_STATUS\tROOM_TYPE\tHK_SECTION_CODE\tOCCUPANT_DISCREPANCY\tSHARED_YN\tFO_STATUS\tQUERY_TYPE\tRESV_STATUS_LIST\tROOM_STATUS\tSTATUS_PER_ROOM\tSHARE_FLAG\r\n"

// rsLine is one report line: the room padded as V5 prints it in OROOM.
func rsLine(room, resort, fo, query, status string) string {
	return strings.Join([]string{"ABA", "Desc", "        " + room + "        ", room, resort, "", fo, "KGB", "1.1", "9", "N", fo, query, "9", status, "", " "}, "\t") + "\r\n"
}

// TestParseRoomStatus: only the ALL section is read (BLOCKED and DUE OUT repeat rooms), the LOGO
// line and the empty end are skipped, statuses are upper-cased.
func TestParseRoomStatus(t *testing.T) {
	txt := rsHeader + rsLine("0201", "H1", "OCC", "ALL", "ip") + rsLine("0202", "H1", "VAC", "ALL", "OO") +
		rsLine("0201", "H1", "OCC", "DUE OUT", "IP") + rsLine("0202", "H1", "VAC", "BLOCKED", "OO") + "LOGO\r\n\r\n"
	got, err := ParseRoomStatus(strings.NewReader(txt))
	if err != nil {
		t.Fatal(err)
	}
	want := []RoomLine{{Line: 2, Resort: "H1", Room: "0201", Status: "IP", FOStatus: "OCC", RoomType: "KGB"}, {Line: 3, Resort: "H1", Room: "0202", Status: "OO", FOStatus: "VAC", RoomType: "KGB"}}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("got %+v", got)
	}
}

func TestParseRoomStatusRefused(t *testing.T) {
	cases := map[string]string{
		"column ROOM_STATUS missing":  strings.Replace(rsHeader, "ROOM_STATUS\t", "X\t", 1) + rsLine("0201", "H1", "OCC", "ALL", "IP"),
		"also on line 2":              rsHeader + rsLine("0201", "H1", "OCC", "ALL", "IP") + rsLine("0201", "H1", "OCC", "ALL", "DI"),
		"ROOM is empty":               rsHeader + rsLine("", "H1", "OCC", "ALL", "IP"),
		"one hotel per report":        rsHeader + rsLine("0201", "H1", "OCC", "ALL", "IP") + rsLine("0202", "H2", "OCC", "ALL", "IP"),
		"no room in the report's ALL": rsHeader + rsLine("0201", "H1", "OCC", "BLOCKED", "IP"),
		"empty report":                "",
	}
	for want, txt := range cases {
		if _, err := ParseRoomStatus(strings.NewReader(txt)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}

// TestRoomStatusSample reads the hotel's sample report when it is on this machine (Newsamples/
// is not in git). Only counts are checked.
func TestRoomStatusSample(t *testing.T) {
	path := filepath.Join("..", "..", "..", "Newsamples", "Reports", "Room_Status.txt")
	if _, err := os.Stat(path); err != nil {
		t.Skip("Room_Status.txt not here")
	}
	lines, err := ReadRoomStatus(path)
	if err != nil {
		t.Fatal(err)
	}
	count := map[string]int{}
	for _, l := range lines {
		count[l.Status]++
	}
	if len(lines) != 356 || count["OO"] != 10 || count["OS"] != 1 || count["IP"] != 239 || lines[0].Resort != "H7133" {
		t.Errorf("%d rooms, %v, resort %s", len(lines), count, lines[0].Resort)
	}
}
