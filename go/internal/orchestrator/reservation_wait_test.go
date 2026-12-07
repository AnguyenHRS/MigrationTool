package orchestrator

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"oxi2ohip/internal/store"
)

// Phase 59e (docs/update-consistency-review.md U7): the update of a reservation in OPERA Cloud
// whose newer export attaches a profile without a cloud ID waits for it, as the create does,
// instead of failing on the profile placeholder.

var resLabel = regexp.MustCompile(`\|RESERVATION\|(\d+)\|`)

// newGuest makes f a newer export (label + 1) whose guest is another V5 profile: from becomes to,
// and the surname and first phone change, so no duplicate search finds the old guest.
func newGuest(t *testing.T, f, from, to string) int64 {
	t.Helper()
	b := string(mustRead(t, f))
	if !strings.Contains(b, from) {
		t.Fatalf("%s holds no profile %s", f, from)
	}
	b = strings.ReplaceAll(b, from, to)
	b = strings.Replace(b, "<nameSur>", "<nameSur>Neu", 1)
	b = strings.Replace(b, "<phoneNumber>", "<phoneNumber>1", 1)
	m := resLabel.FindStringSubmatch(b)
	if m == nil {
		t.Fatalf("%s has no label", f)
	}
	n, _ := strconv.ParseInt(m[1], 10, 64)
	b = strings.Replace(b, m[0], "|RESERVATION|"+strconv.FormatInt(n+1, 10)+"|", 1)
	if err := os.WriteFile(f, []byte(b), 0o644); err != nil {
		t.Fatal(err)
	}
	return n + 1
}

// TestPostReservationUpdateWaitsForProfile: the newer export of 29525401 has a new guest whose
// profile is not in OPERA Cloud (createProfileFromReservationXML off, no profile file): no read,
// no PUT, no error; the update job waits on the guest, the file is Pending, routing waits. A run
// that creates the guest sends the update once; the run after sends nothing.
func TestPostReservationUpdateWaitsForProfile(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := copyReservations(t, "29525401")
	if res, _ := Post(ctx, files, postOptions(t, st, cloud)); res.Reservations.Created != 1 {
		t.Fatalf("create: %+v %v", res.Reservations, errorsOf(res.Problems))
	}
	label := newGuest(t, files[0], "17250969", "17250970")
	changeFile(t, files[0], "<valueNum>548.88</valueNum>", "<valueNum>600.00</valueNum>")
	opt := updateOptions(t, st, cloud)
	opt.CreateEmbedded = false

	for run := 1; run <= 2; run++ {
		reads, puts := cloud.resReads, len(cloud.linkBodies)
		res, _ := Post(ctx, files, opt)
		if res.Reservations.Waiting != 1 || res.Reservations.Failed != 0 || res.Reservations.UpdateFailed != 0 || len(errorsOf(res.Problems)) > 0 {
			t.Fatalf("run %d: %+v %v", run, res.Reservations, errorsOf(res.Problems))
		}
		if cloud.resReads != reads || len(cloud.linkBodies) != puts {
			t.Errorf("run %d: %d reads, %d PUTs", run, cloud.resReads-reads, len(cloud.linkBodies)-puts)
		}
		if res.Files[files[0]] != FilePending {
			t.Errorf("run %d: file %s", run, res.Files[files[0]])
		}
		for _, want := range []string{"update waits for profile(s) without a cloud ID: 17250970", "routing and fixed charges wait until the reservation update is done"} {
			if !hasProblem(res.Problems, want) {
				t.Errorf("run %d: no %q in %v", run, want, res.Problems)
			}
		}
		if j, _, _ := st.Get(ctx, store.EntityReservation, "29525401", store.StepUpdate); j.Status != store.Waiting || j.WaitingOn != "17250970" || j.Label != label || j.Attempt != 0 {
			t.Errorf("run %d: update job %+v", run, j)
		}
	}

	opt.CreateEmbedded = true // the guest is created in this run, before the reservations
	puts := len(cloud.linkBodies)
	res, _ := Post(ctx, files, opt)
	guest, ok, _ := st.DstID(ctx, store.EntityProfile, "17250970")
	if !ok || res.Reservations.Updated != 1 || len(cloud.linkBodies) != puts+1 || len(errorsOf(res.Problems)) > 0 {
		t.Fatalf("profile there: %+v, %d PUTs; %v", res.Reservations, len(cloud.linkBodies)-puts, errorsOf(res.Problems))
	}
	if body := cloud.linkBodies[puts]; !strings.Contains(body, `"id":"`+guest+`"`) || !strings.Contains(body, "600") {
		t.Errorf("update body lacks guest %s or the new amount:\n%.600s", guest, body)
	}
	if j, _, _ := st.Get(ctx, store.EntityReservation, "29525401", store.StepUpdate); j.Status != store.Done || j.WaitingOn != "" {
		t.Errorf("update job %+v", j)
	}

	puts = len(cloud.linkBodies)
	res, _ = Post(ctx, files, opt)
	if res.Reservations.Skipped != 1 || len(cloud.linkBodies) != puts {
		t.Errorf("re-run: %+v, %d PUTs", res.Reservations, len(cloud.linkBodies)-puts)
	}
}

