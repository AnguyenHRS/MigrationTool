package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// cloudRes reads the fake's cloud reservation as the update does.
func (f *fakeCloud) cloudRes(t *testing.T, id string) transform.CloudReservation {
	t.Helper()
	raw, err := f.ReservationForUpdate(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	c, err := transform.ParseCloudReservation(raw)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// changedReservation posts sample 29525401, then changes its first nightly amount and the text
// of its first note, as a newer export would.
func changedReservation(t *testing.T, st *store.Store, cloud *fakeCloud) (files []string, cloudID string) {
	t.Helper()
	ctx := context.Background()
	files = copyReservations(t, "29525401")
	if res, _ := Post(ctx, files, postOptions(t, st, cloud)); res.Reservations.Created != 1 {
		t.Fatalf("create: %+v %v", res.Reservations, errorsOf(res.Problems))
	}
	cloudID, _, _ = st.DstID(ctx, store.EntityReservation, "29525401")
	changeFile(t, files[0], "<valueNum>548.88</valueNum>", "<valueNum>600.00</valueNum>")
	changeFile(t, files[0], "Request an extra bed!", "Request two extra beds!")
	return files, cloudID
}

func updateOptions(t *testing.T, st *store.Store, cloud Cloud) PostOptions {
	o := postOptions(t, st, cloud)
	o.UpdateChanged = true
	return o
}

// TestPostReservationUpdated: the changed reservation is updated in place (the note keeps its
// cloud id, no record doubled, the new amount read back), its version stored; a re-run sends
// nothing.
func TestPostReservationUpdated(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files, id := changedReservation(t, st, cloud)
	before := cloud.cloudRes(t, id)

	res, _ := Post(ctx, files, updateOptions(t, st, cloud))
	if res.Reservations.Updated != 1 || len(cloud.linkBodies) != 1 || len(errorsOf(res.Problems)) > 0 {
		t.Fatalf("update: %+v, %d PUTs, %v", res.Reservations, len(cloud.linkBodies), errorsOf(res.Problems))
	}
	body := cloud.linkBodies[0]
	for _, want := range []string{`"reservationIdList":[{"id":"` + id + `","type":"Reservation"}]`, "two extra beds", `"type":"Comment"`, "600"} {
		if !strings.Contains(body, want) {
			t.Errorf("update body lacks %s:\n%s", want, body)
		}
	}
	for _, never := range []string{"externalReferences", "reservationStatus", "548.88"} {
		if strings.Contains(body, never) {
			t.Errorf("update body holds %s", never)
		}
	}
	after := cloud.cloudRes(t, id)
	for _, k := range []string{transform.KindResNote, transform.KindResTrace, transform.KindResAlert} {
		if len(after.Records[k]) != len(before.Records[k]) {
			t.Errorf("%s: %d before, %d after", k, len(before.Records[k]), len(after.Records[k]))
		}
	}
	if j, _, _ := st.Get(ctx, store.EntityReservation, "29525401", store.StepUpdate); j.Status != store.Done {
		t.Errorf("update job %+v", j)
	}
	reads := cloud.resReads
	again, _ := Post(ctx, files, updateOptions(t, st, cloud))
	if again.Reservations.Skipped != 1 || len(cloud.linkBodies) != 1 || cloud.resReads != reads {
		t.Errorf("re-run: %+v, %d PUTs, %d reads", again.Reservations, len(cloud.linkBodies), cloud.resReads-reads)
	}
}

// TestPostReservationUpdateNotReserved: a reservation in house (or checked out) in the cloud is
// not updated: the file goes to UPDATE, nothing is sent, no version stored.
func TestPostReservationUpdateNotReserved(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files, id := changedReservation(t, st, cloud)
	s := cloud.stays[id]
	s.Status = "InHouse"
	cloud.stays[id] = s
	res, _ := Post(ctx, files, updateOptions(t, st, cloud))
	if res.Reservations.Skipped != 1 || res.Files[files[0]] != FileUpdate || len(cloud.linkBodies) != 0 ||
		!hasProblem(res.Problems, "status in OPERA Cloud is InHouse") {
		t.Errorf("%+v changed %d file %s, %d PUTs, %v", res.Reservations, res.Changed, res.Files[files[0]], len(cloud.linkBodies), res.Problems)
	}
	if j, _, _ := st.Get(ctx, store.EntityReservation, "29525401", store.StepUpdate); j.Status != store.Done || j.Attempt != 0 {
		t.Errorf("update job touched: %+v", j)
	}
}

// TestPostReservationUpdateReadBackFails: OHIP accepts the PUT but the reservation is unchanged:
// a definite failure; the next post reads the cloud again and sends it again.
func TestPostReservationUpdateReadBackFails(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files, _ := changedReservation(t, st, cloud)
	cloud.linkDrop = true
	res, _ := Post(ctx, files, updateOptions(t, st, cloud))
	if res.Reservations.Failed != 1 || !hasProblem(res.Problems, "read-back differs") {
		t.Fatalf("%+v %v", res.Reservations, res.Problems)
	}
	cloud.linkDrop = false
	res, _ = Post(ctx, files, updateOptions(t, st, cloud))
	if res.Reservations.Updated != 1 || len(cloud.linkBodies) != 2 {
		t.Errorf("retry: %+v, %d PUTs, %v", res.Reservations, len(cloud.linkBodies), errorsOf(res.Problems))
	}
}

// TestPostReservationUpdateLostAnswer: the PUT went through but the answer was lost: unfinished,
// then sent again from a fresh read; the note is not doubled.
func TestPostReservationUpdateLostAnswer(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files, id := changedReservation(t, st, cloud)
	notes := len(cloud.cloudRes(t, id).Records[transform.KindResNote])
	cloud.linkErr = func(int) (error, bool) { return errors.New("context deadline exceeded"), true }
	res, _ := Post(ctx, files, updateOptions(t, st, cloud))
	if res.Reservations.Unfinished != 1 {
		t.Fatalf("%+v %v", res.Reservations, res.Problems)
	}
	cloud.linkErr = nil
	res, _ = Post(ctx, files, updateOptions(t, st, cloud))
	if res.Reservations.Updated != 1 || len(cloud.linkBodies) != 2 {
		t.Errorf("retry: %+v, %d PUTs, %v", res.Reservations, len(cloud.linkBodies), errorsOf(res.Problems))
	}
	if n := len(cloud.cloudRes(t, id).Records[transform.KindResNote]); n != notes {
		t.Errorf("%d notes after the retry, %d before", n, notes)
	}
	if strings.Contains(cloud.linkBodies[1], `"comments"`) {
		t.Errorf("note sent again although the cloud has the new text:\n%s", cloud.linkBodies[1])
	}
}

// TestPostReservationUpdateCheckIn: Reserved in the cloud, in house in the newer export: updated,
// then checked in; while the update fails, the check-in waits.
func TestPostReservationUpdateCheckIn(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := copyReservations(t, "30081651")
	changeFile(t, files[0], "</RoomStay>", "<roomID>1209</roomID></RoomStay>")
	if res, _ := Post(ctx, files, checkInOptions(t, st, cloud, "2026-06-13")); res.Reservations.Created != 1 || len(cloud.checkInBodies) != 0 {
		t.Fatalf("create: %+v, %d check-ins", res.Reservations, len(cloud.checkInBodies))
	}
	changeFile(t, files[0], `reservationStatusType="RESERVED"`, `reservationStatusType="INHOUSE"`)
	changeFile(t, files[0], "</ResComments>", "<ResComment><comment>Arrived early</comment><mfcommentType>RESERVATION</mfcommentType></ResComment></ResComments>")
	opt := checkInOptions(t, st, cloud, "2026-06-13")
	opt.UpdateChanged = true
	cloud.linkDrop = true
	res, _ := Post(ctx, files, opt)
	if res.Reservations.Failed != 1 || len(cloud.checkInBodies) != 0 || !hasProblem(res.Problems, "check-in waits until the reservation update is done") {
		t.Fatalf("update refused: %+v, %d check-ins, %v", res.Reservations, len(cloud.checkInBodies), res.Problems)
	}
	cloud.linkDrop = false
	res, _ = Post(ctx, files, opt)
	if res.Reservations.Updated != 1 || len(cloud.checkInBodies) != 1 || res.CheckIns.Created != 1 {
		t.Errorf("update then check-in: %+v %+v, %d check-ins, %v", res.Reservations, res.CheckIns, len(cloud.checkInBodies), errorsOf(res.Problems))
	}
}

// TestPostReservationUpdateFixedChargeChanged: after the update the fixed charges are compared
// again: a new one is added, a changed one (same code, other amount) is an error and is not
// added next to the old one.
func TestPostReservationUpdateFixedChargeChanged(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := withFixedCharge(t)
	if res, _ := Post(ctx, files, postOptions(t, st, cloud)); *res.FixedCharges != (ARCounts{Created: 1}) {
		t.Fatalf("create: %+v", res.FixedCharges)
	}
	id, _, _ := st.DstID(ctx, store.EntityReservation, "29525401")
	changeFile(t, files[0], "<price>100</price>", "<price>120</price>")
	changeFile(t, files[0], "</ReservationFixedCharges>", "<ReservationFixedCharge><transactionCode>2010</transactionCode><quantity>1</quantity>"+
		"<price>15</price><frequency>D</frequency><beginDate>2026-05-29</beginDate><endDate>2026-05-30</endDate></ReservationFixedCharge></ReservationFixedCharges>")
	changeFile(t, files[0], "<valueNum>548.88</valueNum>", "<valueNum>600.00</valueNum>")
	res, _ := Post(ctx, files, updateOptions(t, st, cloud))
	if res.Reservations.Updated != 1 || *res.FixedCharges != (ARCounts{Failed: 1}) ||
		!hasProblem(res.Problems, "fixed charge 1034 2026-05-29..2026-05-30 D 100 in OPERA Cloud, 1034 2026-05-29..2026-05-30 D 120 in V5") {
		t.Fatalf("%+v %+v %v", res.Reservations, res.FixedCharges, res.Problems)
	}
	codes := []string{}
	for _, k := range cloud.fixed[id] {
		codes = append(codes, k.Code)
	}
	if !slices.Equal(codes, []string{"1034", "2010"}) || cloud.fixed[id][0].Amount != 100 {
		t.Errorf("fixed charges %v", cloud.fixed[id])
	}
}

// TestPostReservationUpdateRoutingResync: a routing that failed before the update is sent with
// the re-sync; a folio window routed to another payee in the cloud is reported, not added.
func TestPostReservationUpdateRoutingResync(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files, id := changedReservation(t, st, cloud)
	if j, _, _ := st.Get(ctx, store.EntityReservation, "29525401", store.StepRouting); j.Status != store.Done {
		t.Fatalf("routing job %+v", j)
	}
	have := cloud.routing[id]
	if len(have) == 0 {
		t.Fatal("sample has no routing")
	}
	cloud.routing[id] = []ohip.RoutedFolio{{PayeeID: "999", Window: have[0].Window}}
	res, _ := Post(ctx, files, updateOptions(t, st, cloud))
	if res.Reservations.Updated != 1 || res.Routing.Failed != 1 || !hasProblem(res.Problems, "routed to payee 999 in OPERA Cloud") {
		t.Errorf("%+v routing %+v %v", res.Reservations, res.Routing, res.Problems)
	}
	if len(cloud.routing[id]) != 1 {
		t.Errorf("changed routing added next to the old one: %v", cloud.routing[id])
	}
}

// TestPlanReservationUpdate: the dry run plans one putReservation for a changed reservation,
// none for an unchanged one or with the setting off.
func TestPlanReservationUpdate(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := copyReservations(t, "29525401")
	Post(ctx, files, postOptions(t, st, cloud))
	id, _, _ := st.DstID(ctx, store.EntityReservation, "29525401")
	opt := options(t, 2, st)
	opt.UpdateChanged = true
	puts := func() (n int, p *Plan) {
		p, err := BuildPlan(ctx, files, opt)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range p.Requests {
			if r.Operation == "putReservation" && strings.HasSuffix(r.Path, "/reservations/"+id) {
				n++
			}
		}
		return n, p
	}
	if n, _ := puts(); n != 0 {
		t.Errorf("unchanged export: %d putReservation planned", n)
	}
	changeFile(t, files[0], "<valueNum>548.88</valueNum>", "<valueNum>600.00</valueNum>")
	n, p := puts()
	if n != 1 || p.Reservations.Updates != 1 || p.Reservations.Skipped != 1 {
		t.Errorf("changed export: %d putReservation, %+v", n, p.Reservations)
	}
	opt.UpdateChanged = false
	if n, p := puts(); n != 0 || p.Changed != 1 {
		t.Errorf("setting off: %d putReservation, changed %d", n, p.Changed)
	}
}

// reshare makes export 2 of a share pair posted from shareFiles(30081651, 30081652): the main
// leg shares with a new 30081653 (a copy of the joining leg under a new ID) and 30081652 is a
// reservation of its own again (its sample amounts, room 1210, no share code).
func reshare(t *testing.T, files []string) []string {
	t.Helper()
	main, join := files[0], files[1]
	b := strings.Replace(string(mustRead(t, main)), "<mfshareCode>30081652.1</mfshareCode>", "<mfshareCode>30081653.1</mfshareCode>", 1)
	b = strings.Replace(b, "<valueNum>", "<valueNum>1", 1) // the main leg's export changed too
	os.WriteFile(main, []byte(b), 0o644)
	joined := string(mustRead(t, join))
	newLeg := strings.ReplaceAll(joined, "30081652", "30081653")
	newFile := filepath.Join(filepath.Dir(join), "30081653.xml")
	os.WriteFile(newFile, []byte(newLeg), 0o644)
	alone := string(mustRead(t, filepath.Join(testdata, "samples", "reservation", "30081652.xml")))
	alone = strings.Replace(alone, "</RoomStay>", "<roomID>1210</roomID></RoomStay>", 1)
	os.WriteFile(join, []byte(alone), 0o644)
	return []string{main, join, newFile}
}

func shareUpdateOptions(t *testing.T, st *store.Store, cloud Cloud) PostOptions {
	o := shareOptions(t, st, cloud)
	o.UpdateChanged = true
	return o
}

// TestPostReservationUpdateShareBroken: the V5 share partner changed: the old share is broken
// once (whichever leg updates first; the other finds it broken), the new pair is combined, and
// the old joining leg is a reservation of its own.
func TestPostReservationUpdateShareBroken(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := shareFiles(t, "30081651", "30081652")
	if res, _ := Post(ctx, files, shareOptions(t, st, cloud)); *res.Shares != (ShareCounts{Created: 1}) {
		t.Fatalf("export 1: %+v %v", res.Shares, errorsOf(res.Problems))
	}
	mainCloud, _, _ := st.DstID(ctx, store.EntityReservation, "30081651")
	oldCloud, _, _ := st.DstID(ctx, store.EntityReservation, "30081652")

	files = reshare(t, files)
	// Only the calls of export 2 are checked: export 1 put the joining leg in the share room
	// with a plain assignment, and either old leg may be the one that breaks the share.
	puts1, assigns1 := len(cloud.linkBodies), len(cloud.assignBodies)
	res, _ := Post(ctx, files, shareUpdateOptions(t, st, cloud))
	newCloud, _, _ := st.DstID(ctx, store.EntityReservation, "30081653")
	if res.Reservations.Created != 1 || res.Reservations.Updated != 2 || cloud.shareBreaks != 1 || !hasProblem(res.Problems, "broken") {
		t.Fatalf("export 2: %+v, %d breaks, %v", res.Reservations, cloud.shareBreaks, res.Problems)
	}
	if got := cloud.shares[mainCloud]; !slices.Equal(got, []string{newCloud}) {
		t.Errorf("shares of the main leg %v, want [%s]", got, newCloud)
	}
	if got, _ := cloud.ReservationShares(ctx, oldCloud); len(got) != 0 {
		t.Errorf("old joining leg still shares with %v", got)
	}
	// The leg that broke the share was updated in steps: its new rate in the shared room, the
	// break, the rest without a room, then its V5 room assigned.
	puts := map[string][]string{}
	for _, b := range cloud.linkBodies[puts1:] {
		id, body, _ := strings.Cut(b, " ")
		puts[id] = append(puts[id], body)
	}
	stepped := ""
	for id, bodies := range puts {
		if len(bodies) == 2 {
			stepped = id
			if !strings.Contains(bodies[0], `"roomId"`) || strings.Contains(bodies[1], `"roomId"`) {
				t.Errorf("leg %s: first PUT must keep the room, second leave it out:\n%s\n%s", id, bodies[0], bodies[1])
			}
		}
	}
	assigns := cloud.assignBodies[assigns1:]
	assigned := false
	for _, a := range assigns {
		assigned = assigned || strings.HasPrefix(a, stepped+" ")
	}
	if stepped == "" || !assigned {
		t.Errorf("no stepped update with a room assignment: PUTs %v, assigns %v", puts, assigns)
	}
	for _, a := range assigns {
		if strings.HasPrefix(a, stepped+" ") && !strings.Contains(a, `"overrideRotationRoom":true`) || strings.HasPrefix(a, stepped+" ") && !strings.Contains(a, `"sleepDiscrepantRoom":true`) {
			t.Errorf("room of the leg that left the share assigned without the overrides: %s", a)
		}
	}
	// The old joining leg has no V5 share: no combine job left waiting for it.
	if j, ok, _ := st.Get(ctx, store.EntityReservation, "30081652", store.StepCombineShare); ok && j.Status != store.Done {
		t.Errorf("combine job of the leg without a share left %s", j.Status)
	}
	// Phase 18a: store export-legacy marks the new pair, and no longer the old joining leg.
	if got := legacyShareFlags(t, st); got["30081651"] != "111 30081653" || got["30081653"] != "11- 30081651" || got["30081652"] != "--- " {
		t.Errorf("legacy share flags %v", got)
	}
	again, _ := Post(ctx, files, shareUpdateOptions(t, st, cloud))
	if cloud.shareBreaks != 1 || again.Reservations.Skipped != 3 || *again.Shares != (ShareCounts{Existing: 1}) {
		t.Errorf("re-run: %+v %+v, %d breaks", again.Reservations, again.Shares, cloud.shareBreaks)
	}
}

// unshare makes export 2 of a share pair posted from shareFiles(30081651, 30081652): V5 dropped
// the share, the main leg names no partner and 30081652 is a reservation of its own again (its
// sample amounts, room 1210, no share code). It returns export 1's bytes of both files.
func unshare(t *testing.T, files []string) [][]byte {
	t.Helper()
	before := [][]byte{mustRead(t, files[0]), mustRead(t, files[1])}
	b := strings.Replace(string(before[0]), "<mfshareCode>30081652.1</mfshareCode>", "", 1)
	os.WriteFile(files[0], []byte(b), 0o644)
	alone := string(mustRead(t, filepath.Join(testdata, "samples", "reservation", "30081652.xml")))
	alone = strings.Replace(alone, "</RoomStay>", "<roomID>1210</roomID></RoomStay>", 1)
	os.WriteFile(files[1], []byte(alone), 0o644)
	return before
}

// TestPostReservationUpdateShareAgain (phase 18k): a share V5 dropped (broken in export 2, the
// joining leg's combine job stays done) is combined again when export 3 shares the legs again,
// whichever leg the update reaches: both, only the main leg, only the joining leg (the other
// one is in house in the cloud, so it takes no update). The re-run sends nothing.
func TestPostReservationUpdateShareAgain(t *testing.T) {
	for _, tc := range []struct {
		name    string
		inHouse string // V5 ID of the leg that takes no update in export 3
	}{
		{"both legs", ""},
		{"main leg only", "30081652"},
		{"joining leg only", "30081651"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			cloud := newFakeCloud()
			st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
			files := shareFiles(t, "30081651", "30081652")
			if res, _ := Post(ctx, files, shareOptions(t, st, cloud)); *res.Shares != (ShareCounts{Created: 1}) {
				t.Fatalf("export 1: %+v %v", res.Shares, errorsOf(res.Problems))
			}
			mainCloud, _, _ := st.DstID(ctx, store.EntityReservation, "30081651")
			joinCloud, _, _ := st.DstID(ctx, store.EntityReservation, "30081652")

			export1 := unshare(t, files)
			res, _ := Post(ctx, files, shareUpdateOptions(t, st, cloud))
			if cloud.shareBreaks != 1 || len(cloud.shares) != 0 || res.Shares != nil && *res.Shares != (ShareCounts{}) {
				t.Fatalf("export 2: %d breaks, shares %v, %+v %v", cloud.shareBreaks, cloud.shares, res.Shares, errorsOf(res.Problems))
			}

			// Export 3: V5 shares the legs again, as in export 1 (a later export, so not the
			// same bytes: an export equal to the posted one is not updated).
			os.WriteFile(files[0], append(export1[0], "<!-- export 3 -->"...), 0o644)
			os.WriteFile(files[1], append(export1[1], "<!-- export 3 -->"...), 0o644)
			if tc.inHouse != "" {
				id, _, _ := st.DstID(ctx, store.EntityReservation, tc.inHouse)
				s := cloud.stays[id]
				s.Status = "InHouse"
				cloud.stays[id] = s
			}
			combines := cloud.sharePosts
			res, _ = Post(ctx, files, shareUpdateOptions(t, st, cloud))
			if *res.Shares != (ShareCounts{Created: 1}) || cloud.sharePosts != combines+1 || len(errorsOf(res.Problems)) > 0 {
				t.Fatalf("export 3: %+v %+v, %d combines, %v", res.Reservations, res.Shares, cloud.sharePosts-combines, errorsOf(res.Problems))
			}
			if got := cloud.shares[mainCloud]; !slices.Equal(got, []string{joinCloud}) {
				t.Errorf("shares of the main leg %v, want [%s]", got, joinCloud)
			}
			if main, join := cloud.stays[mainCloud].Room, cloud.stays[joinCloud].Room; join == "" || join != main {
				t.Errorf("rooms: main leg %q, joining leg %q", main, join)
			}
			if !hasProblem(res.Problems, "combined again") {
				t.Errorf("no warning for the share combined again: %v", res.Problems)
			}
			// Phase 18a: both legs shared again, also the in-house joining leg whose update was
			// not sent: the share step records the legs it combined (user, 2026-11-17).
			if got := legacyShareFlags(t, st); got["30081651"] != "111 30081652" || got["30081652"] != "11- 30081651" {
				t.Errorf("legacy share flags %v", got)
			}

			breaks, combines := cloud.shareBreaks, cloud.sharePosts
			again, _ := Post(ctx, files, shareUpdateOptions(t, st, cloud))
			if cloud.shareBreaks != breaks || cloud.sharePosts != combines || *again.Shares != (ShareCounts{Existing: 1}) {
				t.Errorf("re-run: %+v, %d breaks, %d combines", again.Shares, cloud.shareBreaks-breaks, cloud.sharePosts-combines)
			}
		})
	}
}

// TestPostReservationUpdateShareUnchanged: a share leg whose partner stays the same is updated
// without any break.
func TestPostReservationUpdateShareUnchanged(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := shareFiles(t, "30081651", "30081652")
	Post(ctx, files, shareOptions(t, st, cloud))
	b := strings.Replace(string(mustRead(t, files[0])), "<valueNum>", "<valueNum>1", 1)
	os.WriteFile(files[0], []byte(b), 0o644)
	res, _ := Post(ctx, files, shareUpdateOptions(t, st, cloud))
	if res.Reservations.Updated != 1 || cloud.shareBreaks != 0 || cloud.sharePosts != 1 {
		t.Errorf("%+v, %d breaks, %d combines, %v", res.Reservations, cloud.shareBreaks, cloud.sharePosts, errorsOf(res.Problems))
	}
}

// TestPostReservationUpdateShareBreakLost: the break went through but its answer was lost: the
// update is unfinished; the next run reads the shares, finds it broken and does not break again.
func TestPostReservationUpdateShareBreakLost(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := shareFiles(t, "30081651", "30081652")
	Post(ctx, files, shareOptions(t, st, cloud))
	files = reshare(t, files)
	cloud.breakErr = func(int) (error, bool) { return errors.New("context deadline exceeded"), true }
	res, _ := Post(ctx, files, shareUpdateOptions(t, st, cloud))
	if res.Reservations.Unfinished != 1 || cloud.shareBreaks != 1 {
		t.Fatalf("%+v, %d breaks, %v", res.Reservations, cloud.shareBreaks, res.Problems)
	}
	cloud.breakErr = nil
	res, _ = Post(ctx, files, shareUpdateOptions(t, st, cloud))
	if res.Reservations.Updated != 1 || cloud.shareBreaks != 1 || len(errorsOf(res.Problems)) > 0 {
		t.Errorf("retry: %+v, %d breaks, %v", res.Reservations, cloud.shareBreaks, errorsOf(res.Problems))
	}
}

// TestPostReservationUpdateEmbeddedSharersKept: the main leg of an in-house share message names a
// share number, not a partner, in mfshareCode; its partners are its sharers, so an update of the
// message breaks nothing. Phase 58a: in OPERA a sharer sees the main leg and the other sharers
// (PDXSIN-PRD 2026-11-30, a share of 3 broken on every update), so with 2 or more sharers each
// sharer's update must take the other sharers as V5 partners too. The change (the guests'
// arrival time) reaches every leg, so the sharers are updated, not only the main leg.
func TestPostReservationUpdateEmbeddedSharersKept(t *testing.T) {
	for _, sharers := range [][]string{
		{"30081698"},                         // share of 2
		{"30081698", "30081699"},             // share of 3 (PDXSIN 28934291)
		{"30081698", "30081699", "30081700"}, // share of 4
	} {
		t.Run(strconv.Itoa(len(sharers)+1)+" guests", func(t *testing.T) {
			ctx := context.Background()
			cloud := newFakeCloud()
			files := []string{hostFile(t, sharers...)}
			st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
			o := shareOptions(t, st, cloud)
			withShareRate(t, &o)
			if res, _ := Post(ctx, files, o); *res.Shares != (ShareCounts{Created: len(sharers)}) {
				t.Fatalf("export 1: %+v %v", res.Shares, errorsOf(res.Problems))
			}
			shares := fmt.Sprint(cloud.shares)
			legacy := legacyShareFlags(t, st)
			assigns := len(cloud.assignBodies)
			changeAll(t, files[0], "<arrivalTime>2026-06-13T00:00:00.000</arrivalTime>", "<arrivalTime>2026-06-13T15:00:00.000</arrivalTime>")
			o.UpdateChanged = true
			res, _ := Post(ctx, files, o)
			if res.Reservations.Updated != len(sharers)+1 || res.Reservations.UpdateFailed != 0 {
				t.Errorf("every leg updated: %+v %v", res.Reservations, errorsOf(res.Problems))
			}
			if cloud.shareBreaks != 0 || *res.Shares != (ShareCounts{Existing: len(sharers)}) || fmt.Sprint(cloud.shares) != shares {
				t.Errorf("share kept: %d breaks, %+v, cloud %v (was %s); %v", cloud.shareBreaks, res.Shares, cloud.shares, shares, shareWarnings(res.Problems))
			}
			if n := len(cloud.assignBodies) - assigns; n != 0 {
				t.Errorf("no room sent again: %d room assignments %v", n, cloud.assignBodies[assigns:])
			}
			// The stored share legs (old-tool columns, share monitor) are not changed by 58a.
			if got := legacyShareFlags(t, st); fmt.Sprint(got) != fmt.Sprint(legacy) {
				t.Errorf("share legs changed by the update:\n got %v\nwant %v", got, legacy)
			}
		})
	}
}

// TestPostReservationUpdateEmbeddedSharerForeignPartner (phase 58a): a share of 3 that OPERA Cloud
// also shares with a reservation V5 does not name is still broken by the update (decision
// 2026-11-02): the other sharers are partners, a stranger is not.
func TestPostReservationUpdateEmbeddedSharerForeignPartner(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	files := []string{hostFile(t, "30081698", "30081699")}
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	o := shareOptions(t, st, cloud)
	withShareRate(t, &o)
	if res, _ := Post(ctx, files, o); *res.Shares != (ShareCounts{Created: 2}) {
		t.Fatalf("export 1: %+v %v", res.Shares, errorsOf(res.Problems))
	}
	main := ""
	for m := range cloud.shares {
		main = m
	}
	cloud.shares[main] = append(cloud.shares[main], "777") // joined in OPERA Cloud by hand
	// A reservation of OPERA Cloud, with its room stay (phase 58c reads every partner's).
	cloud.roomStays["777"] = []byte(`{"roomRates":[{"start":"2026-06-13","end":"2026-06-14","roomType":"DXAK"}]}`)
	changeAll(t, files[0], "<arrivalTime>2026-06-13T00:00:00.000</arrivalTime>", "<arrivalTime>2026-06-13T15:00:00.000</arrivalTime>")
	o.UpdateChanged = true
	res, _ := Post(ctx, files, o)
	if cloud.shareBreaks == 0 {
		t.Fatalf("a partner V5 does not name is not broken: %+v %v", res.Reservations, shareWarnings(res.Problems))
	}
	for _, w := range shareWarnings(res.Problems) {
		if !strings.Contains(w, "777") {
			t.Errorf("a break names only the stranger 777: %s", w)
		}
	}
}

// changeAll replaces every occurrence of old in the file (changeFile replaces the first).
func changeAll(t *testing.T, path, old, new string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(b), old) {
		t.Fatalf("%s holds no %q (%v)", path, old, err)
	}
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(string(b), old, new)), 0o644); err != nil {
		t.Fatal(err)
	}
}

