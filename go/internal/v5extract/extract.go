// Package v5extract reads the V5 future reservations extract (phase 20f): an .xlsx or .csv
// report with one line per reservation. Only the stay columns are kept; the guest columns
// (names, company, agent, group, payment method) are never loaded, so no guest data reaches
// the tracking files.
package v5extract

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"
)

// Reservation is one line of the extract.
type Reservation struct {
	Line           int    `json:"line"` // line in the file (sheet row for .xlsx)
	Resort         string `json:"resort,omitempty"`
	ID             string `json:"id"`                     // RESV_NAME_ID (not the PMSID: that is CONFIRMATION_NO, decisions.md 2026-11-24)
	Confirmation   string `json:"confirmation,omitempty"` // CONFIRMATION_NO = the OXI reservationID (PMSID)
	Status         string `json:"status"`                 // RESV_STATUS, upper case
	Arrival        string `json:"arrival"`                // YYYY-MM-DD
	Departure      string `json:"departure"`              // YYYY-MM-DD
	RateCode       string `json:"rateCode,omitempty"`
	BlockCode      string `json:"blockCode,omitempty"`
	RoomType       string `json:"roomType,omitempty"`       // ROOM_CATEGORY_LABEL, the room type held
	BookedRoomType string `json:"bookedRoomType,omitempty"` // BOOKED_ROOM_CATEGORY_LABEL, the one charged
	Room           string `json:"room,omitempty"`           // ROOM, when assigned (shares hold the same room)
	// The in-house extract (phase 37j) also has these; counts and share flags only, no guest.
	ShareID  string `json:"shareId,omitempty"`  // SHARE_ID: the legs of one V5 share have the same
	ShareYN  string `json:"shareYn,omitempty"`  // SHARE_YN (or SHARED_YN): Y on each leg of a share
	Adults   string `json:"adults,omitempty"`   // ADULTS
	Children string `json:"children,omitempty"` // CHILDREN
}

// Columns the extract must have (by header name, any order).
var Columns = []string{"RESV_NAME_ID", "CONFIRMATION_NO", "RESV_STATUS", "ARRIVAL", "DEPARTURE",
	"RATE_CODE", "BLOCK_CODE", "ROOM_CATEGORY_LABEL", "BOOKED_ROOM_CATEGORY_LABEL"}

// optional columns read when present; every other column (the guest ones) is skipped.
var optional = []string{"RESORT", "ROOM", "SHARE_ID", "SHARE_YN", "SHARED_YN", "ADULTS", "CHILDREN"}

// bom starts the first header cell of a CSV saved by Excel as UTF-8.
const bom = "\xef\xbb\xbf"

// headerScan is how many rows of a sheet are searched for the header.
const headerScan = 10

// Load reads an extract by its extension: .xlsx (the sheet whose header holds the columns;
// the sample's first sheet is a count summary) or .csv.
func Load(path string) ([]Reservation, error) {
	var rows []Reservation
	var err error
	switch strings.ToLower(filepath.Ext(path)) {
	case ".xlsx":
		rows, err = readXLSX(path)
	case ".csv":
		var f *os.File
		if f, err = os.Open(path); err == nil {
			rows, err = ReadCSV(f)
			f.Close()
		}
	default:
		return nil, fmt.Errorf("%s: a future reservations extract is .xlsx or .csv", path)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return rows, nil
}

// ReadCSV reads the extract as CSV (header on the first line).
func ReadCSV(r io.Reader) ([]Reservation, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	header, err := cr.Read()
	if errors.Is(err, io.EOF) {
		return nil, errors.New("empty file")
	}
	if err != nil {
		return nil, err
	}
	col, err := index(header)
	if err != nil {
		return nil, err
	}
	var out []Reservation
	for line := 2; ; line++ {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		r, ok, err := build(line, rec, col, false)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, r)
		}
	}
	return check(out)
}

func readXLSX(path string) ([]Reservation, error) {
	f, err := excelize.OpenFile(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var missing error
	for _, sheet := range f.GetSheetList() {
		rows, err := f.Rows(sheet)
		if err != nil {
			return nil, err
		}
		out, found, err := readSheet(rows)
		rows.Close()
		if err != nil && found {
			return nil, fmt.Errorf("sheet %s: %w", sheet, err)
		}
		if found {
			return check(out)
		}
		if missing == nil {
			missing = err
		}
	}
	if missing == nil {
		missing = errors.New("no sheet")
	}
	return nil, fmt.Errorf("no sheet has the extract's header: %w", missing)
}

// readSheet finds the header in the first rows of a sheet, then reads the lines below it.
// Raw values are read, so a date cell comes as its serial number whatever its display format.
func readSheet(rows *excelize.Rows) ([]Reservation, bool, error) {
	var col map[string]int
	var out []Reservation
	var lastErr error
	for n := 1; rows.Next(); n++ {
		rec, err := rows.Columns(excelize.Options{RawCellValue: true})
		if err != nil {
			return nil, col != nil, err
		}
		if col == nil {
			if n > headerScan {
				return nil, false, lastErr
			}
			c, err := index(rec)
			if err != nil {
				lastErr = err
				continue
			}
			col = c
			continue
		}
		r, ok, err := build(n, rec, col, true)
		if err != nil {
			return nil, true, err
		}
		if ok {
			out = append(out, r)
		}
	}
	if col == nil {
		if lastErr == nil {
			lastErr = errors.New("empty sheet")
		}
		return nil, false, lastErr
	}
	return out, true, nil
}

// index maps the wanted columns to their position; only those are ever read.
func index(header []string) (map[string]int, error) {
	pos := map[string]int{}
	for i, h := range header {
		pos[strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(h, bom)))] = i
	}
	col := map[string]int{}
	var missing []string
	for _, c := range Columns {
		i, ok := pos[c]
		if !ok {
			missing = append(missing, c)
			continue
		}
		col[c] = i
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("missing column(s) %s", strings.Join(missing, ", "))
	}
	for _, c := range optional {
		if i, ok := pos[c]; ok {
			col[c] = i
		}
	}
	return col, nil
}

