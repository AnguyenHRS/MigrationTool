package orchestrator

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
)

// Phase 59f (docs/update-consistency-review.md U6; decisions.md 2026-12-08): the order of a
// cancellation and a reinstatement in V5 is the order of their OXI labels.

// resVersion writes sample 30081651 into dir as one V5 message: OXI label label (0: no label),
// cancelled in V5 with code 03 or active, and its first rate amount amount ("" keeps it).
func resVersion(t *testing.T, dir, name string, label int64, isCancelled bool, amount string) string {
	t.Helper()
	b := string(mustRead(t, filepath.Join(testdata, "samples", "reservation", cancelledRID+".xml")))
	pi := "<?Label AJM|RESERVATION|43750339|SUCCESS?>"
	if !strings.Contains(b, pi) {
		t.Fatal("sample label line changed")
	}
	if label > 0 {
		b = strings.Replace(b, pi, "<?Label AJM|RESERVATION|"+strconv.FormatInt(label, 10)+"|SUCCESS?>", 1)
	} else {
		b = strings.Replace(b, pi, "", 1)
	}
	if isCancelled {
		b = strings.Replace(b, `reservationStatusType="RESERVED"`, `reservationStatusType="CANCELED"`, 1)
		b = strings.Replace(b, "</Reservation>", "<cancellationID>9001</cancellationID><mfcancellationComment>Weather</mfcancellationComment><mfCancellationCode>03</mfCancellationCode></Reservation>", 1)
	}
	if amount != "" {
		b = strings.Replace(b, "<valueNum>446.72</valueNum>", "<valueNum>"+amount+"</valueNum>", 1)
	}
	f := filepath.Join(dir, name)
	if err := os.WriteFile(f, []byte(b), 0o644); err != nil {
		t.Fatal(err)
	}
	return f
}

// reinstateOptions: cancellationSync and updateChangedRecords on, code 03 mapped to CXL.
func reinstateOptions(t *testing.T, st *store.Store, cloud Cloud) PostOptions {
	o := cancelOptions(t, st, cloud)
	o.UpdateChanged = true
	return o
}

// requestsOf lists the reservation create, update, cancel and reinstate operations of a plan,
// in order (the sample's profiles and routing are left out).
func requestsOf(p *Plan) []string {
	var ops []string
	for _, r := range p.Requests {
		switch r.Operation {
		case "postReservation", "putReservation", "postCancelReservation", "putReinstateReservation":
			ops = append(ops, r.Operation)
		}
	}
	return ops
}

// postStep posts files and fails the test on an error problem unless errorsOK.
func postStep(t *testing.T, files []string, opt PostOptions, errorsOK bool) *PostResult {
	t.Helper()
	res, err := Post(context.Background(), files, opt)
	if err != nil {
		t.Fatal(err)
	}
	if !errorsOK && len(errorsOf(res.Problems)) > 0 {
		t.Fatalf("errors: %v", errorsOf(res.Problems))
	}
	return res
}

// cancelledInCloud posts the active message (label 10), then the cancellation (label 20): the
// reservation is Cancelled in the fake cloud and the cancel job keeps label 20.
func cancelledInCloud(t *testing.T, st *store.Store, cloud *fakeCloud) (dir, cloudRes string) {
	t.Helper()
	dir = t.TempDir()
	opt := reinstateOptions(t, st, cloud)
	if res := postStep(t, []string{resVersion(t, dir, "r10.xml", 10, false, "")}, opt, false); res.Reservations.Created != 1 {
		t.Fatalf("create: %+v", res.Reservations)
	}
	if res := postStep(t, []string{resVersion(t, dir, "c20.xml", 20, true, "")}, opt, false); *res.Cancels != (CancelCounts{Cancelled: 1}) {
		t.Fatalf("cancel: %+v", res.Cancels)
	}
	j, _, _ := st.Get(context.Background(), store.EntityReservation, cancelledRID, store.StepCancel)
	if j.Status != store.Done || j.Label != 20 {
		t.Fatalf("cancel job %+v", j)
	}
	return dir, cloudID(t, st, cancelledRID)
}