// shareWarnings are the "share with ... broken" problems of a run.
func shareWarnings(ps []Issue) []string {
	var out []string
	for _, p := range ps {
		if strings.Contains(p.Problem, "broken") {
			out = append(out, p.SrcID+": "+p.Problem)
		}
	}
	return out
}

// TestPostReservationUpdateFailedRoutingWaits: a reservation whose update was refused keeps its
// routing as it is: a routing job still to run waits for the update (UAT 2026-11-02).
func TestPostReservationUpdateFailedRoutingWaits(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files, id := changedReservation(t, st, cloud)
	if _, err := st.Requeue(ctx, store.EntityReservation, "29525401", store.StepRouting, files[0], "new", 0); err != nil {
		t.Fatal(err)
	}
	cloud.routing[id] = nil
	cloud.linkErr = func(int) (error, bool) {
		return &ohip.HTTPError{Op: "putReservation", Status: 400, Detail: "refused"}, false
	}
	res, _ := Post(ctx, files, updateOptions(t, st, cloud))
	if res.Reservations.Failed != 1 || len(cloud.routing[id]) != 0 || !hasProblem(res.Problems, "wait until the reservation update is done") {
		t.Errorf("%+v routing %v %v", res.Reservations, cloud.routing[id], res.Problems)
	}
}

// TestPostReservationUpdateRoomAssigned: a reservation without a room in the cloud whose export
// now has one (a leg whose share was broken by a run that then failed) is updated without a room
// and given its V5 room past the rotation and sleep checks.
func TestPostReservationUpdateRoomAssigned(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files, id := changedReservation(t, st, cloud)
	changeFile(t, files[0], "</RoomStay>", "<roomID>1210</roomID></RoomStay>")
	res, _ := Post(ctx, files, updateOptions(t, st, cloud))
	if res.Reservations.Updated != 1 || len(errorsOf(res.Problems)) > 0 {
		t.Fatalf("%+v %v", res.Reservations, errorsOf(res.Problems))
	}
	last := cloud.linkBodies[len(cloud.linkBodies)-1]
	if !strings.HasPrefix(last, id+" ") || strings.Contains(last, `"roomId"`) {
		t.Errorf("update sent with a room: %s", last)
	}
	if len(cloud.assignBodies) != 1 || !strings.Contains(cloud.assignBodies[0], `"roomId":"1210"`) || !strings.Contains(cloud.assignBodies[0], `"sleepDiscrepantRoom":true`) {
		t.Errorf("assigns %v", cloud.assignBodies)
	}
}