// build makes one reservation; blank lines are skipped (ok false).
func build(line int, rec []string, col map[string]int, excel bool) (Reservation, bool, error) {
	get := func(c string) string {
		i, ok := col[c]
		if !ok || i >= len(rec) {
			return ""
		}
		return strings.TrimSpace(rec[i])
	}
	id := get("RESV_NAME_ID")
	if id == "" && get("ARRIVAL") == "" {
		return Reservation{}, false, nil
	}
	r := Reservation{
		Line: line, Resort: get("RESORT"), Room: get("ROOM"), ID: number(id), Confirmation: number(get("CONFIRMATION_NO")),
		Status: strings.ToUpper(get("RESV_STATUS")), RateCode: get("RATE_CODE"), BlockCode: get("BLOCK_CODE"),
		RoomType: get("ROOM_CATEGORY_LABEL"), BookedRoomType: get("BOOKED_ROOM_CATEGORY_LABEL"),
		ShareID: number(get("SHARE_ID")), ShareYN: strings.ToUpper(firstOf(get("SHARE_YN"), get("SHARED_YN"))), Adults: number(get("ADULTS")), Children: number(get("CHILDREN")),
	}
	if r.ID == "" {
		return r, false, fmt.Errorf("line %d: RESV_NAME_ID is empty", line)
	}
	var err error
	if r.Arrival, err = Date(get("ARRIVAL"), excel); err != nil {
		return r, false, fmt.Errorf("line %d: ARRIVAL: %w", line, err)
	}
	if r.Departure, err = Date(get("DEPARTURE"), excel); err != nil {
		return r, false, fmt.Errorf("line %d: DEPARTURE: %w", line, err)
	}
	return r, true, nil
}

// firstOf is the first value that is not empty (a column known under two names: SHARE_YN is
// SHARED_YN in some exports, user 2026-11-25).
func firstOf(vs ...string) string {
	for _, v := range vs {
		if v != "" {
			return v
		}
	}
	return ""
}

// number drops the ".0" a spreadsheet may add to an ID.
func number(s string) string {
	if f, err := strconv.ParseFloat(s, 64); err == nil && f == float64(int64(f)) && strings.ContainsAny(s, ".eE") {
		return strconv.FormatInt(int64(f), 10)
	}
	return s
}

// dateLayouts are the text forms V5 reports use; day before month (the V5 reports print
// 23/09/24 for 23 September 2024).
var dateLayouts = []string{"2006-01-02", "2006-01-02 15:04:05", "2006-01-02T15:04:05", "02-Jan-06", "02-Jan-2006",
	"02/01/06", "02/01/2006", "2/1/06", "2/1/2006", "02.01.2006"}

// Date reads a date cell: an Excel serial number (xlsx raw values) or one of dateLayouts.
func Date(s string, excel bool) (string, error) {
	if s == "" {
		return "", errors.New("empty")
	}
	if excel {
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			t, err := excelize.ExcelDateToTime(f, false)
			if err != nil {
				return "", err
			}
			return t.Format("2006-01-02"), nil
		}
	}
	s = titleMonth(s) // 27-OCT-24 → 27-Oct-24
	for _, l := range dateLayouts {
		if t, err := time.Parse(l, s); err == nil {
			return t.Format("2006-01-02"), nil
		}
	}
	return "", fmt.Errorf("%q is not a date", s)
}

// titleMonth writes each run of letters with a capital first letter, as Go's month names.
func titleMonth(s string) string {
	b := []byte(strings.ToLower(s))
	for i := range b {
		if b[i] >= 'a' && b[i] <= 'z' && (i == 0 || b[i-1] < 'a' || b[i-1] > 'z') {
			b[i] -= 'a' - 'A'
		}
	}
	return string(b)
}

// check refuses an extract that holds a reservation twice (two lines, one ID).
func check(rows []Reservation) ([]Reservation, error) {
	seen := map[string]int{}
	for _, r := range rows {
		if l, ok := seen[r.ID]; ok {
			return nil, fmt.Errorf("reservation %s is on lines %d and %d", r.ID, l, r.Line)
		}
		seen[r.ID] = r.Line
	}
	if len(rows) == 0 {
		return nil, errors.New("no reservation lines")
	}
	return rows, nil
}