// TestPostReservationUpdateWaitsKeepsLinkFollow: the reservation was posted without block A (its
// link waits on A); the newer export has no block and a new guest not in OPERA Cloud. The update
// waits, yet the link to A is closed as the update would close it (phase 59c), so the later post
// of A links nothing.
func TestPostReservationUpdateWaitsKeepsLinkFollow(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st, files := postWithoutBlock(t, cloud)
	moveRes(t, files[1], "")
	newGuest(t, files[1], "27649467", "27649468")
	closed := "block link to " + blockA + " closed, not needed: V5 has no block any more"
	opt := updateOptions(t, st, cloud)
	opt.CreateEmbedded = false

	res, _ := Post(ctx, files[1:], opt)
	if res.Reservations.Waiting != 1 || len(cloud.linkBodies) != 0 || !hasProblem(res.Problems, closed) || len(errorsOf(res.Problems)) > 0 {
		t.Fatalf("update: %+v, %d PUTs; %v", res.Reservations, len(cloud.linkBodies), res.Problems)
	}
	if j := linkJob(t, st, "30081651"); !j.NotNeeded() {
		t.Fatalf("link job %+v", j)
	}
	// The block file's own profile comes from its copy, as in the 59c tests.
	if res, _ = Post(ctx, files[:1], updateOptions(t, st, cloud)); res.Blocks.Created != 1 || res.BlockLinks != nil || len(cloud.linkBodies) != 0 {
		t.Errorf("block A later: %+v links %+v, %d PUTs", res.Blocks, res.BlockLinks, len(cloud.linkBodies))
	}
}

// TestPlanReservationUpdateWaitsForProfile: the dry run says what the post does: the update of a
// reservation in OPERA Cloud with a new guest not there is waiting (no putReservation); with the
// guest created in the run it is planned; a cancelled export with a new guest is cancelled, not
// waiting (the post cancels it).
func TestPlanReservationUpdateWaitsForProfile(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := copyReservations(t, "29525401")
	Post(ctx, files, postOptions(t, st, cloud))
	id, _, _ := st.DstID(ctx, store.EntityReservation, "29525401")
	newGuest(t, files[0], "17250969", "17250970")
	opt := options(t, 2, st)
	opt.UpdateChanged = true
	plan := func(embedded bool) (puts int, p *Plan) {
		opt.CreateEmbedded = embedded
		p, err := BuildPlan(ctx, files, opt)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range p.Requests {
			if r.Operation == "putReservation" && strings.HasSuffix(r.Path, "/reservations/"+id) {
				puts++
			}
		}
		return puts, p
	}
	n, p := plan(false)
	if n != 0 || p.Reservations.Waiting != 1 || p.Reservations.Updates != 0 || len(p.Waiting) != 1 ||
		p.Waiting[0].SrcID != "29525401" || !slices.Equal(p.Waiting[0].Missing, []string{"17250970"}) {
		t.Errorf("guest not there: %d putReservation, %+v, waiting %+v", n, p.Reservations, p.Waiting)
	}
	if n, p := plan(true); n != 1 || p.Reservations.Waiting != 0 || p.Reservations.Updates != 1 {
		t.Errorf("guest in the run: %d putReservation, %+v", n, p.Reservations)
	}

	// Cancelled in V5 with a new guest: the cancel step's, never a waiting update.
	cst := openStore(t, filepath.Join(t.TempDir(), "cancel.db"))
	copt := cancelOptions(t, cst, cloud)
	if res, _ := Post(ctx, copyReservations(t, cancelledRID), copt); res.Reservations.Created != 1 {
		t.Fatalf("create %s: %+v %v", cancelledRID, res.Reservations, errorsOf(res.Problems))
	}
	cf := cancelled(t, t.TempDir(), "c.xml", "03")
	newGuest(t, cf, "27649467", "27649468")
	o := options(t, 2, cst)
	o.UpdateChanged, o.Reservation, o.CreateEmbedded = true, copt.Reservation, false
	cp, err := BuildPlan(ctx, []string{cf}, o)
	if err != nil {
		t.Fatal(err)
	}
	cancels := 0
	for _, r := range cp.Requests {
		if r.Operation == "postCancelReservation" {
			cancels++
		}
	}
	if cp.Reservations.Waiting != 0 || cancels != 1 {
		t.Errorf("cancelled export: %+v, %d cancels; waiting %+v", cp.Reservations, cancels, cp.Waiting)
	}
	copt.UpdateChanged, copt.CreateEmbedded = true, false
	res, _ := Post(ctx, []string{cf}, copt)
	if res.Reservations.Waiting != 0 || cancelBodyOf(cloud, cloudID(t, cst, cancelledRID)) == "" {
		t.Errorf("post of the cancelled export: %+v, cancels %+v; %v", res.Reservations, res.Cancels, errorsOf(res.Problems))
	}
}
