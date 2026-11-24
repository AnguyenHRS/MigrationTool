package monitor

import (
	"os"
	"path/filepath"
	"testing"

	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/v5extract"
)

func done(src, dst string) store.Job {
	return store.Job{Entity: store.EntityReservation, SrcID: src, Step: store.StepCreate, Status: store.Done, DstID: dst}
}

func rb(dst, pms, arr, dep, room, charged, rate, block, status string, shared int) store.Readback {
	return store.Readback{DstID: dst, Confirmation: "C" + dst, PMSID: pms, Arrival: arr, Departure: dep, RoomType: room,
		RoomTypeCharged: charged, RateCode: rate, BlockCode: block, Status: status, Shared: shared}
}

// fixture is the masked extract (../v5extract/testdata) with a job store and a read-back that
// give every category once or more.
func fixture(t *testing.T) Input {
	t.Helper()
	ext, err := v5extract.Load("../v5extract/testdata/futures.csv")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "RoomTypesMapping.json"), []byte(`{"defaultValue":"","migrateAsIs":false,"collection":{"DXKB":["BSX"]}}`), 0o644)
	os.WriteFile(filepath.Join(dir, "RatePlanMapping.json"), []byte(`{"defaultValue":"","migrateAsIs":false,"collection":{}}`), 0o644)
	set, err := mapping.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	// The fixture's jobs are posted by RESV_NAME_ID: the hotel's Match by setting (phase 37h).
	return Input{
		KeyColumn: KeyResvNameID,
		Extract:   ext, RoomTypes: set.File("RoomTypesMapping"), Rates: set.File("RatePlanMapping"),
		Jobs: []store.Job{
			done("7900001", "5001"),
			{Entity: store.EntityReservation, SrcID: "7900002", Step: store.StepCreate, Status: store.Failed, LastError: "OPERA Cloud: rate code not open on arrival\nmore"},
			done("7900004", "5004"), done("7900005", "5005"), done("7900006", "5006"),
			done("7900007", "5007"), done("7900008", "5008"),
			{Entity: store.EntityReservation, SrcID: "7900007", Step: store.StepCombineShare, Status: store.Failed, LastError: "departure dates differ"},
			done("7900009", "5009"), done("7900010", "5010"), done("7900011", "5011"), done("7900012", "5012"),
			done("7900020", "5020"), // posted earlier, no longer in the extract
			{Entity: store.EntityProfile, SrcID: "7900001", Step: store.StepCreate, Status: store.Done, DstID: "77"},
		},
		Readback: []store.Readback{
			rb("5001", "7900001", "2024-09-26", "2024-09-29", "SK", "SK", "BAR", "", "Reserved", 0),
			rb("5004", "7900004", "2024-09-28", "2024-10-03", "DK", "SK", "BAR", "", "Reserved", 0),
			rb("5005", "7900005", "2024-10-05", "2024-10-07", "BK", "BK", "BAR", "", "Reserved", 0),
			rb("5006", "7900006", "2024-10-12", "2024-10-13", "ST", "ST", "BAR", "", "Reserved", 0),
			rb("5007", "7900007", "2024-10-14", "2024-10-16", "ST", "ST", "BAR", "", "Reserved", 0),
			rb("5008", "", "2024-10-14", "2024-10-16", "ST", "ST", "SHARE", "", "Reserved", 0), // found by its cloud ID
			rb("5010", "7900010", "2024-11-02", "2024-11-05", "SK", "SK", "BAR", "", "Reserved", 0),
			rb("5011", "7900011", "2024-10-20", "2024-10-22", "DK", "DK", "GRP", "", "Reserved", 0),
			rb("5012", "7900012", "2024-11-06", "2024-11-08", "DXKB", "SK", "BAR", "", "Reserved", 0),
			rb("9901", "", "2024-10-20", "2024-10-22", "DK", "DK", "BAR", "", "Reserved", 0), // made in OPERA Cloud
			rb("5020", "7900020", "2024-10-25", "2024-10-27", "SK", "SK", "BAR", "", "Reserved", 0),
			rb("9903", "", "2024-09-01", "2024-09-30", "SK", "SK", "BAR", "", "InHouse", 0),   // began before the extract
			rb("9904", "", "2024-10-01", "2024-10-02", "SK", "SK", "BAR", "", "Cancelled", 0), // holds no room
		},
		Ranges: []store.ReadbackRange{{From: "2024-09-01", To: "2024-12-31", ReadAt: "2026-11-08T10:45:00Z", Count: 13}},
	}
}