// TestReinstateSameRun: a cancelled and an active message of one reservation in one run. The
// newer one decides: active newer → created, never cancelled, the cancelled file to Ignore with a
// warning, counted superseded; cancel newer → created then cancelled (as before 59f); a cancel
// without a label → as before 59f too. The dry run plans the same.
func TestReinstateSameRun(t *testing.T) {
	for _, c := range []struct {
		name                 string
		cancelLabel, active  int64
		wantCancel           bool
		wantCancelFileIgnore bool
	}{
		{"active newer", 20, 30, false, true},
		{"cancel newer", 30, 20, true, false},
		{"cancel without label", 0, 30, true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			cloud := newFakeCloud()
			st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
			dir := t.TempDir()
			files := []string{resVersion(t, dir, "a.xml", c.active, false, ""), resVersion(t, dir, "c.xml", c.cancelLabel, true, "")}
			opt := reinstateOptions(t, st, cloud)

			p, err := BuildPlan(ctx, files, planOptions(opt))
			if err != nil {
				t.Fatal(err)
			}
			planned := strings.Join(requestsOf(p), ",")
			wantPlan := "postReservation"
			if c.wantCancel {
				wantPlan += ",postCancelReservation"
			}
			if planned != wantPlan || (p.Operations.Cancels == 1) != c.wantCancel || (p.Reservations.Superseded == 1) != c.wantCancelFileIgnore {
				t.Errorf("dry run: %s, cancels %d, superseded %d", planned, p.Operations.Cancels, p.Reservations.Superseded)
			}

			res := postStep(t, files, opt, false)
			if res.Reservations.Created != 1 || len(cloud.cancelBodies) == 1 != c.wantCancel || cloud.resCreates != 1 {
				t.Errorf("post: %+v, %d cancels", res.Reservations, len(cloud.cancelBodies))
			}
			warned := hasProblem(res.Problems, reinstatedProblem(c.cancelLabel, c.active))
			if warned != c.wantCancelFileIgnore || (res.Files[files[1]] == FileIgnore) != c.wantCancelFileIgnore || (res.Reservations.Superseded == 1) != c.wantCancelFileIgnore {
				t.Errorf("cancelled file %s, warned %v, superseded %d; %v", res.Files[files[1]], warned, res.Reservations.Superseded, res.Problems)
			}
			if res.Files[files[0]] != FileSuccess {
				t.Errorf("active file %s", res.Files[files[0]])
			}
			want := "Reserved"
			if c.wantCancel {
				want = "Cancelled"
			}
			if s := cloud.stays[cloudID(t, st, cancelledRID)].Status; s != want {
				t.Errorf("cloud status %s, want %s", s, want)
			}
		})
	}
}

