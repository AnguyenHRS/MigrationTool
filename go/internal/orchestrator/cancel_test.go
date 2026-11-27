package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
)

// cancelledRID is the V5 reservation ID of sample 30081651 (arrival 2026-06-13).
const cancelledRID = "30081651"

// cancelled writes sample 30081651 as cancelled in V5 into dir under name, with cancellation
// code code ("" leaves the code out).
func cancelled(t *testing.T, dir, name, code string) string {
	t.Helper()
	b := strings.Replace(string(mustRead(t, filepath.Join(testdata, "samples", "reservation", cancelledRID+".xml"))), `reservationStatusType="RESERVED"`, `reservationStatusType="CANCELED"`, 1)
	extra := "<cancellationID>9001</cancellationID><mfcancellationComment>Weather</mfcancellationComment>"
	if code != "" {
		extra += "<mfCancellationCode>" + code + "</mfCancellationCode>"
	}
	b = strings.Replace(b, "</Reservation>", extra+"</Reservation>", 1)
	f := filepath.Join(dir, name)
	if err := os.WriteFile(f, []byte(b), 0o644); err != nil {
		t.Fatal(err)
	}
	return f
}

// cancelOptions turn the post-phase on, with V5 cancellation code 03 mapped to CXL.
func cancelOptions(t *testing.T, st *store.Store, cloud Cloud) PostOptions {
	t.Helper()
	o := postOptions(t, st, cloud)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, mapping.CancellationReasonFile+".json"), []byte(`{"defaultValue":"","migrateAsIs":false,"collection":{"CXL":["03"]}}`), 0o644)
	set, err := mapping.Load(dir)
	if err != nil || set.File(mapping.CancellationReasonFile) == nil {
		t.Fatal(err, set.Problems)
	}
	o.Reservation.Resolver.Mapping.Files[mapping.CancellationReasonFile] = set.File(mapping.CancellationReasonFile)
	o.CancellationSync, o.Reservation.CancellationSync = true, true
	return o
}

// TestCancelFlagOff: acceptance check "flag off = no call": a cancelled reservation is an
// error and nothing is created or cancelled.
func TestCancelFlagOff(t *testing.T) {
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(context.Background(), []string{cancelled(t, t.TempDir(), "c.xml", "03")}, postOptions(t, st, cloud))
	if res.Reservations.Invalid != 1 || res.Cancels != nil || cloud.resCreates+len(cloud.cancelBodies) != 0 || !hasProblem(res.Problems, "switch on Cancel reservations") {
		t.Errorf("%+v cancels %+v, %d creates %d cancels; %v", res.Reservations, res.Cancels, cloud.resCreates, len(cloud.cancelBodies), res.Problems)
	}
}

