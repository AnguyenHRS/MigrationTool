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
