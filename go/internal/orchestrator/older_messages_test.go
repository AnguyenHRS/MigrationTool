package orchestrator

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/store"
)

// Phase 59i: an older message of a reservation, rate or package goes to Ignore whatever the newest
// file's outcome, as profiles and blocks in 59a (user, 2026-12-06). Before, it followed the
// newest file's folder (18e, decisions.md 2026-10-25), so it could sit in Failed, Pending or
// UPDATE and be moved back and posted alone over newer data.

// reservationVersions writes two messages of reservation 30081651: the older (label 100, room
// 1201) and the newest (label 300, room 1209); bad gives the newest an unknown rate code.
func reservationVersions(t *testing.T, bad bool) (older, newest string) {
	t.Helper()
	files := copyReservations(t, cancelledRID)
	src := string(mustRead(t, files[0]))
	dir := filepath.Dir(files[0])
	os.Remove(files[0])
	write := func(name, label, room string, bad bool) string {
		b := strings.Replace(src, "|43750339|", "|"+label+"|", 1)
		b = strings.Replace(b, "</RoomStay>", "<roomID>"+room+"</roomID></RoomStay>", 1)
		if bad {
			if !strings.Contains(b, "<ratePlanCode>OPRO15B<") {
				t.Fatal("rate code not in the sample")
			}
			b = strings.ReplaceAll(b, "<ratePlanCode>OPRO15B<", "<ratePlanCode>NOSUCH<")
		}
		f := filepath.Join(dir, name)
		if err := os.WriteFile(f, []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
		return f
	}
	return write("kibkk1.reservation.100.xml", "100", "1201", false), write("kibkk1.reservation.300.xml", "300", "1209", bad)
}

// TestPostOlderReservationIgnore: the newest message is posted and its file sorted by its
// outcome; the older one is Ignore with its warning, also when the newest is invalid (it is
// never posted in its place) and on a re-run.
func TestPostOlderReservationIgnore(t *testing.T) {
	ctx := context.Background()
	for _, bad := range []bool{false, true} {
		older, newest := reservationVersions(t, bad)
		files := []string{older, newest}
		cloud := newFakeCloud()
		st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
		res, err := Post(ctx, files, postOptions(t, st, cloud))
		if err != nil {
			t.Fatal(err)
		}
		wantNewest, creates := FileSuccess, 1
		if bad {
			wantNewest, creates = FileFailed, 0
		}
		if res.Files[newest] != wantNewest || res.Files[older] != FileIgnore || cloud.resCreates != creates || res.Reservations.Superseded != 1 {
			t.Errorf("bad %v: newest %s, older %s, %d creates, superseded %d; %v", bad, res.Files[newest], res.Files[older], cloud.resCreates, res.Reservations.Superseded, errorsOf(res.Problems))
		}
		if !hasIssue(res.Problems, older, cancelledRID, olderWarning("reservation", 100, newest, 300)) {
			t.Errorf("bad %v: older warning missing: %+v", bad, res.Problems)
		}
		again, err := Post(ctx, files, postOptions(t, st, cloud))
		if err != nil {
			t.Fatal(err)
		}
		if again.Files[older] != FileIgnore || cloud.resCreates != creates {
			t.Errorf("bad %v: re-run older %s, %d creates", bad, again.Files[older], cloud.resCreates)
		}
	}
}

// TestPostOlderReservationCancelBlocked: cancellationSync on, the reservation's cancellation
// cannot be posted (unmapped reason), so its newest active message is not created (Failed). Its
// older message was on no list the outcomes read and stayed in the folder (NotSent); now Ignore.
func TestPostOlderReservationCancelBlocked(t *testing.T) {
	older, newest := reservationVersions(t, false)
	cancel := cancelled(t, filepath.Dir(older), "kibkk1.reservation.c.xml", "99") // label 43750339: newer
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, err := Post(context.Background(), []string{older, newest, cancel}, cancelOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if cloud.resCreates != 0 || !hasProblem(res.Problems, "not created: its cancellation") {
		t.Fatalf("%d creates; %v", cloud.resCreates, res.Problems)
	}
	if res.Files[newest] != FileFailed || res.Files[older] != FileIgnore {
		t.Errorf("newest %s, older %s: want Failed and Ignore", res.Files[newest], res.Files[older])
	}
}

// packageVersions writes two versions of package BF4$: the older (label 1533) and the newest
// (label 1600); bad gives the newest an unmapped transaction code.
func packageVersions(t *testing.T, bad bool) (older, newest string) {
	t.Helper()
	dir := t.TempDir()
	older = packageFile(t, dir, "eh.packages.1533.xml", func(s string) string { return s })
	newest = packageFile(t, dir, "eh.packages.1600.xml", func(s string) string {
		s = strings.Replace(s, "|PACKAGES|1533|", "|PACKAGES|1600|", 1)
		if bad {
			s = strings.Replace(s, "<departmentCode>2006</departmentCode>", "<departmentCode>NOPE</departmentCode>", 1)
		}
		return s
	})
	return older, newest
}

// TestPostOlderPackageIgnore: the newest version of a package is posted; the older is Ignore
// with its warning, also when the newest is invalid.
func TestPostOlderPackageIgnore(t *testing.T) {
	for _, bad := range []bool{false, true} {
		older, newest := packageVersions(t, bad)
		cloud := newFakeCloud()
		st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
		res, err := Post(context.Background(), []string{older, newest}, packagePostOptions(t, st, cloud))
		if err != nil {
			t.Fatal(err)
		}
		wantNewest, bodies := FileSuccess, 1
		if bad {
			wantNewest, bodies = FileFailed, 0
		}
		if res.Files[newest] != wantNewest || res.Files[older] != FileIgnore || len(cloud.pkgBodies) != bodies || res.Packages == nil || res.Packages.Superseded != 1 {
			t.Errorf("bad %v: newest %s, older %s, %d bodies, counts %+v", bad, res.Files[newest], res.Files[older], len(cloud.pkgBodies), res.Packages)
		}
		if !hasIssue(res.Problems, older, "BF4$", olderWarning("package", 1533, newest, 1600)) {
			t.Errorf("bad %v: older warning missing: %+v", bad, res.Problems)
		}
	}
}

// TestOlderSetAside: Update changed records = No. A reservation, a rate plan and a package in
// OPERA Cloud whose newest export changed: the newest file goes to UPDATE, the older ones leave
// the run with it, with their warnings, for Ignore (they followed it to UPDATE before). ChangedFiles,
// the post and the dry run agree; nothing is sent or planned for them.
func TestOlderSetAside(t *testing.T) {
	ctx := context.Background()
	oldR, newR := reservationVersions(t, false)
	oldP, newP := packageVersions(t, false)
	rates := rateSamples(t) // BNB: labels 197379563, 197379736 (older), 197384125 (newest)
	var newRate string
	var oldRates []string
	for _, f := range rates {
		if strings.Contains(filepath.Base(f), "197384125") {
			newRate = f
		} else {
			oldRates = append(oldRates, f)
		}
	}
	files := append([]string{oldR, newR, oldP, newP}, rates...)
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	doneOlder(t, st, store.EntityReservation, cancelledRID, oldR)
	doneOlder(t, st, store.EntityPackage, "BF4$", oldP)
	doneOlder(t, st, store.EntityRate, "BNB", oldRates[0])
	cloud := newFakeCloud()
	opt := packagePostOptions(t, st, cloud) // UpdateChanged off

	changed, older := ChangedFiles(ctx, st, files, opt.Reservation)
	if len(changed) != 3 || changed[newR] == "" || changed[newP] == "" || changed[newRate] == "" {
		t.Errorf("set aside %v", changed)
	}
	olderFiles := append([]string{oldR, oldP}, oldRates...)
	if len(older) != len(olderFiles) || !hasIssue(older, oldR, cancelledRID, olderWarning("reservation", 100, newR, 300)) ||
		!hasIssue(older, oldP, "BF4$", olderWarning("package", 1533, newP, 1600)) {
		t.Errorf("older %+v", older)
	}

	res, err := Post(ctx, files, opt)
	if err != nil {
		t.Fatal(err)
	}
	if cloud.resCreates+len(cloud.pkgBodies)+len(cloud.rateBodies) != 0 || res.Changed != 3 {
		t.Errorf("sent %d reservations, %d packages, %d rates; changed %d", cloud.resCreates, len(cloud.pkgBodies), len(cloud.rateBodies), res.Changed)
	}
	for _, f := range []string{newR, newP, newRate} {
		if res.Files[f] != FileUpdate {
			t.Errorf("%s: %s, want Update", filepath.Base(f), res.Files[f])
		}
	}
	for _, f := range olderFiles {
		if res.Files[f] != FileIgnore {
			t.Errorf("%s: %s, want Ignore", filepath.Base(f), res.Files[f])
		}
	}

	plan, err := BuildPlan(ctx, files, Options{CreateEmbedded: true, Profile: opt.Profile, Reservation: opt.Reservation,
		Package: opt.Package, Rate: opt.Rate, Workers: 2, Store: st})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Changed != 3 || len(plan.Requests) != 0 || !hasIssue(plan.Problems, oldR, cancelledRID, olderWarning("reservation", 100, newR, 300)) {
		t.Errorf("dry run: changed %d, requests %v, problems %+v", plan.Changed, ops(plan.Requests), plan.Problems)
	}
}

// TestIgnoreOlderKeptFile: an older message's file that also holds a record the run posts (a
// share message whose main guest has a newer message but whose sharer is posted from it) keeps
// that record's outcome; the others go to Ignore whatever they had.
func TestIgnoreOlderKeptFile(t *testing.T) {
	f := newFileOutcomes([]string{"share.xml", "old.xml", "older.xml"})
	f.set("share.xml", FileFailed) // its sharer was refused
	f.set("old.xml", FileFailed)
	f.ignoreOlder(map[string]bool{"share.xml": true}, []string{"share.xml", "old.xml", "older.xml", "not-in-run.xml"})
	got := f.result()
	if got["share.xml"] != FileFailed || got["old.xml"] != FileIgnore || got["older.xml"] != FileIgnore {
		t.Errorf("outcomes %v", got)
	}
	if _, ok := got["not-in-run.xml"]; ok {
		t.Error("a file of another run was sorted")
	}
}
