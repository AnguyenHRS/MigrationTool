package monitor

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/v5avail"
)

// availReport is the masked report: KGB 5/-2, TWB 3/0, KGA 2/4 on 2026-11-30 and 2026-12-01.
func availReport(t *testing.T) *v5avail.Report {
	t.Helper()
	r, err := v5avail.Load("../v5avail/testdata/detail_avail.txt")
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func roomTypes(t *testing.T, collection string) *mapping.File {
	t.Helper()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "RoomTypesMapping.json"), []byte(`{"defaultValue":"","migrateAsIs":false,"collection":`+collection+`}`), 0o644)
	set, err := mapping.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return set.File("RoomTypesMapping")
}

func readAll(bd string) []store.AvailabilityRange {
	return []store.AvailabilityRange{{From: "2026-11-01", To: "2026-12-31", ReadAt: "2026-11-08T10:00:00Z", BusinessDate: bd}}
}

func cloudRows(rows ...string) []store.CloudAvailability {
	var out []store.CloudAvailability
	for _, r := range rows { // "night type n"
		f := strings.Fields(r)
		n, _ := strconv.Atoi(f[2])
		out = append(out, store.CloudAvailability{Night: f[0], RoomType: f[1], Available: n})
	}
	return out
}

func diffs(r AvailabilityResult) string {
	var s []string
	for _, d := range r.Differences {
		s = append(s, d.Night+" "+d.RoomType+" "+d.V5Types+" "+strconv.Itoa(d.V5)+"→"+strconv.Itoa(d.OC)+" "+strconv.Itoa(d.Diff))
	}
	return strings.Join(s, "; ")
}

// TestAvailabilityMappingSum: V5 types mapped to one cloud type are summed per night and
// compared with OPERA Cloud's AvailableRooms; a V5 type that is a cloud type by the same code
// (read back) is its own column; the difference is OPERA Cloud minus V5, per type and night.
func TestAvailabilityMappingSum(t *testing.T) {
	r := CompareAvailability(AvailabilityInput{
		Report:    availReport(t),
		RoomTypes: roomTypes(t, `{"KING":["KGB","KGA"]}`),
		Ranges:    readAll("2026-11-30"),
		Cloud: cloudRows("2026-11-30 KING 7", "2026-12-01 KING 2", // 5+2, -2+4: same
			"2026-11-30 TWB 3", "2026-12-01 TWB 1"), // TWB 0 in V5 on 12-01
	})
	if len(r.RoomTypes) != 2 || r.RoomTypes[0].Code != "KING" || strings.Join(r.RoomTypes[0].V5Types, "+") != "KGB+KGA" || r.RoomTypes[1].Code != "TWB" {
		t.Fatalf("columns %+v", r.RoomTypes)
	}
	if got := diffs(r); got != "2026-12-01 TWB TWB 0→1 1" {
		t.Errorf("differences %s", got)
	}
	s := r.Summary
	if s.Nights != 2 || s.Cells != 4 || s.Same != 3 || s.Differ != 1 || s.Difference != 1 || s.NotRead != 0 || s.Unmapped != 0 || !r.NeedsAttention() {
		t.Errorf("summary %+v", s)
	}
	if r.RoomTypes[1].NightsDiffer != 1 || r.RoomTypes[1].Net != 1 || r.Nights[1].Cells[0].V5 != 2 || *r.Nights[1].Cells[0].OC != 2 {
		t.Errorf("columns %+v nights %+v", r.RoomTypes, r.Nights)
	}
}

