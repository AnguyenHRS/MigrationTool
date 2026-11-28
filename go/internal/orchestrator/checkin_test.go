package orchestrator

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
)

// inHouseFile turns sample 30081651 (arrival 2026-06-13) into an in-house reservation in
// room 1209 (room "" leaves the room out).
func inHouseFile(t *testing.T, room string) []string {
	t.Helper()
	files := copyReservations(t, "30081651")
	b := strings.Replace(string(mustRead(t, files[0])), `reservationStatusType="RESERVED"`, `reservationStatusType="INHOUSE"`, 1)
	if room != "" {
		b = strings.Replace(b, "</RoomStay>", "<roomID>"+room+"</roomID></RoomStay>", 1)
	}
	if err := os.WriteFile(files[0], []byte(b), 0o644); err != nil {
		t.Fatal(err)
	}
	return files
}

func checkInOptions(t *testing.T, st *store.Store, cloud Cloud, businessDate string) PostOptions {
	o := postOptions(t, st, cloud)
	o.CheckIn = true
	o.Reservation.BusinessDate = businessDate
	return o
}

// TestCheckInFlagOff: acceptance check "flag off = no call".
func TestCheckInFlagOff(t *testing.T) {
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, err := Post(context.Background(), inHouseFile(t, "1209"), postOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if res.Reservations.Created != 1 || res.CheckIns != nil || cloud.stayReads != 1 || len(cloud.checkInBodies)+len(cloud.assignBodies) != 0 { // the one read is the confirmation number
		t.Errorf("%+v check-ins %+v, %d reads %d check-ins; %v", res.Reservations, res.CheckIns, cloud.stayReads, len(cloud.checkInBodies), errorsOf(res.Problems))
	}
}

// TestCheckIn: an in-house reservation arriving on the business date is created as Reserved
// with its room, then checked in once; a re-run makes no call, and a fresh store reads it in
// house and sends nothing.
func TestCheckIn(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	dir := t.TempDir()
	files := inHouseFile(t, "1209")
	st := openStore(t, filepath.Join(dir, "a", "store.db"))
	res, err := Post(ctx, files, checkInOptions(t, st, cloud, "2026-06-13"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Reservations.Created != 1 || *res.CheckIns != (CheckInCounts{Created: 1}) || len(cloud.assignBodies) != 0 || len(cloud.checkInBodies) != 1 {
		t.Fatalf("%+v check-ins %+v, %d assigns %d check-ins; %v", res.Reservations, res.CheckIns, len(cloud.assignBodies), len(cloud.checkInBodies), errorsOf(res.Problems))
	}
	if b := cloud.checkInBodies[0]; !strings.Contains(b, `"roomId":"1209"`) || !strings.Contains(b, `"ignoreWarnings":false`) {
		t.Errorf("check-in body %s", b)
	}
	if !strings.Contains(cloud.resBodies[0], `"reservationStatus":"Reserved"`) {
		t.Error("in-house reservation not created as Reserved")
	}

	reads := cloud.stayReads
	again, _ := Post(ctx, files, checkInOptions(t, st, cloud, "2026-06-13"))
	if *again.CheckIns != (CheckInCounts{Existing: 1}) || cloud.stayReads != reads || len(cloud.checkInBodies) != 1 {
		t.Errorf("re-run: %+v, %d reads, %d check-ins", again.CheckIns, cloud.stayReads-reads, len(cloud.checkInBodies))
	}

	fresh := openStore(t, filepath.Join(dir, "b", "store.db"))
	lost, _ := Post(ctx, files, checkInOptions(t, fresh, cloud, "2026-06-13"))
	if lost.Reservations.Matched != 1 || *lost.CheckIns != (CheckInCounts{Existing: 1}) || len(cloud.checkInBodies) != 1 {
		t.Errorf("fresh store: %+v %+v, %d check-ins", lost.Reservations, lost.CheckIns, len(cloud.checkInBodies))
	}
}

// TestCheckInOtherDate: OPERA Cloud checks in on the arrival day only; an in-house
// reservation arriving after the business date is reported and left Reserved, with no call.
func TestCheckInOtherDate(t *testing.T) {
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(context.Background(), inHouseFile(t, "1209"), checkInOptions(t, st, cloud, "2026-06-12"))
	if *res.CheckIns != (CheckInCounts{OtherDate: 1}) || cloud.stayReads != 1 || len(cloud.checkInBodies) != 0 || // the one read is the confirmation number
		!hasProblem(res.Problems, "arrival 2026-06-13 is not the business date 2026-06-12") {
		t.Errorf("%+v, %d reads %d check-ins; %v", res.CheckIns, cloud.stayReads, len(cloud.checkInBodies), res.Problems)
	}
}

// TestCheckInArrivedEarlier: an in-house reservation that arrived before the business date is
// posted from the business date and checked in (decisions.md 2026-10-23).
func TestCheckInArrivedEarlier(t *testing.T) {
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(context.Background(), inHouseFile(t, "1209"), checkInOptions(t, st, cloud, "2026-06-14"))
	if *res.CheckIns != (CheckInCounts{Created: 1}) || len(cloud.checkInBodies) != 1 || !strings.Contains(cloud.resBodies[0], `"arrivalDate":"2026-06-14"`) ||
		!hasProblem(res.Problems, "arrival moved from 2026-06-13 to the business date 2026-06-14") {
		t.Errorf("%+v, %d check-ins; %v", res.CheckIns, len(cloud.checkInBodies), res.Problems)
	}
}

// TestCheckInNoRoom: an in-house reservation without a V5 room is not checked in.
func TestCheckInNoRoom(t *testing.T) {
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(context.Background(), inHouseFile(t, ""), checkInOptions(t, st, cloud, "2026-06-13"))
	if *res.CheckIns != (CheckInCounts{Invalid: 1}) || len(cloud.checkInBodies) != 0 || !hasProblem(res.Problems, "has no room") {
		t.Errorf("%+v; %v", res.CheckIns, res.Problems)
	}
}

// TestCheckInRooms: a cloud reservation without a room gets the V5 room first; one in
// another room is not checked in.
func TestCheckInRooms(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name, cloudRoom string
		want            CheckInCounts
		assigns, checks int
	}{
		{"no room", "", CheckInCounts{Created: 1}, 1, 1},
		{"other room", "0815", CheckInCounts{Failed: 1}, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cloud := newFakeCloud()
			files := inHouseFile(t, "1209")
			st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
			Post(ctx, files, postOptions(t, st, cloud)) // created, not checked in
			id, _, _ := st.DstID(ctx, store.EntityReservation, "30081651")
			s := cloud.stays[id]
			s.Room = tc.cloudRoom
			cloud.stays[id] = s
			res, _ := Post(ctx, files, checkInOptions(t, st, cloud, "2026-06-13"))
			if *res.CheckIns != tc.want || len(cloud.assignBodies) != tc.assigns || len(cloud.checkInBodies) != tc.checks {
				t.Errorf("%+v, %d assigns %d check-ins; %v", res.CheckIns, len(cloud.assignBodies), len(cloud.checkInBodies), res.Problems)
			}
			if tc.assigns > 0 && !strings.Contains(cloud.assignBodies[0], `"roomId":"1209"`) {
				t.Errorf("assignment %s", cloud.assignBodies[0])
			}
		})
	}
}

// TestCheckInNotStored: OHIP answers success but the reservation stays Reserved: the read-back
// fails the job.
func TestCheckInNotStored(t *testing.T) {
	cloud := newFakeCloud()
	cloud.checkInDrop = true
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(context.Background(), inHouseFile(t, "1209"), checkInOptions(t, st, cloud, "2026-06-13"))
	if *res.CheckIns != (CheckInCounts{Failed: 1}) || !hasProblem(res.Problems, "check-in accepted by OHIP but reservation") {
		t.Errorf("%+v; %v", res.CheckIns, res.Problems)
	}
}

// TestCheckInLost: a check-in whose answer is lost is read on the next run and not sent again;
// a definite refusal (room not ready) fails the job.
func TestCheckInLost(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	cloud.checkInErr = func(int) (error, bool) { return errors.New("context deadline exceeded"), true }
	files := inHouseFile(t, "1209")
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(ctx, files, checkInOptions(t, st, cloud, "2026-06-13"))
	if *res.CheckIns != (CheckInCounts{Unfinished: 1}) {
		t.Fatalf("lost answer: %+v", res.CheckIns)
	}
	cloud.checkInErr = nil
	res, _ = Post(ctx, files, checkInOptions(t, st, cloud, "2026-06-13"))
	if *res.CheckIns != (CheckInCounts{Existing: 1}) || len(cloud.checkInBodies) != 1 {
		t.Errorf("after lost answer: %+v, %d check-ins", res.CheckIns, len(cloud.checkInBodies))
	}

	refused := newFakeCloud()
	refused.checkInErr = func(int) (error, bool) {
		return &ohip.HTTPError{Op: "postCheckIn", Status: 400, Detail: "room 1209 is dirty"}, false
	}
	st = openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ = Post(ctx, files, checkInOptions(t, st, refused, "2026-06-13"))
	if *res.CheckIns != (CheckInCounts{Failed: 1}) || !hasProblem(res.Problems, "room 1209 is dirty") {
		t.Errorf("refused: %+v; %v", res.CheckIns, res.Problems)
	}
}

// TestPostPastStay: an in-house reservation that departed by the business date is over
// (decisions.md 2026-10-25): no call, not even for its embedded guest (profiles are
// permanent), no check-in, counted Past, and its file is Ignore. The dry run agrees.
func TestPostPastStay(t *testing.T) {
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := inHouseFile(t, "1209") // 2026-06-13, 2 nights: departs 2026-06-15
	opt := checkInOptions(t, st, cloud, "2026-06-15")
	opt.CombineShares = true
	res, err := Post(context.Background(), files, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Reservations != (ResCounts{Past: 1}) || cloud.resSearches+cloud.resCreates+cloud.stayReads+cloud.creates != 0 ||
		*res.CheckIns != (CheckInCounts{}) || res.Files[files[0]] != FileIgnore || len(errorsOf(res.Problems)) != 0 || !hasProblem(res.Problems, "the stay is over") {
		t.Errorf("%+v check-ins %+v, files %v, %d profile creates; %v", res.Reservations, res.CheckIns, res.Files, cloud.creates, res.Problems)
	}
	plan, err := BuildPlan(context.Background(), files, Options{CreateEmbedded: true, Profile: opt.Profile, Reservation: opt.Reservation, Workers: 1})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Reservations != (Counts{Past: 1}) || plan.Profiles != (Counts{}) || len(plan.Requests) != 0 || !hasProblem(plan.Problems, "the stay is over") {
		t.Errorf("plan %+v profiles %+v, %d requests", plan.Reservations, plan.Profiles, len(plan.Requests))
	}
}

// TestPostPastAnyStatus: a stay that is over is Ignore whatever its V5 status: a reserved one
// (no arrival error) and a cancelled one (neither created nor cancelled, also when the cloud
// has it; its missing cancellation code not reported; user decision 2026-10-25).
func TestPostPastAnyStatus(t *testing.T) {
	for _, tc := range []struct {
		name string
		file func(t *testing.T) string
		opt  func(t *testing.T, st *store.Store, cloud Cloud) PostOptions
	}{
		{"reserved", func(t *testing.T) string { return copyReservations(t, "30081651")[0] }, postOptions},
		{"cancelled", func(t *testing.T) string { return cancelled(t, t.TempDir(), "c.xml", "") }, cancelOptions},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cloud := newFakeCloud()
			cloud.reservations = map[string]string{"77": cancelledRID} // posted by the original tool
			st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
			f := tc.file(t)
			opt := tc.opt(t, st, cloud)
			opt.Reservation.BusinessDate = "2026-06-15" // departs 2026-06-15
			res, err := Post(context.Background(), []string{f}, opt)
			if err != nil {
				t.Fatal(err)
			}
			if res.Reservations != (ResCounts{Past: 1}) || cloud.resSearches+cloud.resCreates+cloud.creates+len(cloud.cancelBodies) != 0 ||
				(res.Cancels != nil && *res.Cancels != (CancelCounts{})) || res.Files[f] != FileIgnore || len(errorsOf(res.Problems)) != 0 {
				t.Errorf("%+v cancels %+v, files %v; %v", res.Reservations, res.Cancels, res.Files, res.Problems)
			}
			plan, err := BuildPlan(context.Background(), []string{f}, Options{CreateEmbedded: true, Profile: opt.Profile, Reservation: opt.Reservation, Workers: 1})
			if err != nil {
				t.Fatal(err)
			}
			if plan.Reservations != (Counts{Past: 1}) || len(plan.Requests) != 0 || len(errorsOf(plan.Problems)) != 0 {
				t.Errorf("plan %+v, %d requests; %v", plan.Reservations, len(plan.Requests), plan.Problems)
			}
		})
	}
}

