package monitor

import (
	"fmt"
	"strings"
	"testing"

	"oxi2ohip/internal/store"
	"oxi2ohip/internal/v5extract"
)

// keyExtract has n lines whose RESV_NAME_ID and CONFIRMATION_NO series overlap, as in the PDXSIN
// extract: line i has RESV_NAME_ID 1000+i and CONFIRMATION_NO 990+i, so 1000..1009 appear in
// both columns on different reservations (each line arrives on its own day).
func keyExtract(n int) []v5extract.Reservation {
	var out []v5extract.Reservation
	for i := 0; i < n; i++ {
		out = append(out, v5extract.Reservation{ID: fmt.Sprint(1000 + i), Confirmation: fmt.Sprint(990 + i),
			Status: "RESERVED", Arrival: fmt.Sprintf("2027-01-%02d", i+1), Departure: "2027-02-01", RoomType: "SK"})
	}
	return out
}

func createJobs(ids ...int) []store.Job {
	var out []store.Job
	for _, id := range ids {
		out = append(out, store.Job{Entity: store.EntityReservation, Step: store.StepCreate, SrcID: fmt.Sprint(id),
			Status: store.Done, DstID: fmt.Sprint(id + 50000)})
	}
	return out
}

func span(from, n int) []int {
	var out []int
	for i := 0; i < n; i++ {
		out = append(out, from+i)
	}
	return out
}

func TestChooseKey(t *testing.T) {
	ext := keyExtract(20)
	tests := []struct {
		name     string
		jobs     []store.Job
		rb       []store.Readback
		setting  string
		column   string
		warning  string // part of the warning; "" = none
		byName   int
		byConfir int
	}{
		{name: "nothing posted: CONFIRMATION_NO", column: KeyConfirmation},
		// 990..999 only in CONFIRMATION_NO, 1000..1003 in both: 14 against 4.
		{name: "posted by CONFIRMATION_NO", jobs: createJobs(span(990, 14)...), column: KeyConfirmation, byName: 4, byConfir: 14},
		{name: "few posted: still CONFIRMATION_NO", jobs: createJobs(990, 991, 1015), column: KeyConfirmation, byName: 1, byConfir: 2},
		// An export that breaks the rule: linked by CONFIRMATION_NO anyway, with a warning.
		{name: "posted IDs in RESV_NAME_ID warn", jobs: createJobs(span(1010, 8)...), column: KeyConfirmation,
			warning: "are in RESV_NAME_ID (8)", byName: 8},
		{name: "another hotel's extract", jobs: createJobs(span(7000, 6)...), column: KeyConfirmation, warning: "none of the 6"},
		{name: "setting forces RESV_NAME_ID", jobs: createJobs(span(1010, 8)...), setting: KeyResvNameID, column: KeyResvNameID, byName: 8},
		{name: "setting RESV_NAME_ID finds none", jobs: createJobs(span(990, 6)...), setting: KeyResvNameID, column: KeyResvNameID,
			warning: "none of the 6", byConfir: 6},
		// The read-back counts only with the line's arrival: 1000 is RESV_NAME_ID of the line
		// arriving 01-01 and CONFIRMATION_NO of the line arriving 01-11.
		{name: "read-back arrival decides an overlapping ID", column: KeyConfirmation,
			rb: []store.Readback{{DstID: "1", PMSID: "1000", Arrival: "2027-01-11"}}, byConfir: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			k := ChooseKey(ext, tt.jobs, tt.rb, tt.setting)
			if k.Column != tt.column {
				t.Errorf("column = %s, want %s (%+v)", k.Column, tt.column, k)
			}
			if k.ByResvNameID != tt.byName || k.ByConfirmation != tt.byConfir {
				t.Errorf("matches = %d/%d, want %d/%d", k.ByResvNameID, k.ByConfirmation, tt.byName, tt.byConfir)
			}
			if (tt.warning == "") != (k.Warning == "") || !strings.Contains(k.Warning, tt.warning) {
				t.Errorf("warning = %q, want %q", k.Warning, tt.warning)
			}
		})
	}
}

// A hotel whose OXI ID is CONFIRMATION_NO: tracking links on it, so the posted reservations are
// not missing and the overlapping RESV_NAME_IDs are not taken for them.
func TestTrackByConfirmation(t *testing.T) {
	ext := keyExtract(20)
	posted := span(990, 14) // the confirmations of lines 0..13
	tr := Track(Input{Extract: ext, Jobs: createJobs(posted...)})
	if tr.Key.Column != KeyConfirmation {
		t.Fatalf("key = %+v", tr.Key)
	}
	if tr.Summary.Posted != 14 || tr.Summary.ByKind[KindMissing] != 6 {
		t.Errorf("posted %d, missing %d; want 14 and 6", tr.Summary.Posted, tr.Summary.ByKind[KindMissing])
	}
	for _, r := range tr.Rows {
		if r.Kind == KindMissing && r.V5Confirmation < "1004" {
			t.Errorf("posted line reported missing: %+v", r)
		}
	}

	// The same jobs with the setting on RESV_NAME_ID: only the 4 overlapping IDs link (to the
	// wrong lines), which is what the screen showed before phase 37h.
	tr = Track(Input{Extract: ext, Jobs: createJobs(posted...), KeyColumn: KeyResvNameID})
	if tr.Key.Setting != KeyResvNameID || tr.Summary.Posted != 4 {
		t.Errorf("forced RESV_NAME_ID: key %+v, posted %d; want 4", tr.Key, tr.Summary.Posted)
	}
}

// A file whose two columns hold the same number (the HRSSG sample): nothing to tell apart, so
// CONFIRMATION_NO without a warning.
func TestChooseKeySameColumns(t *testing.T) {
	var ext []v5extract.Reservation
	for i := 0; i < 10; i++ {
		id := fmt.Sprint(5000 + i)
		ext = append(ext, v5extract.Reservation{ID: id, Confirmation: id, Arrival: "2027-01-01"})
	}
	k := ChooseKey(ext, createJobs(span(5000, 10)...), nil, KeyAuto)
	if k.Column != KeyConfirmation || k.Warning != "" || k.ByResvNameID != 10 || k.ByConfirmation != 10 {
		t.Errorf("key = %+v", k)
	}
}
