package utility

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/csvin"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
)

func oooRows(t *testing.T, lines ...string) []csvin.Row {
	t.Helper()
	csv := strings.Join(OutOfOrderColumns, ",") + "\n" + strings.Join(lines, "\n") + "\n"
	rs, err := csvin.Read(strings.NewReader(csv), OutOfOrderColumns)
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

// reasonsFile is an OutOfOrderReasonsMapping with RR -> RN.
func reasonsFile(t *testing.T) *mapping.File {
	t.Helper()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "OutOfOrderReasonsMapping.json"), []byte(`{"defaultValue":"DEFAULT","migrateAsIs":false,"collection":{"RN":["RR"]}}`), 0o644)
	set, err := mapping.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return set.File(mapping.OutOfOrderReasonFile)
}

func oooInput(t *testing.T) OOOInput {
	return OOOInput{
		Reasons:      reasonsFile(t),
		CloudRooms:   map[string]bool{"0101": true, "0102": true, "0103": true, "0104": true, "0105": true},
		CloudReasons: map[string]bool{"RN": true, "OOO": true, "OT": true},
		BusinessDate: "2025-11-20",
	}
}

// TestOutOfOrderSample: the V5 sample parses (36 rooms, all RR, OO, return DI); RR resolves to RN
// through the mapping and is an error without it; the sample's rooms make two calls (one per
// remark) when the cloud has them.
func TestOutOfOrderSample(t *testing.T) {
	rs, err := csvin.Load(filepath.Join("..", "..", "..", "Newsamples", "Utilities", "OO_OS.csv"), OutOfOrderColumns)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 36 {
		t.Fatalf("%d rows", len(rs))
	}
	in := oooInput(t)
	in.CloudRooms = map[string]bool{}
	for _, r := range rs {
		in.CloudRooms[r.Get("ROOM")] = true
	}
	got, err := CheckOutOfOrder(rs, in)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range got {
		if r.Status != Ready || r.Reason != "RN" || r.Kind != "OO" || r.ReturnStatus != "Dirty" {
			t.Fatalf("row %+v", r)
		}
	}
	calls := PlanOutOfOrder(got)
	if len(calls) != 2 || len(calls[0].Rooms)+len(calls[1].Rooms) != 36 {
		t.Errorf("calls %+v", calls)
	}
	in.Reasons = nil // no mapping file: RR is not a cloud reason
	got, _ = CheckOutOfOrder(rs, in)
	if got[0].Status != Error || got[0].Code != "RR" || !strings.Contains(got[0].Problem, "not in OPERA Cloud and not in OutOfOrderReasonsMapping.json") {
		t.Errorf("unmapped reason %+v", got[0])
	}
}

