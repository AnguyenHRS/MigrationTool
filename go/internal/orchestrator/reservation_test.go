package orchestrator

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
)

// copyReservations copies sample reservations to a temp folder, so a test can change one.
func copyReservations(t *testing.T, ids ...string) []string {
	t.Helper()
	dir := t.TempDir()
	var files []string
	for _, id := range ids {
		f := filepath.Join(dir, id+".xml")
		os.WriteFile(f, mustRead(t, filepath.Join(testdata, "samples", "reservation", id+".xml")), 0o644)
		files = append(files, f)
	}
	return files
}

// TestPostReservationsNoDuplicates: acceptance check "re-run creates no duplicates" for
// reservations. All samples: profiles first, then every reservation once (5 route to a payee
// known only by ID and wait, as in the dry run); a re-run with the store makes no call; a
// fresh store finds each reservation by its PMSID.
func TestPostReservationsNoDuplicates(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	files := sampleFiles(t)
	dir := t.TempDir()

	st := openStore(t, filepath.Join(dir, "a", "store.db"))
	first, err := Post(ctx, files, postOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	r := first.Reservations
	if r != (ResCounts{Created: 35, Waiting: 5}) || cloud.resCreates != 35 || len(cloud.reservations) != 35 {
		t.Fatalf("first run %+v, %d creates; problems %v", r, cloud.resCreates, errorsOf(first.Problems))
	}
	for _, b := range cloud.resBodies {
		if strings.Contains(b, "{{") {
			t.Errorf("a body still holds a placeholder: %.200s", b[strings.Index(b, "{{"):])
		}
		if strings.Contains(b, "outing") {
			t.Error("a create body carries routing")
		}
	}

	routes := cloud.routePosts
	if first.Routing != (ARCounts{Created: 35}) || routes < 35 || len(cloud.routing) != 35 {
		t.Errorf("routing %+v, %d posts on %d reservations", first.Routing, routes, len(cloud.routing))
	}

	searches := cloud.resSearches
	again, err := Post(ctx, files, postOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if again.Reservations != (ResCounts{Skipped: 35, Waiting: 5}) || cloud.resCreates != 35 || cloud.resSearches != searches {
		t.Errorf("re-run %+v: %d creates, %d new searches", again.Reservations, cloud.resCreates, cloud.resSearches-searches)
	}
	if again.Routing != (ARCounts{Existing: 35}) || cloud.routePosts != routes {
		t.Errorf("re-run routing %+v, %d new posts", again.Routing, cloud.routePosts-routes)
	}

	fresh := openStore(t, filepath.Join(dir, "b", "store.db"))
	lost, err := Post(ctx, files, postOptions(t, fresh, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if lost.Reservations != (ResCounts{Matched: 35, Waiting: 5}) || cloud.resCreates != 35 {
		t.Errorf("fresh store %+v: %d creates", lost.Reservations, cloud.resCreates)
	}
	if lost.Routing != (ARCounts{Existing: 35}) || cloud.routePosts != routes {
		t.Errorf("fresh store routing %+v, %d new posts", lost.Routing, cloud.routePosts-routes)
	}
	if id, ok, _ := fresh.DstID(ctx, store.EntityReservation, "29525401"); !ok || cloud.reservations[id] != "29525401" {
		t.Errorf("29525401 matched to %q", id)
	}
}

// TestPostReservationProfileIDs: the body references the cloud IDs of its profiles.
func TestPostReservationProfileIDs(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, err := Post(ctx, copyReservations(t, "29525401"), postOptions(t, st, cloud))
	if err != nil || res.Reservations.Created != 1 {
		t.Fatalf("%v %+v %v", err, res.Reservations, errorsOf(res.Problems))
	}
	for _, v5 := range []string{"17250969", "12963"} {
		id, ok, _ := st.DstID(ctx, store.EntityProfile, v5)
		if !ok || !strings.Contains(cloud.resBodies[0], `"id":"`+id+`"`) {
			t.Errorf("profile %s (cloud %q) not referenced", v5, id)
		}
	}
}

// TestPostReservationTokens: hard rule 2. The request holds the provider token in place of
// the placeholder; problems, the store and the error texts never do.
func TestPostReservationTokens(t *testing.T) {
	ctx := context.Background()
	const tok = "tok_9f8e7d6c5b4a"
	cloud := newFakeCloud()
	cloud.resErr = func(int) (error, bool) {
		return &ohip.HTTPError{Op: "postReservation", Status: 400, Detail: "Invalid card " + tok}, false
	}
	dbPath := filepath.Join(t.TempDir(), "store.db")
	st := openStore(t, dbPath)
	opt := postOptions(t, st, cloud)
	opt.Reservation.HasToken = func(rid, last4 string) bool { return rid == "29525401" && last4 == "1799" }
	opt.Token = func(rid, last4 string) (string, bool) { return tok, rid == "29525401" && last4 == "1799" }
	res, err := Post(ctx, copyReservations(t, "29525401"), opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Reservations.Failed != 1 || len(cloud.resBodies) != 1 {
		t.Fatalf("%+v %v", res.Reservations, errorsOf(res.Problems))
	}
	if b := cloud.resBodies[0]; !strings.Contains(b, `"cardNumber":"`+tok+`"`) || strings.Contains(b, "{{token") {
		t.Errorf("request card not swapped")
	}
	for _, i := range res.Problems {
		if strings.Contains(i.Problem, tok) {
			t.Errorf("problem holds the token: %s", i.Problem)
		}
	}
	j, _, _ := st.Get(ctx, store.EntityReservation, "29525401", store.StepCreate)
	if strings.Contains(j.LastError, tok) || !strings.Contains(j.LastError, "[redacted]") {
		t.Errorf("last error %q", j.LastError)
	}
	st.Close()
	if db, _ := os.ReadFile(dbPath); strings.Contains(string(db), tok) {
		t.Error("store file holds the token")
	}
}

// TestPostReservationTokenMissing: a card kept in the body without a token is never sent.
func TestPostReservationTokenMissing(t *testing.T) {
	cloud := newFakeCloud()
	opt := postOptions(t, openStore(t, filepath.Join(t.TempDir(), "store.db")), cloud)
	opt.Reservation.HasToken = func(string, string) bool { return true }
	res, _ := Post(context.Background(), copyReservations(t, "29525401"), opt)
	if res.Reservations.Invalid != 1 || cloud.resCreates != 0 || !hasProblem(res.Problems, "no token for the card ending 1799") {
		t.Errorf("%+v, %d creates", res.Reservations, cloud.resCreates)
	}
}

// TestPostReservationLostAnswer: a lost answer is verified by PMSID, not sent again; with
// nothing found twice the job stays inflight, created once in the run (phase 32k), and the next
// run searches before creating.
func TestPostReservationLostAnswer(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	cloud.resErr = func(n int) (error, bool) { return &ohip.HTTPError{Op: "postReservation", Status: 502}, n == 1 }
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(ctx, copyReservations(t, "29525401"), postOptions(t, st, cloud))
	j, _, _ := st.Get(ctx, store.EntityReservation, "29525401", store.StepCreate)
	if res.Reservations.Created != 1 || cloud.resCreates != 1 || len(cloud.reservations) != 1 || j.Status != store.Done || j.Attempt != 2 {
		t.Errorf("lost answer %+v, %d creates, job %+v", res.Reservations, cloud.resCreates, j)
	}

	cloud = newFakeCloud()
	cloud.resErr = func(int) (error, bool) { return errors.New("context deadline exceeded"), false }
	st = openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := copyReservations(t, "29525401")
	res, _ = Post(ctx, files, postOptions(t, st, cloud))
	j, _, _ = st.Get(ctx, store.EntityReservation, "29525401", store.StepCreate)
	if res.Reservations.Unfinished != 1 || cloud.resCreates != 1 || j.NextAction() != store.ActionVerifyThenCreate {
		t.Fatalf("unknown %+v, %d creates, job %+v", res.Reservations, cloud.resCreates, j)
	}
	cloud.resErr = nil
	searches := cloud.resSearches
	res, _ = Post(ctx, files, postOptions(t, st, cloud))
	if res.Reservations.Created != 1 || cloud.resCreates != 2 || cloud.resSearches != searches+1 || len(cloud.reservations) != 1 {
		t.Errorf("resume %+v, %d creates", res.Reservations, cloud.resCreates)
	}
}

// TestPostReservationRejectedAndAmbiguous: a 4xx fails the job and a re-run sends it again;
// a re-run that finds it in the cloud (by PMSID) records it done and creates nothing; two cloud
// reservations with the PMSID are an error, nothing is created.
func TestPostReservationRejectedAndAmbiguous(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	cloud.resErr = func(int) (error, bool) {
		return &ohip.HTTPError{Op: "postReservation", Status: 400, Detail: "There are not enough rooms available"}, false
	}
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := copyReservations(t, "29525401")
	res, _ := Post(ctx, files, postOptions(t, st, cloud))
	if res.Reservations.Failed != 1 || cloud.resCreates != 1 || !hasProblem(res.Problems, "not enough rooms") {
		t.Fatalf("%+v %v", res.Reservations, errorsOf(res.Problems))
	}
	res, _ = Post(ctx, files, postOptions(t, st, cloud))
	if res.Reservations.Failed != 1 || cloud.resCreates != 2 {
		t.Errorf("unchanged re-run %+v, %d creates", res.Reservations, cloud.resCreates)
	}
	cloud.reservations["R9"] = "29525401" // made in OPERA Cloud meanwhile
	res, _ = Post(ctx, files, postOptions(t, st, cloud))
	if j, _, _ := st.Get(ctx, store.EntityReservation, "29525401", store.StepCreate); res.Reservations.Matched != 1 || cloud.resCreates != 2 || j.Status != store.Done || j.DstID != "R9" {
		t.Errorf("found in the cloud %+v, %d creates, job %+v", res.Reservations, cloud.resCreates, j)
	}

	cloud = newFakeCloud()
	cloud.reservations["1"], cloud.reservations["2"] = "29525401", "29525401"
	st = openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ = Post(ctx, copyReservations(t, "29525401"), postOptions(t, st, cloud))
	if res.Reservations.Failed != 1 || cloud.resCreates != 0 || !hasProblem(res.Problems, "2 cloud reservations carry PMSID 29525401") {
		t.Errorf("ambiguous %+v %v", res.Reservations, errorsOf(res.Problems))
	}
}

// TestPostReservationWaits: a reservation whose profiles have no cloud ID waits, without a
// call; once the profiles are done it is released and created.
func TestPostReservationWaits(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	cloud.createErr = func(int) (error, bool) { return errors.New("context deadline exceeded"), false }
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := copyReservations(t, "29525401")
	opt := postOptions(t, st, cloud)
	opt.VerifyDelays = []time.Duration{}
	res, _ := Post(ctx, files, opt)
	j, _, _ := st.Get(ctx, store.EntityReservation, "29525401", store.StepCreate)
	if res.Reservations != (ResCounts{Waiting: 1}) || cloud.resSearches+cloud.resCreates != 0 || j.Status != store.Waiting || j.WaitingOn != "12963,17250969" {
		t.Fatalf("%+v, job %+v", res.Reservations, j)
	}
	cloud.createErr = nil
	res, _ = Post(ctx, files, opt)
	if res.Reservations != (ResCounts{Created: 1}) || cloud.resCreates != 1 {
		t.Errorf("after profiles %+v %v", res.Reservations, errorsOf(res.Problems))
	}
}

// TestPostReservationDuplicateFile: two files with one V5 reservation ID post it once; the
// other is an older message of it (phase 18e: same label, the file name decides).
func TestPostReservationDuplicateFile(t *testing.T) {
	cloud := newFakeCloud()
	files := copyReservations(t, "29525401")
	dup := filepath.Join(t.TempDir(), "copy.xml")
	os.WriteFile(dup, mustRead(t, files[0]), 0o644)
	res, _ := Post(context.Background(), append(files, dup), postOptions(t, openStore(t, filepath.Join(t.TempDir(), "store.db")), cloud))
	if res.Reservations.Created != 1 || res.Reservations.Superseded != 1 || res.Reservations.Invalid != 0 || cloud.resCreates != 1 {
		t.Errorf("%+v, %d creates", res.Reservations, cloud.resCreates)
	}
}

// TestPostReservationRecordLocked: OPERA's "being changed by another user" is tried again
// after a pause (nothing was created), not recorded as a failure. Seen on UAT for two
// reservations of one guest posted at the same moment.
func TestPostReservationRecordLocked(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	cloud.resErr = func(n int) (error, bool) {
		if n == 1 {
			return &ohip.HTTPError{Op: "postReservation", Status: 400, Detail: "This Reservation or the guest profile is being changed by another user; OPERAWS-GEN00041"}, false
		}
		return nil, false
	}
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(ctx, copyReservations(t, "30081651", "30081652"), postOptions(t, st, cloud))
	if res.Reservations != (ResCounts{Created: 2}) || cloud.resCreates != 3 || len(cloud.reservations) != 2 {
		t.Errorf("%+v, %d creates; %v", res.Reservations, cloud.resCreates, errorsOf(res.Problems))
	}
}

// TestPostRouting: routing is posted after the create, one request per payee + folio window
// with the cloud IDs of the reservation and the payee; a lost answer is not sent again (the
// reservation's routing is read first); a rejection fails the routing step only.
func TestPostRouting(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	cloud.routeErr = func(n int) (error, bool) { return errors.New("context deadline exceeded"), true }
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := copyReservations(t, "29525401")
	res, _ := Post(ctx, files, postOptions(t, st, cloud))
	resID, _, _ := st.DstID(ctx, store.EntityReservation, "29525401")
	agent, _, _ := st.DstID(ctx, store.EntityProfile, "12963")
	want := []ohip.RoutedFolio{{PayeeID: agent, Window: 2}}
	if res.Reservations.Created != 1 || res.Routing != (ARCounts{Unfinished: 1}) || cloud.routePosts != 1 || !slices.Equal(cloud.routing[resID], want) {
		t.Fatalf("lost answer: %+v %+v, %d posts, routing %v", res.Reservations, res.Routing, cloud.routePosts, cloud.routing[resID])
	}
	cloud.routeErr = nil
	res, _ = Post(ctx, files, postOptions(t, st, cloud))
	j, _, _ := st.Get(ctx, store.EntityReservation, "29525401", store.StepRouting)
	if res.Routing != (ARCounts{Existing: 1}) || cloud.routePosts != 1 || j.Status != store.Done {
		t.Errorf("after lost answer: %+v, %d posts, job %+v", res.Routing, cloud.routePosts, j)
	}

	cloud = newFakeCloud()
	cloud.routeErr = func(int) (error, bool) {
		return &ohip.HTTPError{Op: "postRoutingInstructions", Status: 400, Detail: "Room Routing requires Transaction or Routing Codes"}, false
	}
	st = openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ = Post(ctx, copyReservations(t, "29525401"), postOptions(t, st, cloud))
	if res.Reservations.Created != 1 || res.Routing != (ARCounts{Failed: 1}) || !hasProblem(res.Problems, "Routing Codes") {
		t.Errorf("rejected: %+v %+v %v", res.Reservations, res.Routing, errorsOf(res.Problems))
	}
}

// withRoomRouting copies samples 30081651 (routed) and 29525401 (the target) and makes the
// first route RB to the second for its whole stay (phase 17l).
func withRoomRouting(t *testing.T) []string {
	t.Helper()
	files := copyReservations(t, "30081651", "29525401")
	raw := string(mustRead(t, files[0]))
	rr := "<RouteToReservations><RouteToReservation code=\"RB\"><reservationID>29525401</reservationID><mfConfirmationLegNo>1</mfConfirmationLegNo>" +
		"<creditLimit>0</creditLimit><compCovers>0</compCovers><routingPercent>0</routingPercent>" +
		"<day1>1</day1><day2>1</day2><day3>1</day3><day4>1</day4><day5>1</day5><day6>1</day6><day7>1</day7>" +
		"</RouteToReservation></RouteToReservations></RoomStay>"
	if !strings.Contains(raw, "</RoomStay>") {
		t.Fatal("sample has no room stay")
	}
	os.WriteFile(files[0], []byte(strings.Replace(raw, "</RoomStay>", rr, 1)), 0o644)
	return files
}

// TestPostRoomRouting (phase 17l): after both reservations are created the routed one gets a
// room routing to the target with the target's cloud ID and guest; a re-run sends nothing; a
// target not in the run waits; a routing accepted but not stored fails on the read-back.
func TestPostRoomRouting(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := withRoomRouting(t)
	res, err := Post(ctx, files, postOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	routed, _, _ := st.DstID(ctx, store.EntityReservation, "30081651")
	target, _, _ := st.DstID(ctx, store.EntityReservation, "29525401")
	if res.Reservations.Created != 2 || res.RoomRouting == nil || *res.RoomRouting != (RoomRoutingCounts{Created: 1}) ||
		!slices.Contains(cloud.routing[routed], ohip.RoutedFolio{ToReservation: target}) || len(cloud.roomRoutingBodies) != 1 {
		t.Fatalf("first run: %+v %+v, routing %v; problems %v", res.Reservations, res.RoomRouting, cloud.routing[routed], errorsOf(res.Problems))
	}
	if b := cloud.roomRoutingBodies[0]; strings.Contains(b, "{{") || !strings.Contains(b, `"guestNameId":{"id":"`+cloud.stays[target].Guest+`"`) {
		t.Errorf("room routing body: %s", b)
	}
	again, _ := Post(ctx, files, postOptions(t, st, cloud))
	if again.RoomRouting == nil || *again.RoomRouting != (RoomRoutingCounts{Existing: 1}) || len(cloud.roomRoutingBodies) != 1 {
		t.Errorf("re-run: %+v, %d bodies", again.RoomRouting, len(cloud.roomRoutingBodies))
	}

	// The target is not in the run nor in the store: the routing waits.
	cloud = newFakeCloud()
	st = openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ = Post(ctx, files[:1], postOptions(t, st, cloud))
	if res.Reservations.Created != 1 || res.RoomRouting == nil || *res.RoomRouting != (RoomRoutingCounts{Waiting: 1}) || len(cloud.roomRoutingBodies) != 0 ||
		!hasProblem(res.Problems, "waits until it is posted") {
		t.Errorf("target missing: %+v %+v", res.Reservations, res.RoomRouting)
	}

	// Accepted but not stored, as UAT did with other routing: a failure, never "done".
	cloud = newFakeCloud()
	cloud.routeDrop = true
	st = openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ = Post(ctx, files, postOptions(t, st, cloud))
	j, _, _ := st.Get(ctx, store.EntityReservation, "30081651", store.StepRoomRouting)
	if res.RoomRouting == nil || res.RoomRouting.Failed != 1 || j.Status != store.Failed || !hasProblem(res.Problems, "accepted by OHIP but is not on") {
		t.Errorf("dropped: %+v, job %+v", res.RoomRouting, j)
	}
}

// withFixedCharge is a copy of sample 29525401 (2026-05-29, 3 nights) with one V5 fixed
// charge: transaction 1034 (in mapping/), 100 a night for the first two nights.
func withFixedCharge(t *testing.T) []string {
	t.Helper()
	files := copyReservations(t, "29525401")
	raw := string(mustRead(t, files[0]))
	fc := "<ReservationFixedCharges><ReservationFixedCharge><transactionCode>1034</transactionCode><quantity>1</quantity>" +
		"<price>100</price><frequency>D</frequency><beginDate>2026-05-29</beginDate><endDate>2026-05-30</endDate>" +
		"</ReservationFixedCharge></ReservationFixedCharges></RoomStay>"
	if !strings.Contains(raw, "</RoomStay>") {
		t.Fatal("sample has no room stay")
	}
	os.WriteFile(files[0], []byte(strings.Replace(raw, "</RoomStay>", fc, 1)), 0o644)
	return files
}

// TestPostFixedCharges: the fixed charge is posted after the create; a lost answer is not sent
// again (the reservation's fixed charges are read first); a re-run sends nothing; a rejection
// fails the fixed-charge step only; a charge accepted but not stored fails on the read-back.
func TestPostFixedCharges(t *testing.T) {
	ctx := context.Background()
	want := ohip.FixedChargeKey{Code: "1034", Start: "2026-05-29", End: "2026-05-30", Frequency: "D", Amount: 100}

	cloud := newFakeCloud()
	cloud.fixedErr = func(n int) (error, bool) { return errors.New("context deadline exceeded"), true }
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := withFixedCharge(t)
	res, _ := Post(ctx, files, postOptions(t, st, cloud))
	resID, _, _ := st.DstID(ctx, store.EntityReservation, "29525401")
	if res.Reservations.Created != 1 || res.FixedCharges == nil || *res.FixedCharges != (ARCounts{Unfinished: 1}) || cloud.fixedPosts != 1 || !slices.Equal(cloud.fixed[resID], []ohip.FixedChargeKey{want}) {
		t.Fatalf("lost answer: %+v %+v, %d posts, charges %v", res.Reservations, res.FixedCharges, cloud.fixedPosts, cloud.fixed[resID])
	}
	cloud.fixedErr = nil
	res, _ = Post(ctx, files, postOptions(t, st, cloud))
	j, _, _ := st.Get(ctx, store.EntityReservation, "29525401", store.StepFixedCharges)
	if *res.FixedCharges != (ARCounts{Existing: 1}) || cloud.fixedPosts != 1 || j.Status != store.Done || j.DstID != resID {
		t.Errorf("after lost answer: %+v, %d posts, job %+v", res.FixedCharges, cloud.fixedPosts, j)
	}
	res, _ = Post(ctx, files, postOptions(t, st, cloud))
	if *res.FixedCharges != (ARCounts{Existing: 1}) || cloud.fixedPosts != 1 {
		t.Errorf("re-run: %+v, %d posts", res.FixedCharges, cloud.fixedPosts)
	}

	cloud = newFakeCloud()
	cloud.fixedErr = func(int) (error, bool) {
		return &ohip.HTTPError{Op: "postFixedCharges", Status: 400, Detail: "Invalid transaction code"}, false
	}
	st = openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ = Post(ctx, withFixedCharge(t), postOptions(t, st, cloud))
	if res.Reservations.Created != 1 || *res.FixedCharges != (ARCounts{Failed: 1}) || !hasProblem(res.Problems, "Invalid transaction code") {
		t.Errorf("rejected: %+v %+v %v", res.Reservations, res.FixedCharges, errorsOf(res.Problems))
	}

	cloud = newFakeCloud()
	cloud.fixedDrop = true
	st = openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ = Post(ctx, withFixedCharge(t), postOptions(t, st, cloud))
	if *res.FixedCharges != (ARCounts{Failed: 1}) || !hasProblem(res.Problems, "accepted by OHIP but is not on reservation") {
		t.Errorf("not stored: %+v %v", res.FixedCharges, errorsOf(res.Problems))
	}

	// Without fixed charges the summary has none.
	cloud = newFakeCloud()
	st = openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ = Post(ctx, copyReservations(t, "29525401"), postOptions(t, st, cloud))
	if res.FixedCharges != nil || cloud.fixedPosts != 0 {
		t.Errorf("no fixed charges: %+v, %d posts", res.FixedCharges, cloud.fixedPosts)
	}
}

// TestPostFixedChargesTwice: V5 has the same fixed charge twice. The answer to the first post is
// lost (stored), so the run stops; the next run finds one copy in the cloud and posts only the
// second (counted one for one, not "the charge is there"); a third run sends nothing.
func TestPostFixedChargesTwice(t *testing.T) {
	ctx := context.Background()
	want := ohip.FixedChargeKey{Code: "1034", Start: "2026-05-29", End: "2026-05-30", Frequency: "D", Amount: 100}
	files := withFixedCharge(t)
	one := "<ReservationFixedCharge><transactionCode>1034</transactionCode><quantity>1</quantity>" +
		"<price>100</price><frequency>D</frequency><beginDate>2026-05-29</beginDate><endDate>2026-05-30</endDate></ReservationFixedCharge>"
	changeFile(t, files[0], "</ReservationFixedCharges>", one+"</ReservationFixedCharges>")

	cloud := newFakeCloud()
	cloud.fixedErr = func(n int) (error, bool) {
		if n == 1 {
			return errors.New("context deadline exceeded"), true
		}
		return nil, false
	}
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(ctx, files, postOptions(t, st, cloud))
	resID, _, _ := st.DstID(ctx, store.EntityReservation, "29525401")
	if *res.FixedCharges != (ARCounts{Unfinished: 1}) || cloud.fixedPosts != 1 {
		t.Fatalf("lost answer: %+v, %d posts", res.FixedCharges, cloud.fixedPosts)
	}
	res, _ = Post(ctx, files, postOptions(t, st, cloud))
	if *res.FixedCharges != (ARCounts{Created: 1}) || cloud.fixedPosts != 2 || !slices.Equal(cloud.fixed[resID], []ohip.FixedChargeKey{want, want}) {
		t.Fatalf("after lost answer: %+v, %d posts, charges %v; %v", res.FixedCharges, cloud.fixedPosts, cloud.fixed[resID], errorsOf(res.Problems))
	}
	res, _ = Post(ctx, files, postOptions(t, st, cloud))
	if *res.FixedCharges != (ARCounts{Existing: 1}) || cloud.fixedPosts != 2 {
		t.Errorf("re-run: %+v, %d posts", res.FixedCharges, cloud.fixedPosts)
	}
}

// TestPostWaitsForItems: sample 30241901 takes inventory item BBC on 2026-05-31 and 06-01. A
// short or unsellable item makes the reservation wait (nothing sent) until a run finds it
// available; two reservations competing for the last one get it in turn, never both.
func TestPostWaitsForItems(t *testing.T) {
	ctx := context.Background()
	stock := func(n int) map[string]map[string]int {
		return map[string]map[string]int{"BBC": {"2026-05-31": n, "2026-06-01": n}}
	}

	cloud := newFakeCloud()
	cloud.items = stock(1)
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(ctx, copyReservations(t, "30241901"), postOptions(t, st, cloud))
	if res.Reservations.Created != 1 || cloud.items["BBC"]["2026-06-01"] != 0 || cloud.itemReads != 1 {
		t.Fatalf("available: %+v, stock %v, %d reads; %v", res.Reservations, cloud.items, cloud.itemReads, errorsOf(res.Problems))
	}

	cloud = newFakeCloud()
	cloud.items = map[string]map[string]int{"BBC": {"2026-05-31": 1, "2026-06-01": 0}}
	st = openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := copyReservations(t, "30241901")
	res, _ = Post(ctx, files, postOptions(t, st, cloud))
	j, _, _ := st.Get(ctx, store.EntityReservation, "30241901", store.StepCreate)
	if res.Reservations != (ResCounts{Waiting: 1}) || cloud.resCreates != 0 || j.Status != store.Waiting || !strings.Contains(j.WaitingOn, "item:BBC") ||
		!hasProblem(res.Problems, "2026-06-01: 1 needed, 0 available") {
		t.Fatalf("short: %+v, %d creates, job %+v; %v", res.Reservations, cloud.resCreates, j, res.Problems)
	}
	cloud.items = stock(1) // the hotel freed one
	res, _ = Post(ctx, files, postOptions(t, st, cloud))
	if res.Reservations.Created != 1 || cloud.resCreates != 1 {
		t.Errorf("after stock came back: %+v, %d creates; %v", res.Reservations, cloud.resCreates, errorsOf(res.Problems))
	}

	cloud = newFakeCloud()
	cloud.items = map[string]map[string]int{} // BBC not sellable on reservations
	st = openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ = Post(ctx, copyReservations(t, "30241901"), postOptions(t, st, cloud))
	if res.Reservations != (ResCounts{Waiting: 1}) || !hasProblem(res.Problems, "not sellable on reservations") {
		t.Errorf("not sellable: %+v %v", res.Reservations, res.Problems)
	}

	// Two bookings, one BBC left: the lock makes the second see the first one's count.
	cloud = newFakeCloud()
	cloud.items = stock(1)
	st = openStore(t, filepath.Join(t.TempDir(), "store.db"))
	two := copyReservations(t, "30241901")
	other := filepath.Join(filepath.Dir(two[0]), "30241999.xml")
	os.WriteFile(other, []byte(strings.ReplaceAll(string(mustRead(t, two[0])), "30241901", "30241999")), 0o644)
	res, _ = Post(ctx, append(two, other), postOptions(t, st, cloud))
	if res.Reservations != (ResCounts{Created: 1, Waiting: 1}) || cloud.resCreates != 1 || cloud.items["BBC"]["2026-05-31"] != 0 {
		t.Errorf("competing: %+v, %d creates, stock %v; %v", res.Reservations, cloud.resCreates, cloud.items, errorsOf(res.Problems))
	}
}

// withKeywordMapping maps the V5 keyword type KEY to V5MIG for the test only (the shared
// mapping/ leaves KeywordTypesMapping empty).
func withKeywordMapping(t *testing.T, o PostOptions) PostOptions {
	t.Helper()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, mapping.KeywordTypeFile+".json"), []byte(`{"defaultValue": "DEFAULT", "migrateAsIs": false, "collection": {"V5MIG": ["KEY"]}}`), 0o644)
	extra, err := mapping.Load(dir)
	if err != nil || len(extra.Problems) > 0 {
		t.Fatal(err, extra.Problems)
	}
	set := &mapping.Set{Files: map[string]*mapping.File{}}
	for k, v := range o.Profile.Resolver.Mapping.Files {
		set.Files[k] = v
	}
	set.Files[mapping.KeywordTypeFile] = extra.Files[mapping.KeywordTypeFile]
	o.Profile.Resolver.Mapping = set
	return o
}

// TestPostKeywords (phase 17e): the Agoda agent (12963, embedded in 28486651) has keyword
// KEY=AGO...; it is added with one putProfile after the create; a lost answer is read, not sent
// again; a re-run sends nothing; a keyword answered 200 but not stored fails on the read-back.
func TestPostKeywords(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	cloud.kwErr = func(int) (error, bool) { return errors.New("context deadline exceeded"), true }
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := copyReservations(t, "28486651")
	res, _ := Post(ctx, files, withKeywordMapping(t, postOptions(t, st, cloud)))
	agent, _, _ := st.DstID(ctx, store.EntityProfile, "12963")
	if res.Keywords == nil || *res.Keywords != (ARCounts{Unfinished: 1}) || cloud.kwPuts != 1 || len(cloud.keywords[agent]) != 1 || cloud.keywords[agent][0].Type != "V5MIG" {
		t.Fatalf("lost answer: %+v, %d puts, keywords %v; %v", res.Keywords, cloud.kwPuts, cloud.keywords, errorsOf(res.Problems))
	}
	cloud.kwErr = nil
	res, _ = Post(ctx, files, withKeywordMapping(t, postOptions(t, st, cloud)))
	j, _, _ := st.Get(ctx, store.EntityProfile, "12963", store.StepKeywords)
	if *res.Keywords != (ARCounts{Existing: 1}) || cloud.kwPuts != 1 || j.Status != store.Done || j.DstID != agent {
		t.Errorf("after lost answer: %+v, %d puts, job %+v", res.Keywords, cloud.kwPuts, j)
	}
	res, _ = Post(ctx, files, withKeywordMapping(t, postOptions(t, st, cloud)))
	if *res.Keywords != (ARCounts{Existing: 1}) || cloud.kwPuts != 1 {
		t.Errorf("re-run: %+v, %d puts", res.Keywords, cloud.kwPuts)
	}

	cloud = newFakeCloud()
	cloud.kwDrop = true
	st = openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ = Post(ctx, copyReservations(t, "28486651"), withKeywordMapping(t, postOptions(t, st, cloud)))
	if *res.Keywords != (ARCounts{Failed: 1}) || !hasProblem(res.Problems, "accepted by OHIP but is not on profile") {
		t.Errorf("not stored: %+v %v", res.Keywords, errorsOf(res.Problems))
	}

	// Without the mapping KEY is unmapped (a warning): no keyword step at all.
	cloud = newFakeCloud()
	st = openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ = Post(ctx, copyReservations(t, "28486651"), postOptions(t, st, cloud))
	if res.Keywords != nil || cloud.kwPuts != 0 {
		t.Errorf("unmapped: %+v, %d puts", res.Keywords, cloud.kwPuts)
	}
}

// TestPostPreferences (phase 17r): the guest of sample 29999901 has V5 preferences; they are
// left out of the create body and posted once with postPreference after it, in Oracle's sample
// shape; a re-run reads them and sends nothing; a post accepted but not stored fails.
func TestPostPreferences(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := copyReservations(t, "29999901")
	res, err := Post(ctx, files, postOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	guest, _, _ := st.DstID(ctx, store.EntityProfile, "27576967")
	if res.Preferences == nil || *res.Preferences != (ARCounts{Created: 1}) || cloud.prefPosts != 1 || len(cloud.prefs[guest]) == 0 {
		t.Fatalf("first run: %+v, %d posts, prefs %v; %v", res.Preferences, cloud.prefPosts, cloud.prefs, errorsOf(res.Problems))
	}
	if !strings.Contains(cloud.prefBody, `"profileIdList":{"id":"`+guest+`","type":"Profile"}`) || !strings.Contains(cloud.prefBody, `"global":false`) {
		t.Errorf("body not in the sample shape: %s", cloud.prefBody)
	}
	if raw := string(cloud.profiles[guest]); strings.Contains(raw, "preferenceCollection") {
		t.Errorf("preferences still in the create body: %.300s", raw)
	}
	again, _ := Post(ctx, files, postOptions(t, st, cloud))
	if again.Preferences == nil || *again.Preferences != (ARCounts{Existing: 1}) || cloud.prefPosts != 1 {
		t.Errorf("re-run: %+v, %d posts", again.Preferences, cloud.prefPosts)
	}

	// Accepted but not stored (another profile ID in the body): a failure, never "done".
	cloud = newFakeCloud()
	st = openStore(t, filepath.Join(t.TempDir(), "store.db"))
	cloud.prefDrop = true
	res, _ = Post(ctx, copyReservations(t, "29999901"), postOptions(t, st, cloud))
	j, _, _ := st.Get(ctx, store.EntityProfile, "27576967", store.StepPreferences)
	if res.Preferences == nil || res.Preferences.Failed != 1 || j.Status != store.Failed || !hasProblem(res.Problems, "accepted by OHIP but is not on profile") {
		t.Errorf("dropped: %+v, job %+v", res.Preferences, j)
	}

	// Stored with the other global flag (decisions.md 2026-11-23): a failure on the read-back.
	cloud = newFakeCloud()
	st = openStore(t, filepath.Join(t.TempDir(), "store.db"))
	cloud.prefFlip = true
	res, _ = Post(ctx, copyReservations(t, "29999901"), postOptions(t, st, cloud))
	if res.Preferences == nil || res.Preferences.Failed != 1 || !hasProblem(res.Problems, "was sent with global false but is on profile") {
		t.Errorf("other flag: %+v; %v", res.Preferences, errorsOf(res.Problems))
	}
	// A re-run finds it there: not sent again, a warning that it is left as it is.
	cloud.prefFlip = false
	res, _ = Post(ctx, copyReservations(t, "29999901"), postOptions(t, st, cloud))
	if cloud.prefPosts != 1 || !hasProblem(res.Problems, "left as it is") {
		t.Errorf("re-run over the other flag: %d posts; %v", cloud.prefPosts, res.Problems)
	}
}

// withNegotiatedRate is a copy of sample 28486651 whose Agoda agent (12963) has one V5
// negotiated rate on AACB (in the test catalogue, so it resolves by its own code).
func withNegotiatedRate(t *testing.T) []string {
	t.Helper()
	files := copyReservations(t, "28486651")
	raw := string(mustRead(t, files[0]))
	nr := "</Keywords><ResortNegotiatedRates><NegotiatedRate><mfResort>AJM</mfResort><rateCode>AACB</rateCode>" +
		"<rateBeginDate>2026-01-01</rateBeginDate><rateEndDate>2026-12-31</rateEndDate></NegotiatedRate></ResortNegotiatedRates>"
	if strings.Count(raw, "</Keywords>") != 1 {
		t.Fatal("sample has not exactly one keyword list")
	}
	os.WriteFile(files[0], []byte(strings.Replace(raw, "</Keywords>", nr, 1)), 0o644)
	return files
}

// TestPostNegotiatedRates (phase 17g): the agent's link is posted after the rates; a lost
// answer is read, not sent again; a re-run sends nothing; a link answered 2xx but not stored
// fails on the read-back.
func TestPostNegotiatedRates(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	cloud.negErr = func(int) (error, bool) { return errors.New("context deadline exceeded"), true }
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := withNegotiatedRate(t)
	res, _ := Post(ctx, files, postOptions(t, st, cloud))
	agent, _, _ := st.DstID(ctx, store.EntityProfile, "12963")
	want := []ohip.NegotiatedKey{{RatePlan: "AACB", Start: "2026-01-01", End: "2026-12-31"}}
	if res.Negotiated == nil || *res.Negotiated != (ARCounts{Unfinished: 1}) || cloud.negPosts != 1 || !slices.Equal(cloud.negotiated[agent], want) {
		t.Fatalf("lost answer: %+v, %d posts, links %v; %v", res.Negotiated, cloud.negPosts, cloud.negotiated, errorsOf(res.Problems))
	}
	res, _ = Post(ctx, files, postOptions(t, st, cloud))
	cloud.negErr = nil
	res, _ = Post(ctx, files, postOptions(t, st, cloud))
	j, _, _ := st.Get(ctx, store.EntityProfile, "12963", store.StepNegotiatedRates)
	if *res.Negotiated != (ARCounts{Existing: 1}) || cloud.negPosts != 1 || j.Status != store.Done || j.DstID != agent {
		t.Errorf("re-runs: %+v, %d posts, job %+v", res.Negotiated, cloud.negPosts, j)
	}

	cloud = newFakeCloud()
	cloud.negDrop = true
	st = openStore(t, filepath.Join(t.TempDir(), "store.db"))
	nfiles := withNegotiatedRate(t)
	res, _ = Post(ctx, nfiles, postOptions(t, st, cloud))
	if *res.Negotiated != (ARCounts{Failed: 1}) || !hasProblem(res.Problems, "accepted by OHIP but is not on profile") {
		t.Errorf("not stored: %+v %v", res.Negotiated, errorsOf(res.Problems))
	}
	// The agent is embedded in the reservation file: its failed negotiated rates do not make
	// the file Failed (decisions.md 2026-11-06); it is Pending only because the reservation
	// waits for another profile of this sample (4052972).
	if res.Files[nfiles[0]] != FilePending || !hasProblem(res.Problems, "waits for profile(s) without a cloud ID: 4052972") {
		t.Errorf("file %v, reservations %+v; %v", res.Files, res.Reservations, res.Problems)
	}

	cloud = newFakeCloud()
	st = openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ = Post(ctx, copyReservations(t, "28486651"), postOptions(t, st, cloud))
	if res.Negotiated != nil || cloud.negPosts != 0 {
		t.Errorf("no links: %+v, %d posts", res.Negotiated, cloud.negPosts)
	}
}

// TestPostRoutingNotStored: seen on UAT. OHIP answers success to a routing it does not
// store; the step reads the reservation back and fails instead of reporting it done.
func TestPostRoutingNotStored(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	cloud.routeDrop = true
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(ctx, copyReservations(t, "29525401"), postOptions(t, st, cloud))
	j, _, _ := st.Get(ctx, store.EntityReservation, "29525401", store.StepRouting)
	if res.Reservations.Created != 1 || res.Routing != (ARCounts{Failed: 1}) || j.Status != store.Failed || !hasProblem(res.Problems, "accepted by OHIP but is not on reservation") {
		t.Errorf("%+v %+v job %+v", res.Reservations, res.Routing, j)
	}
}