// TestReinstateAcrossRuns: the cancel step cancelled the reservation (label 20); V5 reinstates it
// (label 30, the same data as before the cancel). The dry run plans the reinstate (no read); the
// post reads the status, reinstates with overrideRates and overrideInventory, reads it back and
// sends no update (that version is in OPERA Cloud); a re-run sends nothing; a later change (label
// 40) is an ordinary update.
func TestReinstateAcrossRuns(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	dir, id := cancelledInCloud(t, st, cloud)
	opt := reinstateOptions(t, st, cloud)
	v30 := []string{resVersion(t, dir, "r30.xml", 30, false, "")}

	reads, resReads := cloud.stayReads, cloud.resReads
	p, err := BuildPlan(ctx, v30, planOptions(opt))
	if err != nil {
		t.Fatal(err)
	}
	if ops := strings.Join(requestsOf(p), ","); ops != "putReinstateReservation" || p.Operations.Reinstates != 1 || cloud.stayReads != reads || cloud.resReads != resReads {
		t.Errorf("dry run: %s, reinstates %d, %d reads", ops, p.Operations.Reinstates, cloud.stayReads-reads+cloud.resReads-resReads)
	}
	for _, r := range p.Requests {
		if r.Operation == "putReinstateReservation" && r.Path != "/rsv/v1/hotels/AJM/reservations/"+id+"/cancellations" {
			t.Errorf("dry run path %s", r.Path)
		}
	}

	puts := len(cloud.linkBodies)
	res := postStep(t, v30, opt, false)
	want := id + ` {"additionalReservationIdList":[],"hotelId":"AJM","overrideInventory":true,"overrideRates":true,"reservationIdList":[{"id":"` + id + `","type":"Reservation"}]}`
	if len(cloud.reinstateBodies) != 1 || cloud.reinstateBodies[0] != want {
		t.Fatalf("reinstate calls %v", cloud.reinstateBodies)
	}
	if cloud.stays[id].Status != "Reserved" || res.Reservations.Reinstated != 1 || res.Reservations.Skipped != 1 || len(cloud.linkBodies) != puts || res.Files[v30[0]] != FileSuccess {
		t.Errorf("post: status %s, %+v, %d PUTs, file %s", cloud.stays[id].Status, res.Reservations, len(cloud.linkBodies)-puts, res.Files[v30[0]])
	}
	if !hasProblem(res.Problems, "cancelled in OPERA Cloud (cancellation OXI label 20) and active again in V5 (OXI label 30): reservation "+id+" reinstated") {
		t.Errorf("no reinstate warning: %v", res.Problems)
	}
	if j, _, _ := st.Get(ctx, store.EntityReservation, cancelledRID, store.StepReinstate); j.Status != store.Done || j.Label != 30 || j.DstID != id {
		t.Errorf("reinstate job %+v", j)
	}

	res = postStep(t, v30, opt, false)
	if len(cloud.reinstateBodies) != 1 || res.Reservations.Reinstated != 0 || len(cloud.linkBodies) != puts {
		t.Errorf("re-run: %d reinstates, %+v, %d PUTs", len(cloud.reinstateBodies), res.Reservations, len(cloud.linkBodies)-puts)
	}
	if p, _ := BuildPlan(ctx, v30, planOptions(opt)); len(requestsOf(p)) != 0 || p.Operations.Reinstates != 0 {
		t.Errorf("dry run after: %v, reinstates %d", requestsOf(p), p.Operations.Reinstates)
	}

	res = postStep(t, []string{resVersion(t, dir, "r40.xml", 40, false, "500.00")}, opt, false)
	if res.Reservations.Updated != 1 || len(cloud.reinstateBodies) != 1 || len(cloud.linkBodies) != puts+1 {
		t.Errorf("later change: %+v, %d reinstates, %d PUTs", res.Reservations, len(cloud.reinstateBodies), len(cloud.linkBodies)-puts)
	}
}

// TestReinstateThenUpdate: a reinstatement that also changed the booking is reinstated, then
// updated from the export, in one run.
func TestReinstateThenUpdate(t *testing.T) {
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	dir, id := cancelledInCloud(t, st, cloud)
	puts := len(cloud.linkBodies)
	res := postStep(t, []string{resVersion(t, dir, "r30.xml", 30, false, "500.00")}, reinstateOptions(t, st, cloud), false)
	if len(cloud.reinstateBodies) != 1 || res.Reservations.Updated != 1 || res.Reservations.Reinstated != 1 || len(cloud.linkBodies) != puts+1 || cloud.stays[id].Status != "Reserved" {
		t.Fatalf("%+v, %d reinstates, %d PUTs, status %s; %v", res.Reservations, len(cloud.reinstateBodies), len(cloud.linkBodies)-puts, cloud.stays[id].Status, res.Problems)
	}
	if !strings.Contains(cloud.linkBodies[puts], "500") {
		t.Errorf("update without the new amount: %.300s", cloud.linkBodies[puts])
	}
}

// TestReinstateNotNeeded: reinstated by hand in OPERA Cloud already: the status is read, nothing
// is sent, the reinstate job is done.
func TestReinstateNotNeeded(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	dir, id := cancelledInCloud(t, st, cloud)
	cloud.stays[id] = ohip.ReservationStay{Status: "Reserved"}
	res := postStep(t, []string{resVersion(t, dir, "r30.xml", 30, false, "")}, reinstateOptions(t, st, cloud), false)
	if len(cloud.reinstateBodies) != 0 || res.Reservations.Reinstated != 0 || res.Reservations.Skipped != 1 {
		t.Errorf("%+v, %d reinstates", res.Reservations, len(cloud.reinstateBodies))
	}
	if j, _, _ := st.Get(ctx, store.EntityReservation, cancelledRID, store.StepReinstate); j.Status != store.Done {
		t.Errorf("reinstate job %+v", j)
	}
}