func TestTrackCategories(t *testing.T) {
	tr := Track(fixture(t))
	s := tr.Summary
	if s.InExtract != 11 || s.CancelledInV5 != 1 || s.Posted != 9 || s.NotReadBack != 1 || s.ReadBackOK != 3 || s.NeedAttention != 10 {
		t.Errorf("summary %+v", s)
	}
	want := map[string]int{KindMissing: 2, KindDiffers: 4, KindShare: 1, KindExtra: 1, KindCancelled: 2}
	for k, n := range want {
		if s.ByKind[k] != n {
			t.Errorf("%s: %d, want %d", k, s.ByKind[k], n)
		}
	}
	byID := map[string]Row{}
	for _, r := range tr.Rows {
		byID[r.V5ID+"/"+r.OCID] = r
	}
	cases := []struct {
		key, kind, issue, link, roomType string
	}{
		{"7900002/", KindMissing, "OPERA Cloud: rate code not open on arrival", LinkPost, "DK"},
		{"7900003/", KindMissing, "not in any posted export", LinkCheck, "DK"},
		{"7900004/5004", KindDiffers, "room type differs", LinkMap, "SK → DK"},
		{"7900005/5005", KindDiffers, "departure differs", LinkCheck, "BK"},
		{"7900006/5006", KindDiffers, "status differs", LinkReview, "ST"},
		{"7900007/5007", KindShare, "share not joined: departure dates differ", LinkReview, "ST"},
		{"7900010/5010", KindCancelled, "cancelled in V5, still Reserved in OPERA Cloud", LinkReview, "SK"},
		{"7900011/5011", KindDiffers, "block differs", LinkCheck, "DK"},
		{"/9901", KindExtra, "not in the V5 extract (made in OPERA Cloud, e.g. during testing)", LinkCloud, "DK"},
		{"7900020/5020", KindCancelled, "posted by the tool, no longer in the V5 extract (cancelled in V5?)", LinkReview, "SK"},
	}
	for _, c := range cases {
		r, ok := byID[c.key]
		if !ok {
			t.Errorf("%s: no row", c.key)
			continue
		}
		if r.Kind != c.kind || r.Issue != c.issue || r.Link != c.link || r.RoomType != c.roomType || r.Next == "" {
			t.Errorf("%s: %s %q %s %q next %q", c.key, r.Kind, r.Issue, r.Link, r.RoomType, r.Next)
		}
	}
	if len(tr.Rows) != len(cases) {
		t.Errorf("%d rows, want %d", len(tr.Rows), len(cases))
	}
	// Soonest arrivals first.
	for i := 1; i < len(tr.Rows); i++ {
		if tr.Rows[i].Arrival < tr.Rows[i-1].Arrival {
			t.Errorf("rows not by arrival: %s before %s", tr.Rows[i-1].Arrival, tr.Rows[i].Arrival)
		}
	}
	if tr.FirstArrival != "2024-09-26" || tr.LastArrival != "2025-01-10" || len(tr.Resorts) != 1 || tr.Resorts[0] != "HRSSG" {
		t.Errorf("%s %s %v", tr.FirstArrival, tr.LastArrival, tr.Resorts)
	}
}

// A mapped room type (V5 BSX → DXKB) is what the post sent: no discrepancy. Without the
// mapping the same read-back differs; with the default value allowed, the default matches.
func TestTrackMappedCodes(t *testing.T) {
	in := fixture(t)
	if tr := Track(in); hasRow(tr, "7900012") {
		t.Error("mapped room type reported")
	}
	in.RoomTypes = nil
	if tr := Track(in); !hasRow(tr, "7900012") {
		t.Error("unmapped BSX vs DXKB not reported")
	}
	f := &mapping.File{Name: "RoomTypesMapping.json", DefaultValue: "DXKB"}
	if codeMatches(f, "BSX", "DXKB", false) || !codeMatches(f, "BSX", "DXKB", true) || !codeMatches(f, "SK", "SK", false) {
		t.Error("default value rule")
	}
	if !codeMatches(f, "", "", false) || codeMatches(f, "", "SK", true) {
		t.Error("empty codes")
	}
}