func TestCheckOutOfOrder(t *testing.T) {
	in := oooInput(t)
	in.Ranges = []ohip.OutOfOrderRange{
		{Room: "0103", Kind: "OO", Reason: "RN", Start: "2025-12-01", End: "2025-12-31"},
		{Room: "0104", Kind: "OS", Reason: "OT", Start: "2025-12-10", End: "2025-12-12"},
	}
	in.Earlier = func(key, kind string) bool { return key == "0105|2026-01-05" && kind == "OO" }
	long := strings.Repeat("x", 2001)
	rows := oooRows(t,
		`H,0101,RR,2025-12-01,2025-12-03,OO,DI,Leak,`,       // Ready
		`H,0102,RR,2025-11-10,2025-11-25,OS,CL,,`,           // start moved to the business date
		`H,0103,RR,2025-12-05,2025-12-07,OO,DI,,`,           // covered: Done
		`H,0104,RR,2025-12-11,2025-12-14,OO,DI,,`,           // overlaps an OS range: Error
		`H,0105,RR,2026-01-05,2026-01-06,OO,DI,,`,           // earlier run: Done
		`H,0101,RR,2025-12-01,2025-12-09,OO,DI,,`,           // same room and begin date: Error
		`H,0101,RR,2025-11-01,2025-11-05,OO,DI,,`,           // ended: Ignore
		`H,0102,RR,2026-02-01,2026-02-02,OO,DI,,2026-01-30`, // completed: Ignore
		`H,0101,ZZ,2026-03-01,2026-03-02,OO,DI,,`,           // unmapped reason
		`H,9999,RR,2026-03-01,2026-03-02,OO,DI,,`,           // unknown room
		`H,0101,RR,2026-03-05,2026-03-01,OO,DI,,`,           // end before start
		`H,0101,RR,2026-03-10,2026-03-11,XX,DI,,`,           // bad status
		`H,0101,RR,2026-03-10,2026-03-11,OO,ZZ,,`,           // bad return status
		`H,0101,RR,18-MAR-26,19-MAR-26,OO,IP,`+long+`,`,     // Oracle dates; remarks cut
		`H,0101,,2026-04-01,2026-04-02,OO,DI,,`,             // empty reason
	)
	got, err := CheckOutOfOrder(rows, in)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct{ status, start, problem string }{
		{Ready, "2025-12-01", ""},
		{Ready, "2025-11-20", "starts on the business date 2025-11-20 (V5 2025-11-10)"},
		{Done, "2025-12-05", "already has OO RN 2025-12-01..2025-12-31"},
		{Error, "2025-12-11", "already OS OT 2025-12-10..2025-12-12"},
		{Done, "2026-01-05", "earlier run"},
		{Error, "2025-12-01", "also on line 2"},
		{Ignore, "2025-11-01", "ended before the business date"},
		{Ignore, "2026-02-01", "completed in V5 on 2026-01-30"},
		{Error, "2026-03-01", `reason "ZZ" is not in OPERA Cloud`},
		{Error, "2026-03-01", `room "9999" is not in OPERA Cloud`},
		{Error, "2026-03-05", "END_DATE 2026-03-01 is before BEGIN_DATE 2026-03-05"},
		{Error, "2026-03-10", `ROOM_STATUS "XX" is not OO or OS`},
		{Error, "2026-03-10", `RETURN_STATUS "ZZ" is not one of`},
		{Ready, "2026-03-18", "remarks cut to 2000 characters (V5 2001)"},
		{Error, "2026-04-01", "REASON_CODE is empty"},
	}
	for i, w := range want {
		r := got[i]
		if r.Status != w.status || r.Start != w.start || !strings.Contains(r.Problem, w.problem) {
			t.Errorf("line %d: %+v, want %+v", r.Line, r, w)
		}
	}
	if got[1].Kind != "OS" || got[1].ReturnStatus != "Clean" || got[1].Severity != "warning" || got[13].End != "2026-03-19" || len([]rune(got[13].Remarks)) != 2000 {
		t.Errorf("details %+v / %+v", got[1], got[13])
	}
	calls := PlanOutOfOrder(got)
	if len(calls) != 3 || calls[0].Kind != "OO" || fmt.Sprint(calls[0].Rooms) != "[0101]" || calls[0].Remarks != "Leak" {
		t.Errorf("plan %+v", calls)
	}
	if s, e, ok := SpanOf(got); !ok || s != "2025-11-20" || e != "2026-03-19" {
		t.Errorf("span %s..%s %v", s, e, ok)
	}
	if _, err := CheckOutOfOrder(oooRows(t, `A,0101,RR,2025-12-01,2025-12-02,OO,DI,,`, `B,0102,RR,2025-12-01,2025-12-02,OO,DI,,`), in); err == nil {
		t.Error("two resorts accepted")
	}
}

// fakeOOO is an OPERA Cloud that stores the posted ranges; refuse fails the POST, lose makes the
// POST succeed while its answer is lost, drop accepts the POST and stores nothing.
type fakeOOO struct {
	ranges []ohip.OutOfOrderRange
	posts  []string
	refuse error
	lose   bool
	drop   bool
}

