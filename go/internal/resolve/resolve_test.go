package resolve

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/v5extract"
)

// fakeCloud answers the three reads and counts them.
type fakeCloud struct {
	res   map[string][]ohip.TrackedReservation // by cloud confirmation number
	block map[string][]ohip.BlockHit           // by cloud block code
	ar    map[string][]ohip.ARAccount          // by cloud AR number
	reads int
}

func (f *fakeCloud) ReservationsByConfirmation(_ context.Context, c string) ([]ohip.TrackedReservation, error) {
	f.reads++
	return f.res[c], nil
}

func (f *fakeCloud) FindBlocks(_ context.Context, code string) ([]ohip.BlockHit, error) {
	f.reads++
	return f.block[code], nil
}

func (f *fakeCloud) FindARAccounts(_ context.Context, no string) ([]ohip.ARAccount, error) {
	f.reads++
	return f.ar[no], nil
}

func newCloud() *fakeCloud {
	return &fakeCloud{
		res: map[string][]ohip.TrackedReservation{
			"C900": {{ID: "R900", Confirmation: "C900", Arrival: "2026-12-01", Departure: "2026-12-03"}},
			"C901": {{ID: "R901", Confirmation: "C901", Arrival: "2026-12-05", Departure: "2026-12-06"}},
		},
		block: map[string][]ohip.BlockHit{"HB1": {{ID: "B1", Start: "2026-06-13", End: "2026-06-15"}}},
		ar:    map[string][]ohip.ARAccount{"CLAR1": {{ID: "A1", AccountNo: "CLAR1", ProfileID: "P77"}}},
	}
}

// extract: two reservations, and confirmation 300 on two reservations.
var extract = []v5extract.Reservation{
	{Line: 2, ID: "5001", Confirmation: "100", Arrival: "2026-12-01", Departure: "2026-12-03"},
	{Line: 3, ID: "5002", Confirmation: "200", Arrival: "2026-12-05", Departure: "2026-12-07"},
	{Line: 4, ID: "5003", Confirmation: "300"},
	{Line: 5, ID: "5004", Confirmation: "300"},
}

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// failJob leaves a create job failed, as a refused create does.
func failJob(t *testing.T, st *store.Store, entity, id, file string) {
	t.Helper()
	ctx := context.Background()
	j, err := st.Enqueue(ctx, entity, id, store.StepCreate, file, "h1")
	if err == nil {
		j, err = st.Begin(ctx, j)
	}
	if err == nil {
		_, err = st.Fail(ctx, j, "HTTP 400")
	}
	if err != nil {
		t.Fatal(err)
	}
}

func doneJob(t *testing.T, st *store.Store, entity, id, step, dst, file string) {
	t.Helper()
	ctx := context.Background()
	j, err := st.Enqueue(ctx, entity, id, step, file, "h1")
	if err == nil {
		j, err = st.Begin(ctx, j)
	}
	if err == nil {
		_, err = st.Done(ctx, j, dst)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func lines(pairs ...string) []Line {
	var out []Line
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, Line{Line: i/2 + 2, V5: pairs[i], Cloud: pairs[i+1]})
	}
	return out
}

func byLine(rs []Result) map[int]Result {
	m := map[int]Result{}
	for _, r := range rs {
		m[r.Line] = r
	}
	return m
}

var today = time.Date(2026, 11, 14, 9, 0, 0, 0, time.Local)

// code is the right day code of today.
func code() string { return strconv.Itoa(config.DayCode(today)) }