// TestCancelCreateThenCancel: a cancelled reservation the cloud lacks is created as Reserved,
// then cancelled once with the mapped reason and the V5 cancellation number; a re-run makes
// no call, and a fresh store finds it by its PMSID and reads it cancelled.
func TestCancelCreateThenCancel(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	dir := t.TempDir()
	files := []string{cancelled(t, t.TempDir(), "c.xml", "03")}
	st := openStore(t, filepath.Join(dir, "a", "store.db"))
	res, err := Post(ctx, files, cancelOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if res.Reservations.Created != 1 || *res.Cancels != (CancelCounts{Cancelled: 1}) || len(cloud.cancelBodies) != 1 {
		t.Fatalf("%+v cancels %+v, %d cancels; %v", res.Reservations, res.Cancels, len(cloud.cancelBodies), errorsOf(res.Problems))
	}
	if !strings.Contains(cloud.resBodies[0], `"reservationStatus":"Reserved"`) {
		t.Error("cancelled reservation not created as Reserved")
	}
	body := cloud.cancelBodies[0]
	cloudID, _, _ := st.DstID(ctx, store.EntityReservation, cancelledRID)
	for _, want := range []string{`"code":"CXL"`, `"description":"Weather"`, `"externalCancellationId":"9001"`, `"hotelId":"AJM"`, `{"id":"` + cloudID + `","type":"Reservation"}`} {
		if !strings.Contains(body, want) {
			t.Errorf("cancel body %s lacks %s", body, want)
		}
	}
	if j, _, _ := st.Get(ctx, store.EntityReservation, cancelledRID, store.StepCancel); j.Status != store.Done || j.DstID != "CXL1" {
		t.Errorf("cancel job %+v", j)
	}
	if res.Files[files[0]] != FileSuccess {
		t.Errorf("file outcome %s", res.Files[files[0]])
	}

	again, _ := Post(ctx, files, cancelOptions(t, st, cloud))
	if *again.Cancels != (CancelCounts{Existing: 1}) || len(cloud.cancelBodies) != 1 || hasProblem(again.Problems, "since the reservation was posted") {
		t.Errorf("re-run: %+v, %d cancels; %v", again.Cancels, len(cloud.cancelBodies), again.Problems)
	}

	fresh := openStore(t, filepath.Join(dir, "b", "store.db"))
	lost, _ := Post(ctx, files, cancelOptions(t, fresh, cloud))
	if lost.Reservations.Matched != 1 || *lost.Cancels != (CancelCounts{Existing: 1}) || len(cloud.cancelBodies) != 1 {
		t.Errorf("fresh store: %+v %+v, %d cancels", lost.Reservations, lost.Cancels, len(cloud.cancelBodies))
	}
}

// TestCancelPostedEarlier: a reservation posted in an earlier run is cancelled when its
// cancelled export comes; the create is not repeated and no "export changed" warning is given.
func TestCancelPostedEarlier(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	if res, _ := Post(ctx, copyReservations(t, cancelledRID), cancelOptions(t, st, cloud)); res.Reservations.Created != 1 || *res.Cancels != (CancelCounts{}) {
		t.Fatalf("first run %+v %+v", res.Reservations, res.Cancels)
	}
	res, _ := Post(ctx, []string{cancelled(t, t.TempDir(), "c.xml", "03")}, cancelOptions(t, st, cloud))
	if res.Reservations.Skipped != 1 || *res.Cancels != (CancelCounts{Cancelled: 1}) || cloud.resCreates != 1 || hasProblem(res.Problems, "since the reservation was posted") {
		t.Errorf("%+v %+v, %d creates; %v", res.Reservations, res.Cancels, cloud.resCreates, res.Problems)
	}
}

// TestCancelSameRun: a reserved and a cancelled file of one reservation in one run are no
// duplicate (the reserved file creates, the cancelled one cancels); a second copy of the
// cancellation is a warning.
func TestCancelSameRun(t *testing.T) {
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := copyReservations(t, cancelledRID)
	dir := filepath.Dir(files[0])
	files = append(files, cancelled(t, dir, "c1.xml", "03"), cancelled(t, dir, "c2.xml", "03"))
	res, _ := Post(context.Background(), files, cancelOptions(t, st, cloud))
	if res.Reservations != (ResCounts{Created: 1}) || *res.Cancels != (CancelCounts{Cancelled: 1}) || !hasProblem(res.Problems, "same cancelled V5 reservation as") || len(errorsOf(res.Problems)) != 0 {
		t.Errorf("%+v %+v; %v", res.Reservations, res.Cancels, res.Problems)
	}
	if !strings.Contains(cloud.resBodies[0], `"reservationStatus":"Reserved"`) {
		t.Error("not created from the reserved file")
	}
}

// TestCancelUnmapped: a cancellation without a reason, or with one that cannot be mapped, is
// invalid, and the reservation is not created (it would stay active in the cloud).
func TestCancelUnmapped(t *testing.T) {
	for _, c := range []struct{ code, want string }{{"", "has no cancellation code"}, {"99", "99"}} {
		cloud := newFakeCloud()
		st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
		files := copyReservations(t, cancelledRID)
		files = append(files, cancelled(t, filepath.Dir(files[0]), "c.xml", c.code))
		res, _ := Post(context.Background(), files, cancelOptions(t, st, cloud))
		if *res.Cancels != (CancelCounts{Invalid: 1}) || cloud.resCreates+len(cloud.cancelBodies) != 0 || !hasProblem(res.Problems, c.want) || !hasProblem(res.Problems, "not created: its cancellation") {
			t.Errorf("code %q: %+v, %d creates; %v", c.code, res.Cancels, cloud.resCreates, res.Problems)
		}
		if res.Files[files[0]] != FileFailed || res.Files[files[1]] != FileFailed {
			t.Errorf("code %q: file outcomes %v", c.code, res.Files)
		}
	}
}

// TestCancelArrivedEarlier: a cancelled reservation arriving before the business date, with a
// night left, is never created; it is cancelled when the cloud has it by its PMSID, else
// reported. (One whose stay is over is Ignore: TestPostPastAnyStatus.)
func TestCancelArrivedEarlier(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	o := cancelOptions(t, st, cloud)
	o.Reservation.BusinessDate = "2026-06-14" // arrived 2026-06-13, departs 2026-06-15
	files := []string{cancelled(t, t.TempDir(), "c.xml", "03")}
	res, _ := Post(ctx, files, o)
	if res.Reservations != (ResCounts{}) || *res.Cancels != (CancelCounts{NotInCloud: 1}) || cloud.resCreates+len(cloud.cancelBodies) != 0 || !hasProblem(res.Problems, "never in OPERA Cloud") {
		t.Fatalf("%+v %+v; %v", res.Reservations, res.Cancels, res.Problems)
	}

	cloud.reservations = map[string]string{"77": cancelledRID} // posted by the original tool
	cloud.stays = map[string]ohip.ReservationStay{"77": {Status: "Reserved"}}
	res, _ = Post(ctx, files, o)
	if *res.Cancels != (CancelCounts{Cancelled: 1}) || len(cloud.cancelBodies) != 1 || !strings.HasPrefix(cloud.cancelBodies[0], "77 ") {
		t.Errorf("%+v, %v; %v", res.Cancels, cloud.cancelBodies, res.Problems)
	}
}

// TestCancelInHouse: a reservation in house in the cloud is not cancelled.
func TestCancelInHouse(t *testing.T) {
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	ctx := context.Background()
	Post(ctx, copyReservations(t, cancelledRID), cancelOptions(t, st, cloud))
	cloudID, _, _ := st.DstID(ctx, store.EntityReservation, cancelledRID)
	cloud.stays[cloudID] = ohip.ReservationStay{Status: "InHouse"}
	res, _ := Post(ctx, []string{cancelled(t, t.TempDir(), "c.xml", "03")}, cancelOptions(t, st, cloud))
	if *res.Cancels != (CancelCounts{Failed: 1}) || len(cloud.cancelBodies) != 0 || !hasProblem(res.Problems, "is InHouse: not cancelled") {
		t.Errorf("%+v; %v", res.Cancels, res.Problems)
	}
}

// TestCancelLostAnswer: a cancel whose answer is lost is unfinished; the next run reads the
// reservation cancelled and sends nothing.
func TestCancelLostAnswer(t *testing.T) {
	cloud := newFakeCloud()
	cloud.cancelErr = func(int) (error, bool) { return errors.New("timeout"), true }
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	ctx := context.Background()
	files := []string{cancelled(t, t.TempDir(), "c.xml", "03")}
	res, _ := Post(ctx, files, cancelOptions(t, st, cloud))
	if *res.Cancels != (CancelCounts{Unfinished: 1}) {
		t.Fatalf("%+v; %v", res.Cancels, res.Problems)
	}
	again, _ := Post(ctx, files, cancelOptions(t, st, cloud))
	if *again.Cancels != (CancelCounts{Existing: 1}) || len(cloud.cancelBodies) != 1 {
		t.Errorf("%+v, %d cancels; %v", again.Cancels, len(cloud.cancelBodies), again.Problems)
	}
}

// TestCancelDefaultReason (phase 42b): a cancellation without a V5 code and with
// defaultCancellationReason is planned and posted alike: created, then cancelled with the
// default, the warning in both; without the setting it is invalid in both and nothing is sent.
func TestCancelDefaultReason(t *testing.T) {
	ctx := context.Background()
	files := []string{cancelled(t, t.TempDir(), "c.xml", "")}
	for _, def := range []string{"GUEST", ""} {
		opt := options(t, 4, nil)
		opt.Reservation.Resolver.Mapping.Files[mapping.CancellationReasonFile] = cancelOptions(t, nil, nil).Reservation.Resolver.Mapping.File(mapping.CancellationReasonFile)
		opt.Reservation.CancellationSync, opt.Reservation.DefaultCancellationReason = true, def
		p, err := BuildPlan(ctx, files, opt)
		if err != nil {
			t.Fatal(err)
		}
		var planned []string
		for _, r := range p.Requests {
			if r.Operation == "postCancelReservation" {
				b, _ := json.Marshal(r.Body)
				planned = append(planned, string(b))
			}
		}

		cloud := newFakeCloud()
		o := cancelOptions(t, openStore(t, filepath.Join(t.TempDir(), "store.db")), cloud)
		o.Reservation.DefaultCancellationReason = def
		res, err := Post(ctx, files, o)
		if err != nil {
			t.Fatal(err)
		}
		if def == "" {
			if len(planned) != 0 || !hasProblem(p.Problems, "set defaultCancellationReason") ||
				*res.Cancels != (CancelCounts{Invalid: 1}) || cloud.resCreates+len(cloud.cancelBodies) != 0 || !hasProblem(res.Problems, "set defaultCancellationReason") {
				t.Errorf("no setting: plan %v %v; post %+v, %d creates; %v", planned, p.Problems, res.Cancels, cloud.resCreates, res.Problems)
			}
			continue
		}
		warn := "using defaultCancellationReason GUEST"
		if len(planned) != 1 || !strings.Contains(planned[0], `"reason":{"code":"GUEST","description":"Weather"}`) || !strings.Contains(planned[0], `"externalCancellationId":"9001"`) || !hasProblem(p.Problems, warn) {
			t.Errorf("plan: %v; %v", planned, p.Problems)
		}
		if res.Reservations.Created != 1 || *res.Cancels != (CancelCounts{Cancelled: 1}) || len(cloud.cancelBodies) != 1 ||
			!strings.Contains(cloud.cancelBodies[0], `"code":"GUEST"`) || !hasProblem(res.Problems, warn) || len(errorsOf(res.Problems)) != 0 {
			t.Errorf("post: %+v %+v, %v; %v", res.Reservations, res.Cancels, cloud.cancelBodies, res.Problems)
		}
	}
}

// TestCancelDryRun: the dry run takes cancelled files as the live post does: a reserved and
// a cancelled file of one reservation plan one create and one cancel after it, a second copy
// of the cancellation is a warning, and flag off plans no cancel.
func TestCancelDryRun(t *testing.T) {
	files := copyReservations(t, cancelledRID)
	dir := filepath.Dir(files[0])
	files = append(files, cancelled(t, dir, "c1.xml", "03"), cancelled(t, dir, "c2.xml", "03"))
	opt := options(t, 4, nil)
	opt.Reservation.Resolver.Mapping.Files[mapping.CancellationReasonFile] = cancelOptions(t, nil, nil).Reservation.Resolver.Mapping.File(mapping.CancellationReasonFile)
	opt.Reservation.CancellationSync = true
	p, err := BuildPlan(context.Background(), files, opt)
	if err != nil {
		t.Fatal(err)
	}
	var ops []string
	for _, r := range p.Requests {
		if r.Entity == store.EntityReservation && r.Operation != "putRoutingInstructions" {
			ops = append(ops, r.Operation+" "+filepath.Base(r.File))
		}
	}
	if strings.Join(ops, ", ") != "postReservation "+cancelledRID+".xml, postCancelReservation c1.xml" || !hasProblem(p.Problems, "same cancelled V5 reservation as") || p.Reservations.Planned != 1 {
		t.Errorf("%v %+v; %v", ops, p.Reservations, p.Problems)
	}

	opt.Reservation.CancellationSync = false
	p, _ = BuildPlan(context.Background(), files, opt)
	if cancelRequests(p.Requests) != 0 || !hasProblem(p.Problems, "switch on Cancel reservations") {
		t.Errorf("flag off: %d cancels; %v", cancelRequests(p.Requests), p.Problems)
	}
}