// TestReinstateRefused: a refused reinstate fails its job (an open step, phase 21c), reports an
// error, sends no update and leaves the file Pending; the next run tries it again.
func TestReinstateRefused(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	dir, id := cancelledInCloud(t, st, cloud)
	cloud.reinstateErr = func(int) (error, bool) {
		return &ohip.HTTPError{Op: "putReinstateReservation", Status: 400, Detail: "No pricing schedule found"}, false
	}
	files := []string{resVersion(t, dir, "r30.xml", 30, false, "500.00")}
	puts := len(cloud.linkBodies)
	res := postStep(t, files, reinstateOptions(t, st, cloud), true)
	if cloud.stays[id].Status != "Cancelled" || len(cloud.linkBodies) != puts || res.Reservations.UpdateFailed != 1 || res.Files[files[0]] != FilePending {
		t.Errorf("%+v, status %s, %d PUTs, file %s", res.Reservations, cloud.stays[id].Status, len(cloud.linkBodies)-puts, res.Files[files[0]])
	}
	if !hasProblem(res.Problems, "not reinstated: putReinstateReservation: HTTP 400") || !hasProblem(res.Problems, "reinstate it in OPERA Cloud, then post again") {
		t.Errorf("no refusal error: %v", res.Problems)
	}
	if j, _, _ := st.Get(ctx, store.EntityReservation, cancelledRID, store.StepReinstate); j.Status != store.Failed {
		t.Errorf("reinstate job %+v", j)
	}

	cloud.reinstateErr = nil
	res = postStep(t, files, reinstateOptions(t, st, cloud), false)
	if cloud.stays[id].Status != "Reserved" || res.Reservations.Updated != 1 || len(cloud.reinstateBodies) != 2 {
		t.Errorf("next run: %+v, status %s, %d reinstates", res.Reservations, cloud.stays[id].Status, len(cloud.reinstateBodies))
	}
}

// TestReinstateOnlyWhatTheToolCancelled: a reservation Cancelled in OPERA Cloud with no done
// cancel job (cancelled by the hotel), or with cancellationSync off, is not reinstated: the update
// gate reports its status, as before 59f.
func TestReinstateOnlyWhatTheToolCancelled(t *testing.T) {
	t.Run("cancelled by the hotel", func(t *testing.T) {
		cloud := newFakeCloud()
		st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
		dir := t.TempDir()
		opt := reinstateOptions(t, st, cloud)
		postStep(t, []string{resVersion(t, dir, "r10.xml", 10, false, "")}, opt, false)
		cloud.stays[cloudID(t, st, cancelledRID)] = ohip.ReservationStay{Status: "Cancelled"}
		res := postStep(t, []string{resVersion(t, dir, "r30.xml", 30, false, "500.00")}, opt, true)
		if len(cloud.reinstateBodies) != 0 || !hasProblem(res.Problems, "status in OPERA Cloud is Cancelled") {
			t.Errorf("%d reinstates; %v", len(cloud.reinstateBodies), res.Problems)
		}
	})
	t.Run("cancellationSync off", func(t *testing.T) {
		cloud := newFakeCloud()
		st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
		dir, _ := cancelledInCloud(t, st, cloud)
		opt := reinstateOptions(t, st, cloud)
		opt.CancellationSync, opt.Reservation.CancellationSync = false, false
		res := postStep(t, []string{resVersion(t, dir, "r30.xml", 30, false, "500.00")}, opt, true)
		if len(cloud.reinstateBodies) != 0 || !hasProblem(res.Problems, "status in OPERA Cloud is Cancelled") {
			t.Errorf("%d reinstates; %v", len(cloud.reinstateBodies), res.Problems)
		}
		// Counted for the tick box with the switch off too, never planned.
		if p, _ := BuildPlan(context.Background(), []string{resVersion(t, dir, "r31.xml", 31, false, "500.00")}, planOptions(opt)); p.Operations.Reinstates != 1 || strings.Contains(strings.Join(requestsOf(p), ","), "putReinstateReservation") {
			t.Errorf("dry run, switch off: counted %d, planned %v", p.Operations.Reinstates, requestsOf(p))
		}
	})
}

