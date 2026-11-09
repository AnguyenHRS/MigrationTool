package v5avail

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// RoomType is one line of the V5 Room Type report saved as delimited data (Room_type.txt,
// phase 20g2): the rooms the type holds. Pseudo room types (PSUEDO_ROOM_TYPE set, as V5 spells
// it) and meeting rooms are kept but flagged: they are not in the availability report.
type RoomType struct {
	Code   string // LABEL
	Rooms  int    // NUMBER_ROOMS
	Pseudo bool
}

// LoadRoomTypes reads Room_type.txt.
func LoadRoomTypes(path string) ([]RoomType, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("room type report: %w", err)
	}
	rts, err := ParseRoomTypes(bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("room type report %s: %w", path, err)
	}
	return rts, nil
}

// ParseRoomTypes reads the tab-separated report. Lines without a whole NUMBER_ROOMS (the report's
// LOGO and yield-category trailer) are skipped.
func ParseRoomTypes(in io.Reader) ([]RoomType, error) {
	r := csv.NewReader(in)
	r.Comma = '\t'
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	head, err := r.Read()
	if err == io.EOF {
		return nil, fmt.Errorf("empty file")
	}
	if err != nil {
		return nil, err
	}
	cols := map[string]int{}
	for i, h := range head {
		cols[strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(h, "\ufeff")))] = i
	}
	for _, c := range []string{"LABEL", "NUMBER_ROOMS"} {
		if _, ok := cols[c]; !ok {
			return nil, fmt.Errorf("column %s missing: not a V5 Room Type report saved as delimited data", c)
		}
	}
	var out []RoomType
	seen := map[string]bool{}
	for line := 2; ; line++ {
		f, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", line, err)
		}
		get := func(c string) string {
			if i, ok := cols[c]; ok && i < len(f) {
				return strings.TrimSpace(f[i])
			}
			return ""
		}
		code, n := get("LABEL"), get("NUMBER_ROOMS")
		rooms, err := strconv.Atoi(n)
		if code == "" || err != nil {
			continue // trailer lines
		}
		if seen[code] {
			return nil, fmt.Errorf("line %d: room type %s listed twice", line, code)
		}
		seen[code] = true
		out = append(out, RoomType{Code: code, Rooms: rooms,
			Pseudo: get("PSUEDO_ROOM_TYPE") != "" || get("PSEUDO_ROOM_TYPE") != "" || strings.EqualFold(get("MEETINGROOM_YN"), "Y")})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no room type in the report")
	}
	return out, nil
}