// TestCheckInForceAssignRoom (phase 46a): with forceAssignRoom on, a cloud reservation without a
// room gets the force body (every override flag, its cloud ID in reservationIdList) and the
// assignment is reported as a warning.
func TestCheckInForceAssignRoom(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	files := inHouseFile(t, "1209")
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	Post(ctx, files, postOptions(t, st, cloud)) // created, not checked in
	id, _, _ := st.DstID(ctx, store.EntityReservation, "30081651")
	s := cloud.stays[id]
	s.Room = ""
	cloud.stays[id] = s
	o := checkInOptions(t, st, cloud, "2026-06-13")
	o.ForceAssignRoom = true
	res, _ := Post(ctx, files, o)
	if *res.CheckIns != (CheckInCounts{Created: 1}) || len(cloud.assignBodies) != 1 {
		t.Fatalf("%+v, %d assigns; %v", res.CheckIns, len(cloud.assignBodies), res.Problems)
	}
	for _, want := range []string{`"roomId":"1209"`, `"dirtyRoom":true`, `"includeDepartureRooms":true`, `"id":"` + id + `"`} {
		if !strings.Contains(cloud.assignBodies[0], want) {
			t.Errorf("assignment lacks %s: %s", want, cloud.assignBodies[0])
		}
	}
	if !hasProblem(res.Problems, "assigned with forceAssignRoom on") {
		t.Errorf("forced assignment not reported: %v", res.Problems)
	}
}

// TestCheckInIgnoreWarnings: with checkInIgnoreWarnings on, postCheckIn is sent with
// ignoreWarnings true (the Oracle samples' body) and the check-in is reported as a warning.
func TestCheckInIgnoreWarnings(t *testing.T) {
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	o := checkInOptions(t, st, cloud, "2026-06-13")
	o.CheckInIgnoreWarnings = true
	res, err := Post(context.Background(), inHouseFile(t, "1209"), o)
	if err != nil {
		t.Fatal(err)
	}
	if *res.CheckIns != (CheckInCounts{Created: 1}) || len(cloud.checkInBodies) != 1 {
		t.Fatalf("check-ins %+v, %d bodies; %v", res.CheckIns, len(cloud.checkInBodies), errorsOf(res.Problems))
	}
	if b := cloud.checkInBodies[0]; !strings.Contains(b, `"ignoreWarnings":true`) || !strings.Contains(b, `"roomId":"1209"`) {
		t.Errorf("check-in body %s", b)
	}
	found := false
	for _, p := range res.Problems {
		found = found || (p.Severity == "warning" && strings.Contains(p.Problem, "checkInIgnoreWarnings on"))
	}
	if !found {
		t.Error("check-in with ignored warnings not reported")
	}
}
