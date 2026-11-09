package v5avail

import (
	"errors"
	"os"
	"strings"
	"testing"
)

// TestParseReport: Total lines, the Total Available block and LOGO are skipped, negatives
// kept, dates day first, room types in report order.
func TestParseReport(t *testing.T) {
	r, err := Load("testdata/detail_avail.txt")
	if err != nil {
		t.Fatal(err)
	}
	want := []Night{
		{"2026-11-30", "KGB", 5}, {"2026-11-30", "TWB", 3}, {"2026-11-30", "KGA", 2},
		{"2026-12-01", "KGB", -2}, {"2026-12-01", "TWB", 0}, {"2026-12-01", "KGA", 4},
	}
	if len(r.Nights) != len(want) {
		t.Fatalf("nights %+v", r.Nights)
	}
	for i := range want {
		if r.Nights[i] != want[i] {
			t.Errorf("night %d = %+v, want %+v", i, r.Nights[i], want[i])
		}
	}
	if strings.Join(r.RoomTypes, ",") != "KGB,TWB,KGA" || r.First != "2026-11-30" || r.Last != "2026-12-01" {
		t.Errorf("types %v first %s last %s", r.RoomTypes, r.First, r.Last)
	}
}

// TestParseRefused: a file that is not the report, or has a bad line, is refused with the line.
func TestParseRefused(t *testing.T) {
	head := "SORT_ORDER\tBUSINESS_DATE\tNO_DEFINITE_ROOMS\tMARKET_CODE\tROOM_CATEGORY\tNO_OF_ROOMS1\n"
	for name, in := range map[string]string{
		"empty":      "",
		"no columns": "RESORT\tROOM\n1\t2\n",
		"bad date":   head + "1\t2026-11-30\t1\tKGB\t1\t5\n",
		"bad rooms":  head + "1\t30-11-26\t1\tKGB\t1\tfive\n",
		"no type":    head + "1\t30-11-26\t1\t\t1\t5\n",
		"twice":      head + "1\t30-11-26\t1\tKGB\t1\t5\n1\t30-11-26\t1\tKGB\t1\t6\n",
		"only total": head + "1\t30-11-26\t1\tTotal\tTotal Available\t5\n",
	} {
		if _, err := Parse(strings.NewReader(in)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := Parse(strings.NewReader(head + "1\t30-11-26\t1\tKGB\t1\tfive\n")); err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Errorf("error without the line: %v", err)
	}
}

// TestSampleReport reads the user's sample report when it is there (it is not committed).
func TestSampleReport(t *testing.T) {
	const path = "../../../Newsamples/Reports/detail_avail8377829.txt"
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		t.Skip("sample report not present")
	}
	r, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.RoomTypes) != 11 || len(r.Nights) != 2589*11 || r.First != "2023-08-30" {
		t.Errorf("types %v nights %d first %s last %s", r.RoomTypes, len(r.Nights), r.First, r.Last)
	}
	found := false
	for _, n := range r.Nights {
		if n.Date == "2023-09-01" && n.RoomType == "KGB" {
			found = n.Rooms == -8
		}
	}
	if !found {
		t.Error("KGB on 2023-09-01 is not -8")
	}
}

// TestReadRoomTypes: rooms per V5 room type; pseudo types and meeting rooms flagged; the trailer skipped.
func TestReadRoomTypes(t *testing.T) {
	rts, err := LoadRoomTypes("testdata/Room_type.txt")
	if err != nil {
		t.Fatal(err)
	}
	want := []RoomType{{"KGB", 5, false}, {"TWB", 3, false}, {"KGA", 4, false}, {"CATERING", 32, true}, {"PM", 101, true}}
	if len(rts) != len(want) {
		t.Fatalf("got %+v", rts)
	}
	for i := range want {
		if rts[i] != want[i] {
			t.Errorf("%d = %+v, want %+v", i, rts[i], want[i])
		}
	}
	for name, in := range map[string]string{"empty": "", "no rooms column": "LABEL\tX\nKGB\t1\n", "twice": "LABEL\tNUMBER_ROOMS\nKGB\t1\nKGB\t2\n"} {
		if _, err := ParseRoomTypes(strings.NewReader(in)); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, err := os.Stat("../../../Newsamples/Reports/Room_type.txt"); err == nil {
		rts, err := LoadRoomTypes("../../../Newsamples/Reports/Room_type.txt")
		real := 0
		for _, rt := range rts {
			if !rt.Pseudo {
				real += rt.Rooms
			}
		}
		if err != nil || real != 356 {
			t.Errorf("sample: %d rooms %v", real, err)
		}
	}
}