// TestReinstateOlderExports: across runs, an active export older than the cancellation in OPERA
// Cloud and a cancellation older than the active version there both go to Ignore, nothing sent.
func TestReinstateOlderExports(t *testing.T) {
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	dir, id := cancelledInCloud(t, st, cloud)
	opt := reinstateOptions(t, st, cloud)

	older := []string{resVersion(t, dir, "r15.xml", 15, false, "500.00")}
	res := postStep(t, older, opt, false)
	if len(cloud.reinstateBodies) != 0 || res.Files[older[0]] != FileIgnore || !hasProblem(res.Problems, olderThanCancelProblem(15, 20, id)) {
		t.Errorf("active older than the cancel: %d reinstates, file %s; %v", len(cloud.reinstateBodies), res.Files[older[0]], res.Problems)
	}

	postStep(t, []string{resVersion(t, dir, "r30.xml", 30, false, "")}, opt, false) // reinstated (label 30)
	cancels := len(cloud.cancelBodies)
	stale := []string{resVersion(t, dir, "c25.xml", 25, true, "")}
	res = postStep(t, stale, opt, false)
	if len(cloud.cancelBodies) != cancels || res.Files[stale[0]] != FileIgnore || !hasProblem(res.Problems, olderCancelProblem(25, 30, id)) || cloud.stays[id].Status != "Reserved" {
		t.Errorf("cancel older than the reinstate: %d cancels, file %s, status %s; %v", len(cloud.cancelBodies)-cancels, res.Files[stale[0]], cloud.stays[id].Status, res.Problems)
	}
}

// TestCancelAfterReinstate: V5 cancels the reservation again after the reinstatement: the done
// cancel job is re-opened, the dry run plans the cancel, and the post cancels it.
func TestCancelAfterReinstate(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	dir, id := cancelledInCloud(t, st, cloud)
	opt := reinstateOptions(t, st, cloud)
	postStep(t, []string{resVersion(t, dir, "r30.xml", 30, false, "")}, opt, false)

	again := []string{resVersion(t, dir, "c40.xml", 40, true, "")}
	p, err := BuildPlan(ctx, again, planOptions(opt))
	if err != nil {
		t.Fatal(err)
	}
	if ops := strings.Join(requestsOf(p), ","); ops != "postCancelReservation" || p.Operations.Cancels != 1 {
		t.Errorf("dry run: %s, cancels %d", ops, p.Operations.Cancels)
	}
	res := postStep(t, again, opt, false)
	if *res.Cancels != (CancelCounts{Cancelled: 1}) || cloud.stays[id].Status != "Cancelled" || len(cloud.cancelBodies) != 2 {
		t.Errorf("%+v, status %s, %d cancels", res.Cancels, cloud.stays[id].Status, len(cloud.cancelBodies))
	}
	if j, _, _ := st.Get(ctx, store.EntityReservation, cancelledRID, store.StepCancel); j.Status != store.Done || j.Label != 40 {
		t.Errorf("cancel job %+v", j)
	}
	// And V5 reinstates it once more: the newest cancel (40) is the one to undo.
	res = postStep(t, []string{resVersion(t, dir, "r50.xml", 50, false, "")}, opt, false)
	if len(cloud.reinstateBodies) != 2 || cloud.stays[id].Status != "Reserved" || res.Reservations.Reinstated != 1 {
		t.Errorf("second reinstate: %d calls, status %s, %+v", len(cloud.reinstateBodies), cloud.stays[id].Status, res.Reservations)
	}
	var body map[string]any
	json.Unmarshal([]byte(strings.TrimPrefix(cloud.reinstateBodies[1], id+" ")), &body)
	if body["overrideRates"] != true || body["overrideInventory"] != true {
		t.Errorf("body %v", body)
	}
}
