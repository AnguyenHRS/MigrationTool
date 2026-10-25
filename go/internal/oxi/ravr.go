package oxi

import (
	"bytes"
	"encoding/xml"
	"os"
	"sort"
)

// RavrNS is the namespace of a V5 restriction export (phase 14, EH samples).
const RavrNS = "ravr.fidelio.2.0"

// Ravr is the root of a V5 restriction file: one restriction event (a closing, an opening or a
// clear) for a date span, at house level or on a block. The files are change events, so they
// are replayed in label order (decisions.md 2026-10-25). Only the elements seen in the samples
// are read; a room type or class element is not known yet, so a file holding one shows it in
// File.Unknown and its closing is not posted.
type Ravr struct {
	XMLName       xml.Name `xml:"Ravr"`
	RateCriteria  string   `xml:"rateCriteria,attr,omitempty"`  // RATECODE in all samples
	RoomCriteria  string   `xml:"roomCriteria,attr,omitempty"`  // ROOMCLASS (house) / ROOMTYPE (block)
	BlockCriteria string   `xml:"blockCriteria,attr,omitempty"` // BLOCKCODE on block events

	// Label is the OXI message number from <?Label hotel|RAVR|<n>|...?>; 0 when absent.
	Label int64 `xml:"-"`

	HotelCode string    `xml:"HotelReference>hotelCode,omitempty"`
	RateCode  string    `xml:"rateCode,omitempty"` // ****allot_restr**** on block events: not a rate code
	BlockCode string    `xml:"blockCode,omitempty"`
	TimeSpan  *TimeSpan `xml:"TimeSpan"`
	// Days is 0 on CLEAR_ALL and 1-3 on S_OPEN; its meaning is not confirmed, so it is not sent.
	Days      string       `xml:"days,omitempty"`
	Monday    string       `xml:"DaysOfWeek>monday,omitempty"`
	Tuesday   string       `xml:"DaysOfWeek>tuesday,omitempty"`
	Wednesday string       `xml:"DaysOfWeek>wednesday,omitempty"`
	Thursday  string       `xml:"DaysOfWeek>thursday,omitempty"`
	Friday    string       `xml:"DaysOfWeek>friday,omitempty"`
	Saturday  string       `xml:"DaysOfWeek>saturday,omitempty"`
	Sunday    string       `xml:"DaysOfWeek>sunday,omitempty"`
	Code      string       `xml:"currentRestrictionCode,omitempty"`
	Details   []RavrDetail `xml:"RavrDetails>RavrDetail"`
}

// RavrDetail repeats the restriction code as roomAvailability (CLEAR_ALL in the samples).
type RavrDetail struct {
	RoomAvailability string `xml:"roomAvailability,attr,omitempty"`
}

// RavrFile is a parsed restriction file with its path and the paths the struct did not read.
type RavrFile struct {
	Path    string
	Ravr    *Ravr
	Unknown []string
}

// IsRestrictionFile tells from the root element alone whether a file is a RAVR export, so a
// run can pick its restriction files without decoding every reservation twice. A file that
// cannot be read is not one (its parse error is reported by the full parse).
func IsRestrictionFile(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	data, err := readAll(f)
	if err != nil {
		return false
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	root, err := rootElement(data)
	return err == nil && root.Local == "Ravr" && root.Space == RavrNS
}

// SortRavr orders restriction files for the replay: by OXI label, then by path, so the result
// does not depend on the input order.
func SortRavr(files []RavrFile) {
	sort.SliceStable(files, func(i, j int) bool {
		if files[i].Ravr.Label != files[j].Ravr.Label {
			return files[i].Ravr.Label < files[j].Ravr.Label
		}
		return files[i].Path < files[j].Path
	})
}