// TestResolveCheckDuplicates: a V5 value or a cloud value on two lines refuses both lines,
// naming the lines; an empty value is refused too. No cloud read for refused lines.
func TestResolveCheckDuplicates(t *testing.T) {
	cloud := newCloud()
	in := Input{Kind: KindBlock, Store: openStore(t), Cloud: cloud,
		Lines: lines("GRP1", "HB1", "GRP1", "HB2", "GRP3", "HB3", "GRP4", "HB3", "", "HB5", "GRP6", "")}
	rs, err := Check(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	m := byLine(rs)
	for line, want := range map[int]string{
		2: "V5_BLOCK_CODE GRP1 is on lines 2, 3", 3: "V5_BLOCK_CODE GRP1 is on lines 2, 3",
		4: "CLOUD_BLOCK_CODE HB3 is on lines 4, 5", 5: "CLOUD_BLOCK_CODE HB3 is on lines 4, 5",
		6: "V5_BLOCK_CODE is empty", 7: "CLOUD_BLOCK_CODE is empty",
	} {
		if m[line].Status != Refused || m[line].Problem != want {
			t.Errorf("line %d: %+v, want %q", line, m[line], want)
		}
	}
	if cloud.reads != 0 {
		t.Errorf("%d cloud reads for refused lines", cloud.reads)
	}
}

// TestResolveConfirmationFromExtract: the V5 confirmation number is turned into the V5
// reservation ID with the extract; one not in it, or on two reservations, is refused. Without the
// extract kind reservation is an error.
func TestResolveConfirmationFromExtract(t *testing.T) {
	ctx := context.Background()
	in := Input{Kind: KindReservation, Store: openStore(t), Cloud: newCloud(), Extract: extract,
		Lines: lines("100", "C900", "999", "C901", "300", "C902")}
	rs, err := Check(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	m := byLine(rs)
	if m[2].Status != Ready || m[2].V5ID != "5001" || m[2].CloudID != "R900" {
		t.Errorf("line 2 %+v", m[2])
	}
	if m[3].Status != Refused || !strings.Contains(m[3].Problem, "999 is not in the future reservations extract") {
		t.Errorf("line 3 %+v", m[3])
	}
	if m[4].Status != Refused || !strings.Contains(m[4].Problem, "on 2 reservations of the extract (lines 4 and 5)") {
		t.Errorf("line 4 %+v", m[4])
	}
	in.Extract = nil
	if _, err := Check(ctx, in); err == nil || !strings.Contains(err.Error(), "Future_Reservation.csv") {
		t.Errorf("no extract: %v", err)
	}
}

// TestResolveOpenJobResolved: a record the store holds as failed is resolved like one it does
// not hold; apply writes its create job done with the cloud ID.
func TestResolveOpenJobResolved(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	failJob(t, st, store.EntityReservation, "5001", "a.xml")
	in := Input{Kind: KindReservation, Store: st, Cloud: newCloud(), Extract: extract, Lines: lines("100", "C900")}
	rs, n, err := Apply(ctx, in, code(), today)
	if err != nil || n != 1 || rs[0].Status != Ready || rs[0].StoreStatus != "failed" {
		t.Fatalf("apply %d %+v %v", n, rs, err)
	}
	j, _, _ := st.Get(ctx, store.EntityReservation, "5001", store.StepCreate)
	if j.Status != store.Done || j.DstID != "R900" || j.LastError != "" || j.File != "a.xml" {
		t.Errorf("job %+v", j)
	}
}

// TestResolveApplyNeedsDayCode: apply without the day code writes nothing and reads nothing.
func TestResolveApplyNeedsDayCode(t *testing.T) {
	st := openStore(t)
	cloud := newCloud()
	in := Input{Kind: KindBlock, Store: st, Cloud: cloud, Lines: lines("GRP1", "HB1")}
	if _, n, err := Apply(context.Background(), in, "", today); !errors.Is(err, config.ErrDayCode) || n != 0 {
		t.Errorf("no code: %d %v", n, err)
	}
	if _, ok, _ := st.Get(context.Background(), store.EntityBlock, "GRP1", store.StepCreate); ok || cloud.reads != 0 {
		t.Errorf("written or read without the day code (%d reads)", cloud.reads)
	}
}

// TestResolveWrongCodeWritesNothing: a wrong code writes nothing, reads nothing, and its error
// never shows the right code.
func TestResolveWrongCodeWritesNothing(t *testing.T) {
	st := openStore(t)
	failJob(t, st, store.EntityBlock, "GRP1", "b.xml")
	cloud := newCloud()
	right := code()
	in := Input{Kind: KindBlock, Store: st, Cloud: cloud, Lines: lines("GRP1", "HB1")}
	_, n, err := Apply(context.Background(), in, "1234", today)
	if !errors.Is(err, config.ErrDayCode) || n != 0 || strings.Contains(err.Error(), right) {
		t.Errorf("wrong code: %d %v", n, err)
	}
	if j, _, _ := st.Get(context.Background(), store.EntityBlock, "GRP1", store.StepCreate); j.Status != store.Failed || cloud.reads != 0 {
		t.Errorf("job %+v, %d reads", j, cloud.reads)
	}
}

// TestResolveCheckNotInCloud: a record OPERA Cloud does not hold, or holds twice, is refused and
// not written; apply still writes the good line (user, 2026-11-14).
func TestResolveCheckNotInCloud(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	cloud := newCloud()
	cloud.block["HB2"] = []ohip.BlockHit{{ID: "B2"}, {ID: "B3"}}
	in := Input{Kind: KindBlock, Store: st, Cloud: cloud, Lines: lines("GRP1", "HB1", "GRP2", "NOPE", "GRP3", "HB2")}
	rs, n, err := Apply(ctx, in, code(), today)
	if err != nil || n != 1 {
		t.Fatalf("apply %d %v", n, err)
	}
	m := byLine(rs)
	if m[2].Status != Ready || m[3].Problem != "OPERA Cloud block code NOPE is not found in the hotel" || m[4].Problem != "OPERA Cloud block code HB2 is on 2 blocks" {
		t.Errorf("%+v", rs)
	}
	if j, _, _ := st.Get(ctx, store.EntityBlock, "GRP1", store.StepCreate); j.Status != store.Done || j.DstID != "B1" {
		t.Errorf("the good line was not written: %+v", j)
	}
	for _, v5 := range []string{"GRP2", "GRP3"} {
		if _, ok, _ := st.Get(ctx, store.EntityBlock, v5, store.StepCreate); ok {
			t.Errorf("refused line %s written", v5)
		}
	}
}

const blockXML = `<?xml version="1.0" encoding="UTF-8"?>
<InventoryBlockNotification xmlns="allotment.fidelio.6.0">
  <inventoryBlockGroupingCode>GRP1</inventoryBlockGroupingCode>
  <BlockTimeSpan timeUnitType="DAY"><startTime>2026-06-13</startTime><numberOfTimeUnits>3</numberOfTimeUnits></BlockTimeSpan>
</InventoryBlockNotification>
`

const profileXML = `<?xml version="1.0" encoding="UTF-8"?>
<Profile xmlns="profile.fidelio.5.0" profileType="COMPANY"><mfResortProfileID>777</mfResortProfileID><mfARNumber>V5AR1</mfARNumber></Profile>
`

func writeFile(t *testing.T, name, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestResolveCheckDiffers: what identifies the record is compared with V5 where the extract or
// the export holds it, and a difference names both sides: the reservation's dates (extract), the
// block's dates (its export file), the AR account's profile (the profile's export and cloud ID).
func TestResolveCheckDiffers(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	rs, _ := Check(ctx, Input{Kind: KindReservation, Store: st, Cloud: newCloud(), Extract: extract, Lines: lines("200", "C901")})
	if rs[0].Status != Refused || rs[0].Problem != "departure differs: V5 2026-12-07, OPERA Cloud 2026-12-06" {
		t.Errorf("reservation %+v", rs[0])
	}

	failJob(t, st, store.EntityBlock, "GRP1", writeFile(t, "grp1.xml", blockXML)) // 3 nights: ends 06-16, cloud 06-15
	rs, _ = Check(ctx, Input{Kind: KindBlock, Store: st, Cloud: newCloud(), Lines: lines("GRP1", "HB1")})
	if rs[0].Status != Refused || rs[0].Problem != "block end differs: V5 2026-06-16, OPERA Cloud 2026-06-15" {
		t.Errorf("block %+v", rs[0])
	}

	profile := writeFile(t, "777.xml", profileXML)
	doneJob(t, st, store.EntityProfile, "777", store.StepCreate, "P88", profile)
	if _, err := st.Enqueue(ctx, store.EntityProfile, "777", store.StepARAccount, profile, "h1"); err != nil {
		t.Fatal(err)
	}
	rs, _ = Check(ctx, Input{Kind: KindAR, Store: st, Cloud: newCloud(), Lines: lines("V5AR1", "CLAR1")})
	if rs[0].Status != Refused || rs[0].Problem != "account's profile differs: V5 AR V5AR1 belongs to V5 profile 777 (cloud profile P88), OPERA Cloud AR CLAR1 to cloud profile P77" {
		t.Errorf("AR %+v", rs[0])
	}
}

// TestResolveApplyMarksManual: apply writes the create job done with the cloud ID, the mark
// manual and no version; the reservation keeps the cloud confirmation number, the AR account
// its cloud number; a block's grid and status jobs are closed with it.
func TestResolveApplyMarksManual(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	cloud := newCloud()
	if _, n, err := Apply(ctx, Input{Kind: KindReservation, Store: st, Cloud: cloud, Extract: extract, Lines: lines("100", "C900")}, code(), today); err != nil || n != 1 {
		t.Fatalf("reservation %d %v", n, err)
	}
	j, _, _ := st.Get(ctx, store.EntityReservation, "5001", store.StepCreate)
	conf, _ := st.Confirmation(ctx, store.EntityReservation, "5001")
	if j.Status != store.Done || j.DstID != "R900" || j.Mark != store.MarkManual || j.FileHash != "" || conf != "C900" || !j.AwaitsVersion() {
		t.Errorf("reservation job %+v, confirmation %s", j, conf)
	}

	failJob(t, st, store.EntityBlock, "GRP1", "b.xml")
	if _, err := st.Enqueue(ctx, store.EntityBlock, "GRP1", store.StepBlockStatus, "b.xml", "INQ>DEF|"); err != nil {
		t.Fatal(err)
	}
	if _, n, err := Apply(ctx, Input{Kind: KindBlock, Store: st, Cloud: cloud, Lines: lines("GRP1", "HB1")}, code(), today); err != nil || n != 1 {
		t.Fatalf("block %d %v", n, err)
	}
	for _, step := range []string{store.StepCreate, store.StepBlockGrid, store.StepBlockStatus} {
		if j, ok, _ := st.Get(ctx, store.EntityBlock, "GRP1", step); !ok || j.Status != store.Done || j.DstID != "B1" || j.Mark != store.MarkManual {
			t.Errorf("block %s %+v", step, j)
		}
	}

	if _, n, err := Apply(ctx, Input{Kind: KindAR, Store: st, Cloud: cloud, Lines: lines("V5AR1", "CLAR1")}, code(), today); err != nil || n != 1 {
		t.Fatalf("AR %d %v", n, err)
	}
	if no, id, ok, err := st.ResolvedAR(ctx, "V5AR1"); !ok || no != "CLAR1" || id != "A1" || err != nil {
		t.Errorf("resolved AR %s %s %v %v", no, id, ok, err)
	}
}

// TestResolveCheckStoreConflicts: a V5 record done with another cloud ID, and a cloud ID held by
// another V5 record, are refused.
func TestResolveCheckStoreConflicts(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	doneJob(t, st, store.EntityBlock, "GRP1", store.StepCreate, "B9", "")
	doneJob(t, st, store.EntityBlock, "GRP7", store.StepCreate, "B1", "")
	cloud := newCloud()
	cloud.block["HB9"] = []ohip.BlockHit{{ID: "B8"}}
	rs, _ := Check(ctx, Input{Kind: KindBlock, Store: st, Cloud: cloud, Lines: lines("GRP1", "HB9", "GRP2", "HB1")})
	m := byLine(rs)
	if m[2].Problem != "V5 GRP1 is done in the job store with cloud ID B9, not B8" || m[3].Problem != "cloud ID B1 is already held by V5 GRP7 in the job store" {
		t.Errorf("%+v", rs)
	}
}

// TestResolveTwiceChangesNothing: a second apply of the same file finds every pair done and
// writes nothing (the job's time is unchanged).
func TestResolveTwiceChangesNothing(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	in := Input{Kind: KindBlock, Store: st, Cloud: newCloud(), Lines: lines("GRP1", "HB1")}
	if _, n, err := Apply(ctx, in, code(), today); err != nil || n != 1 {
		t.Fatalf("first %d %v", n, err)
	}
	before, _, _ := st.Get(ctx, store.EntityBlock, "GRP1", store.StepCreate)
	time.Sleep(5 * time.Millisecond)
	rs, n, err := Apply(ctx, in, code(), today)
	if err != nil || n != 0 || rs[0].Status != Done {
		t.Fatalf("second %d %+v %v", n, rs, err)
	}
	if after, _, _ := st.Get(ctx, store.EntityBlock, "GRP1", store.StepCreate); after != before {
		t.Errorf("changed: %+v -> %+v", before, after)
	}
}

// TestResolveTemplate: the V5 column holds the records whose create job is open (reservations
// by their V5 confirmation number from the extract); done ones are left out.
func TestResolveTemplate(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	failJob(t, st, store.EntityReservation, "5002", "")
	doneJob(t, st, store.EntityReservation, "5001", store.StepCreate, "R1", "")
	failJob(t, st, store.EntityBlock, "GRP2", "")
	var b bytes.Buffer
	if n, err := Template(ctx, &b, KindReservation, extract, st); err != nil || n != 1 || b.String() != "V5_CONFIRMATION,CLOUD_CONFIRMATION\n200,\n" {
		t.Errorf("reservation %d %v %q", n, err, b.String())
	}
	b.Reset()
	if n, err := Template(ctx, &b, KindBlock, nil, st); err != nil || n != 1 || b.String() != "V5_BLOCK_CODE,CLOUD_BLOCK_CODE\nGRP2,\n" {
		t.Errorf("block %d %v %q", n, err, b.String())
	}
	b.Reset()
	if n, err := Template(ctx, &b, KindAR, nil, nil); err != nil || n != 0 || b.String() != "V5_AR_NUMBER,CLOUD_AR_NUMBER\n" {
		t.Errorf("AR without a store %d %v %q", n, err, b.String())
	}
	lines, err := ReadCSV(KindBlock, strings.NewReader("\ufeffCLOUD_BLOCK_CODE,V5_BLOCK_CODE\nHB1,GRP1\n"))
	if err != nil || len(lines) != 1 || lines[0] != (Line{Line: 2, V5: "GRP1", Cloud: "HB1"}) {
		t.Errorf("read back %+v %v", lines, err)
	}
}