// TestAvailabilityOverbooking: V5's negative figure (overbooked) is kept and compared signed
// with AvailableRooms, which counts overbooking too: equal is a match, and an OPERA Cloud that
// still sells rooms where V5 is overbooked is a difference.
func TestAvailabilityOverbooking(t *testing.T) {
	for _, tt := range []struct {
		name, oc, want string
	}{
		{"same overbooking", "-2", ""},
		{"OPERA Cloud sells 2 more", "0", "2026-12-01 KGB KGB -2→0 2"},
		{"OPERA Cloud more overbooked", "-5", "2026-12-01 KGB KGB -2→-5 -3"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := CompareAvailability(AvailabilityInput{
				Report: availReport(t), From: "2026-12-01", To: "2026-12-01",
				RoomTypes: roomTypes(t, `{"KGB":["KGB"],"TWB":["TWB"],"KGA":["KGA"]}`),
				Ranges:    readAll("2026-11-30"),
				Cloud:     cloudRows("2026-12-01 KGB "+tt.oc, "2026-12-01 TWB 0", "2026-12-01 KGA 4"),
			})
			if got := diffs(r); got != tt.want {
				t.Errorf("differences %q, want %q", got, tt.want)
			}
		})
	}
}

// TestAvailabilityPastNights: nights before the business date are left out. The business date
// is the last Refresh's; without one, today's. --from/--to limit the nights further.
func TestAvailabilityPastNights(t *testing.T) {
	in := AvailabilityInput{Report: availReport(t), Today: "2026-11-01"}
	r := CompareAvailability(in)
	if r.From != "2026-11-30" || r.To != "2026-12-01" || r.DateSource != "today" || r.Summary.PastNights != 0 {
		t.Errorf("today: %s..%s %s %+v", r.From, r.To, r.DateSource, r.Summary)
	}
	in.Ranges = []store.AvailabilityRange{{From: "2026-11-30", To: "2026-11-30", BusinessDate: "2026-11-15"},
		{From: "2026-12-01", To: "2026-12-01", BusinessDate: "2026-12-01"}}
	r = CompareAvailability(in)
	if r.From != "2026-12-01" || r.BusinessDate != "2026-12-01" || r.DateSource != "cloud" || r.Summary.PastNights != 1 || r.Summary.Nights != 1 {
		t.Errorf("cloud date: %s..%s %s %+v", r.From, r.To, r.BusinessDate, r.Summary)
	}
	in.Ranges, in.To = nil, "2026-11-30"
	r = CompareAvailability(in)
	if r.From != "2026-11-30" || r.To != "2026-11-30" || r.Summary.OutsideRange != 1 {
		t.Errorf("--to: %s..%s %+v", r.From, r.To, r.Summary)
	}
}

// TestAvailabilityUnmappedAndNotRead: a V5 type with no cloud type is listed with its room
// nights (never dropped silently); nights no Refresh read are not compared but counted; a
// cloud type no V5 type maps to is its own column, compared with 0.
func TestAvailabilityUnmappedAndNotRead(t *testing.T) {
	in := AvailabilityInput{Report: availReport(t), RoomTypes: roomTypes(t, `{"KING":["KGB"]}`), Today: "2026-11-01"}
	r := CompareAvailability(in)
	if r.Summary.Unmapped != 2 || r.Unmapped[0].V5Type != "TWB" || r.Unmapped[0].RoomNights != 3 || r.Unmapped[1].V5Type != "KGA" || r.Unmapped[1].RoomNights != 6 {
		t.Errorf("unmapped %+v", r.Unmapped)
	}
	if r.Summary.NotRead != 2 || r.Summary.Differ != 0 || r.Nights[0].Cells[0].OC != nil || !r.NeedsAttention() {
		t.Errorf("not read %+v %+v", r.Summary, r.Nights)
	}

	// The catalogue knows TWB: same-code rule. KGA stays unmapped. PM only in OPERA Cloud.
	in.InCloud = func(c string) bool { return c == "TWB" }
	in.Ranges = readAll("2026-11-30")
	in.Cloud = cloudRows("2026-11-30 KING 5", "2026-12-01 KING -2", "2026-11-30 TWB 3", "2026-12-01 TWB 0", "2026-11-30 PM 0", "2026-12-01 PM 1")
	r = CompareAvailability(in)
	if r.Summary.Unmapped != 1 || len(r.RoomTypes) != 3 || !r.RoomTypes[2].OnlyInCloud || r.RoomTypes[2].Code != "PM" {
		t.Fatalf("columns %+v unmapped %+v", r.RoomTypes, r.Unmapped)
	}
	if got := diffs(r); got != "2026-12-01 PM  0→1 1" {
		t.Errorf("differences %q", got)
	}
}
