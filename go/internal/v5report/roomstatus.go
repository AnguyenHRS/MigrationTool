package v5report

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
)

// The V5 Room Status report as delimited data (Room_Status.txt, phase 20e): one line per room and
// report section, tab-separated, with a header line. The section ALL lists every room once; the
// sections BLOCKED and DUE OUT list some rooms again, so only ALL is read. The report prints no
// date: it is taken as printed on the hotel's business date (user, 2026-11-08). It holds rooms
// only, no guest data.

// RoomLine is one room of the report's ALL section.
type RoomLine struct {
	Line     int    // line in the file (header = 1)
	Resort   string // RESORT
	Room     string // ROOM (the V5 room, spaces trimmed)
	Status   string // ROOM_STATUS: CL, DI, IP, PU, OO or OS
	FOStatus string // FO_STATUS: OCC or VAC
	RoomType string // ROOM_TYPE, when the report has it (the availability balance counts out of order rooms per type)
}

// roomStatusColumns are the columns the reader needs; the others are not read.
var roomStatusColumns = []string{"RESORT", "ROOM", "ROOM_STATUS", "QUERY_TYPE"}

// ReadRoomStatus reads a Room Status report file (.txt, tab-separated).
func ReadRoomStatus(path string) ([]RoomLine, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	lines, err := ParseRoomStatus(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return lines, nil
}

// ParseRoomStatus reads the report's ALL section. Lines with fewer columns than the header (the
// LOGO line and the empty end) are skipped. A room twice in ALL, an empty room, several hotels or
// no room at all stop the reader.
func ParseRoomStatus(r io.Reader) ([]RoomLine, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	if !sc.Scan() {
		if err := sc.Err(); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("empty report")
	}
	header := split(sc.Text())
	col := map[string]int{}
	for i, h := range header {
		col[strings.ToUpper(strings.TrimSpace(h))] = i
	}
	for _, c := range roomStatusColumns {
		if _, ok := col[c]; !ok {
			return nil, fmt.Errorf("not a V5 Room Status report (tab-separated): column %s missing", c)
		}
	}
	var out []RoomLine
	seen := map[string]int{}
	resorts := map[string]bool{}
	n := 1
	for sc.Scan() {
		n++
		f := split(sc.Text())
		if len(f) < len(header) {
			continue
		}
		get := func(c string) string { return strings.TrimSpace(f[col[c]]) }
		if !strings.EqualFold(get("QUERY_TYPE"), "ALL") {
			continue
		}
		l := RoomLine{Line: n, Resort: get("RESORT"), Room: get("ROOM"), Status: strings.ToUpper(get("ROOM_STATUS"))}
		if i, ok := col["FO_STATUS"]; ok {
			l.FOStatus = strings.TrimSpace(f[i])
		}
		if i, ok := col["ROOM_TYPE"]; ok {
			l.RoomType = strings.TrimSpace(f[i])
		}
		if l.Room == "" {
			return nil, fmt.Errorf("line %d: ROOM is empty", n)
		}
		if first, dup := seen[l.Room]; dup {
			return nil, fmt.Errorf("line %d: room %s is also on line %d", n, l.Room, first)
		}
		seen[l.Room] = n
		if l.Resort != "" {
			resorts[l.Resort] = true
		}
		out = append(out, l)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(resorts) > 1 {
		var rs []string
		for r := range resorts {
			rs = append(rs, r)
		}
		sort.Strings(rs)
		return nil, fmt.Errorf("RESORT: one hotel per report, found %s", strings.Join(rs, ", "))
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no room in the report's ALL section")
	}
	return out, nil
}

// split cuts a line at the tabs (a CR left by Windows line ends is dropped).
func split(s string) []string {
	return strings.Split(strings.TrimRight(s, "\r"), "\t")
}
