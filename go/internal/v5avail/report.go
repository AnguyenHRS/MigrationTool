// Package v5avail reads the V5 availability report saved as delimited data (detail_avail*.txt,
// phase 20g1): one line per night and V5 room type with the rooms still available. The room
// type is in the MARKET_CODE column (the report reuses a generic layout); ROOM_CATEGORY holds
// the V5 internal ID and is not used. Per-night "Total" lines, the "Total Available" trailer
// block and the LOGO line are skipped; negative figures (an overbooked room type) are kept.
package v5avail

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

// Night is the V5 availability of one room type on one night.
type Night struct {
	Date     string // YYYY-MM-DD
	RoomType string // V5 room type
	Rooms    int    // may be negative: overbooked
}

// Report is the whole report.
type Report struct {
	Nights    []Night
	RoomTypes []string // V5 room types in report order
	First     string   // first night (YYYY-MM-DD)
	Last      string   // last night
}

// Columns read by header name; the others (SORT_ORDER, NO_DEFINITE_ROOMS, ROOM_CATEGORY) are not needed.
const (
	colDate     = "BUSINESS_DATE"
	colRoomType = "MARKET_CODE"
	colRooms    = "NO_OF_ROOMS1"
)

// Load reads a report file.
func Load(path string) (*Report, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("availability report: %w", err)
	}
	r, err := Parse(bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("availability report %s: %w", path, err)
	}
	return r, nil
}

// Parse reads the tab-separated report.
func Parse(in io.Reader) (*Report, error) {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	cols := map[string]int{}
	rep := &Report{}
	seenType := map[string]bool{}
	seen := map[[2]string]bool{}
	line := 0
	for sc.Scan() {
		line++
		text := strings.TrimRight(sc.Text(), "\r")
		if line == 1 {
			text = strings.TrimPrefix(text, "\ufeff")
		}
		if strings.TrimSpace(text) == "" {
			continue
		}
		f := strings.Split(text, "\t")
		if len(cols) == 0 {
			for i, name := range f {
				cols[strings.ToUpper(strings.TrimSpace(name))] = i
			}
			for _, c := range []string{colDate, colRoomType, colRooms} {
				if _, ok := cols[c]; !ok {
					return nil, fmt.Errorf("column %s missing: not a V5 availability report saved as delimited data", c)
				}
			}
			continue
		}
		if strings.EqualFold(strings.TrimSpace(f[0]), "LOGO") {
			continue // the report's trailer line
		}
		get := func(c string) string {
			if i := cols[c]; i < len(f) {
				return strings.TrimSpace(f[i])
			}
			return ""
		}
		date, rt, rooms := get(colDate), get(colRoomType), get(colRooms)
		// "Total Available" in the date column: the report's grand total per room type.
		// "Total" as room type: the house total of the night. Neither is a room type's night.
		if strings.EqualFold(date, "Total Available") || strings.EqualFold(rt, "Total") {
			continue
		}
		if rt == "" {
			return nil, fmt.Errorf("line %d: no room type in %s", line, colRoomType)
		}
		d, err := parseDate(date)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", line, err)
		}
		n, err := strconv.Atoi(rooms)
		if err != nil {
			return nil, fmt.Errorf("line %d: rooms %q is not a whole number", line, rooms)
		}
		key := [2]string{d, rt}
		if seen[key] {
			return nil, fmt.Errorf("line %d: room type %s on %s listed twice", line, rt, d)
		}
		seen[key] = true
		if !seenType[rt] {
			seenType[rt] = true
			rep.RoomTypes = append(rep.RoomTypes, rt)
		}
		rep.Nights = append(rep.Nights, Night{Date: d, RoomType: rt, Rooms: n})
		if rep.First == "" || d < rep.First {
			rep.First = d
		}
		if d > rep.Last {
			rep.Last = d
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(cols) == 0 {
		return nil, fmt.Errorf("empty file")
	}
	if len(rep.Nights) == 0 {
		return nil, fmt.Errorf("no room type nights in the report")
	}
	return rep, nil
}

// parseDate reads the report's day-first date (30-08-23, as V5 prints it) as YYYY-MM-DD.
func parseDate(s string) (string, error) {
	for _, layout := range []string{"02-01-06", "02-01-2006", "02/01/06", "02/01/2006"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format(time.DateOnly), nil
		}
	}
	return "", fmt.Errorf("date %q is not day-month-year", s)
}