func hasRow(tr Tracking, v5 string) bool {
	for _, r := range tr.Rows {
		if r.V5ID == v5 {
			return true
		}
	}
	return false
}

// Without a Refresh nothing is judged against OPERA Cloud: every posted reservation is "not
// read back" and only the unposted ones need attention.
func TestTrackOffline(t *testing.T) {
	in := fixture(t)
	in.Readback, in.Ranges = nil, nil
	tr := Track(in)
	if tr.Summary.NotReadBack != 9 || tr.Summary.NeedAttention != 2 || tr.Summary.ByKind[KindMissing] != 2 {
		t.Errorf("%+v", tr.Summary)
	}
	// A Refresh that covered the dates but did not find a posted reservation reports it.
	in.Ranges = []store.ReadbackRange{{From: "2024-09-01", To: "2024-09-30"}}
	tr = Track(in)
	r := findRow(tr, "7900001")
	if r == nil || r.Kind != KindDiffers || r.Link != LinkCheck {
		t.Errorf("not found in OPERA Cloud: %+v", r)
	}
}

func findRow(tr Tracking, v5 string) *Row {
	for i := range tr.Rows {
		if tr.Rows[i].V5ID == v5 {
			return &tr.Rows[i]
		}
	}
	return nil
}

func TestTrackMonths(t *testing.T) {
	tr := Track(fixture(t))
	// Count: active V5 lines by arrival. Attention: rows by arrival, the OPERA Cloud-only and
	// gone-from-V5 ones too (9901, 5020 in October; 7900010, cancelled, in November).
	want := []Month{{"2024-09", 2, 1}, {"2024-10", 7, 8}, {"2024-11", 1, 1}, {"2025-01", 1, 0}}
	if len(tr.Months) != len(want) {
		t.Fatalf("months %+v", tr.Months)
	}
	for i, m := range want {
		if tr.Months[i] != m {
			t.Errorf("month %d: %+v, want %+v", i, tr.Months[i], m)
		}
	}
}

func TestTrackSince(t *testing.T) {
	in := fixture(t)
	older := append([]v5extract.Reservation{}, in.Extract...)
	older = older[1:]                                                                                                               // 7900001 is new in the newer extract
	older[0].Departure = "2024-10-05"                                                                                               // 7900002 changed departure
	older[8].Status = "RESERVED"                                                                                                    // 7900010 was not cancelled yet
	older = append(older, v5extract.Reservation{ID: "7900030", Arrival: "2024-12-01", Departure: "2024-12-02", Status: "RESERVED"}) // gone
	older = append(older, v5extract.Reservation{ID: "7900031", Arrival: "2024-09-01", Departure: "2024-09-02", Status: "RESERVED"}) // arrived
	in.Since, in.HasSince = older, true
	s := Track(in).Since
	if s == nil || len(s.New) != 1 || s.New[0].ID != "7900001" {
		t.Fatalf("new %+v", s)
	}
	if len(s.Changed) != 1 || s.Changed[0].ID != "7900002" || len(s.Changed[0].Fields) != 1 || s.Changed[0].Fields[0] != "departure" {
		t.Errorf("changed %+v", s.Changed)
	}
	if len(s.Cancelled) != 2 || s.Cancelled[0].ID != "7900010" || s.Cancelled[1].ID != "7900030" {
		t.Errorf("cancelled %+v", s.Cancelled)
	}
}

// TestTrackByHand (phase 23d): a reservation resolved by hand (create done, mark manual) counts
// in summary.byHand and its row, when it needs attention, says so; the others do not.
func TestTrackByHand(t *testing.T) {
	in := fixture(t)
	for i, j := range in.Jobs {
		if j.Step == store.StepCreate && (j.SrcID == "7900001" || j.SrcID == "7900004") && j.Entity == store.EntityReservation {
			in.Jobs[i].Mark = store.MarkManual
		}
	}
	tr := Track(in)
	if tr.Summary.ByHand != 2 {
		t.Errorf("byHand %d, want 2", tr.Summary.ByHand)
	}
	seen := false
	for _, r := range tr.Rows {
		if r.ByHand != (r.V5ID == "7900004") {
			t.Errorf("row %s byHand %v", r.V5ID, r.ByHand)
		}
		seen = seen || r.V5ID == "7900004"
	}
	if !seen {
		t.Error("the differing reservation resolved by hand has no row")
	}
}