func (f *fakeOOO) OutOfOrderRanges(_ context.Context, kind, start, end string) ([]ohip.OutOfOrderRange, error) {
	var out []ohip.OutOfOrderRange
	for _, r := range f.ranges {
		if r.Kind == kind && r.End >= start && r.Start <= end {
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *fakeOOO) SetOutOfOrder(_ context.Context, kind string, body []byte) error {
	f.posts = append(f.posts, kind)
	if f.refuse != nil {
		return f.refuse
	}
	if f.drop {
		return nil
	}
	var b struct {
		Criteria struct {
			RoomRangeList struct {
				RoomIDs        []string
				RoomOutOfOrder struct{ ReasonCode, ReturnStatus, Start, End string }
			}
		}
	}
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	o := b.Criteria.RoomRangeList.RoomOutOfOrder
	for _, room := range b.Criteria.RoomRangeList.RoomIDs {
		f.ranges = append(f.ranges, ohip.OutOfOrderRange{Room: room, Kind: kind, Reason: o.ReasonCode, Start: o.Start, End: o.End, ReturnStatus: o.ReturnStatus})
	}
	if f.lose {
		return errors.New("postOutOfOrderRooms: timeout") // not definite: the call may have gone through
	}
	return nil
}

// TestPostOutOfOrder: a call per group, read back and done; a re-run sends nothing; a range
// missing when read back fails; a refused call fails its lines and a later run tries again; a
// lost answer leaves the jobs inflight and the next run finds the range (no second POST).
func TestPostOutOfOrder(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	cloud := &fakeOOO{}
	lines := []string{`H,0101,RR,2025-12-01,2025-12-03,OO,DI,,`, `H,0102,RR,2025-12-01,2025-12-03,OO,DI,,`, `H,0103,RR,2025-12-05,2025-12-06,OS,CL,,`}
	run := func() ([]OOORow, Summary) {
		in := oooInput(t)
		in.Earlier = func(key, kind string) bool {
			j, ok, _ := st.Get(ctx, store.EntityOutOfOrder, key, kind)
			return ok && j.Status == store.Done
		}
		in.Ranges, _ = cloud.OutOfOrderRanges(ctx, "OO", "2025-01-01", "2027-01-01")
		os, _ := cloud.OutOfOrderRanges(ctx, "OS", "2025-01-01", "2027-01-01")
		in.Ranges = append(in.Ranges, os...)
		rows, err := CheckOutOfOrder(oooRows(t, lines...), in)
		if err != nil {
			t.Fatal(err)
		}
		sum, err := PostOutOfOrder(ctx, cloud, st, "OO_OS.csv", "h1", rows)
		if err != nil {
			t.Fatal(err)
		}
		return rows, sum
	}
	_, sum := run()
	if fmt.Sprint(cloud.posts) != "[OO OS]" || sum != (Summary{Changed: 3}) {
		t.Fatalf("posts %v summary %+v", cloud.posts, sum)
	}
	if j, _, _ := st.Get(ctx, store.EntityOutOfOrder, "0101|2025-12-01", "OO"); j.Status != store.Done || j.DstID != "RN 2025-12-01..2025-12-03" {
		t.Errorf("job %+v", j)
	}
	cloud.posts = nil
	if _, sum = run(); len(cloud.posts) != 0 || sum != (Summary{Done: 3}) {
		t.Errorf("re-run posts %v summary %+v", cloud.posts, sum)
	}

	// Accepted but not stored: failed when read back.
	lines = []string{`H,0104,RR,2025-12-10,2025-12-11,OO,DI,,`}
	cloud.drop, cloud.posts = true, nil
	rows, sum := run()
	if sum != (Summary{Failed: 1}) || !strings.Contains(rows[0].Problem, "read back: no OO RN 2025-12-10..2025-12-11 on room 0104") {
		t.Errorf("dropped: %+v %+v", sum, rows[0])
	}
	// Refused: failed with the reason; the next run tries again and succeeds.
	cloud.drop, cloud.refuse = false, &ohip.HTTPError{Op: "postOutOfOrderRooms", Status: 400, Detail: "room busy"}
	if rows, sum = run(); sum != (Summary{Failed: 1}) || !strings.Contains(rows[0].Problem, "room busy") {
		t.Errorf("refused: %+v %+v", sum, rows[0])
	}
	cloud.refuse, cloud.posts = nil, nil
	if _, sum = run(); sum != (Summary{Changed: 1}) || len(cloud.posts) != 1 {
		t.Errorf("after refusal: %+v posts %v", sum, cloud.posts)
	}

	// Lost answer: the job stays inflight; the next check finds the range and posts nothing.
	lines = []string{`H,0105,RR,2025-12-20,2025-12-21,OO,DI,,`}
	cloud.lose, cloud.posts = true, nil
	if rows, sum = run(); sum != (Summary{Failed: 1}) || !strings.Contains(rows[0].Problem, "answer lost") {
		t.Errorf("lost: %+v %+v", sum, rows[0])
	}
	if j, _, _ := st.Get(ctx, store.EntityOutOfOrder, "0105|2025-12-20", "OO"); j.Status != store.Inflight {
		t.Errorf("lost job %+v", j)
	}
	cloud.lose, cloud.posts = false, nil
	if _, sum = run(); len(cloud.posts) != 0 || sum != (Summary{Done: 1}) {
		t.Errorf("after lost answer: posts %v summary %+v", cloud.posts, sum)
	}
	if j, _, _ := st.Get(ctx, store.EntityOutOfOrder, "0105|2025-12-20", "OO"); j.Status != store.Done {
		t.Errorf("lost job not closed: %+v", j)
	}
}
