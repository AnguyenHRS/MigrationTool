package orchestrator

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Phase 58b: V5 cancels a main guest with a CANCEL message of the main guest only (PDXSIN-PRD
// pdxsin.reservation.28934481.xml); its sharers, embedded in its earlier message and joined by
// the share step, are cancelled with it unless V5 still holds them.

// sharerCancelOptions: cancellationSync and combineShares on, SHARE mapped to NORATE.
func sharerCancelOptions(t *testing.T, st *store.Store, cloud Cloud) PostOptions {
	t.Helper()
	o := cancelOptions(t, st, cloud)
	o.CombineShares = true
	o.Reservation.ShareRoomless = true
	withShareRate(t, &o)
	return o
}

// postEmbeddedShare posts an in-house share message of main guest 30081651 with sharers and
// joins them; it returns the cancel message of the main guest only, not posted yet.
func postEmbeddedShare(t *testing.T, st *store.Store, cloud *fakeCloud, sharers ...string) string {
	t.Helper()
	res, err := Post(context.Background(), []string{hostFile(t, sharers...)}, sharerCancelOptions(t, st, cloud))
	if err != nil || res.Shares == nil || *res.Shares != (ShareCounts{Created: len(sharers)}) {
		t.Fatalf("share message: %v %+v %v", err, res.Shares, errorsOf(res.Problems))
	}
	return cancelled(t, t.TempDir(), "c.xml", "03")
}

func cloudID(t *testing.T, st *store.Store, rid string) string {
	t.Helper()
	id, ok, err := st.DstID(context.Background(), store.EntityReservation, rid)
	if err != nil || !ok {
		t.Fatalf("%s not in the store: %v", rid, err)
	}
	return id
}

// cancelBodyOf is the cancel body the fake cloud got for a cloud reservation ("" when none).
func cancelBodyOf(cloud *fakeCloud, id string) string {
	for _, b := range cloud.cancelBodies {
		if strings.HasPrefix(b, id+" ") {
			return b
		}
	}
	return ""
}

// TestCancelMainCancelsEmbeddedSharers: the cancel message of the main guest only cancels the
// main guest and each embedded sharer, with the main guest's reason and description and without
// its V5 cancellation number (decision (a), 2026-12-05); one warning per sharer; a re-run sends
// nothing.
func TestCancelMainCancelsEmbeddedSharers(t *testing.T) {
	for _, sharers := range [][]string{{"30081698"}, {"30081698", "30081699"}} {
		t.Run(strconv.Itoa(len(sharers))+" sharers", func(t *testing.T) {
			ctx := context.Background()
			cloud := newFakeCloud()
			st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
			cancelFile := postEmbeddedShare(t, st, cloud, sharers...)
			files := []string{cancelFile}
			res, err := Post(ctx, files, sharerCancelOptions(t, st, cloud))
			if err != nil {
				t.Fatal(err)
			}
			if *res.Cancels != (CancelCounts{Cancelled: 1 + len(sharers)}) || len(cloud.cancelBodies) != 1+len(sharers) || len(errorsOf(res.Problems)) != 0 {
				t.Fatalf("%+v, %d cancels; %v", res.Cancels, len(cloud.cancelBodies), errorsOf(res.Problems))
			}
			if !strings.Contains(cancelBodyOf(cloud, cloudID(t, st, cancelledRID)), `"externalCancellationId":"9001"`) {
				t.Errorf("main guest's cancel keeps its V5 number: %v", cloud.cancelBodies)
			}
			for _, s := range sharers {
				id := cloudID(t, st, s)
				body := cancelBodyOf(cloud, id)
				if !strings.Contains(body, `"reason":{"code":"CXL","description":"Weather"}`) || strings.Contains(body, "externalCancellationId") {
					t.Errorf("sharer %s cancel body %q", s, body)
				}
				if cloud.stays[id].Status != "Cancelled" {
					t.Errorf("sharer %s is %s", s, cloud.stays[id].Status)
				}
				if !hasProblem(res.Problems, "sharer "+s+" of cancelled main guest "+cancelledRID+" cancelled (cloud "+id+")") {
					t.Errorf("no warning for sharer %s: %v", s, res.Problems)
				}
				j, _, _ := st.Get(ctx, store.EntityReservation, s, store.StepCancel)
				if j.Status != store.Done || j.File != cancelFile {
					t.Errorf("sharer %s cancel job %+v", s, j)
				}
			}
			if res.Files[cancelFile] != FileSuccess {
				t.Errorf("file outcome %s", res.Files[cancelFile])
			}

			again, _ := Post(ctx, files, sharerCancelOptions(t, st, cloud))
			if *again.Cancels != (CancelCounts{Existing: 1 + len(sharers)}) || len(cloud.cancelBodies) != 1+len(sharers) {
				t.Errorf("re-run: %+v, %d cancels; %v", again.Cancels, len(cloud.cancelBodies), again.Problems)
			}
		})
	}
}

// ownMessage writes a live message of V5 reservation rid of its own (sample 30081651 renumbered).
func ownMessage(t *testing.T, rid string) string {
	t.Helper()
	b := strings.ReplaceAll(string(mustRead(t, filepath.Join(testdata, "samples", "reservation", cancelledRID+".xml"))), cancelledRID, rid)
	f := filepath.Join(t.TempDir(), rid+".xml")
	if err := os.WriteFile(f, []byte(b), 0o644); err != nil {
		t.Fatal(err)
	}
	return f
}

// TestCancelMainKeepsHeldSharer: a sharer the run still holds as a live message of its own
// (here set aside as changed, Update changed records = No) is V5's: it is not cancelled; the
// other sharer is.
func TestCancelMainKeepsHeldSharer(t *testing.T) {
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	cancelFile := postEmbeddedShare(t, st, cloud, "30081698", "30081699")
	res, err := Post(context.Background(), []string{cancelFile, ownMessage(t, "30081698")}, sharerCancelOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if *res.Cancels != (CancelCounts{Cancelled: 2}) || cancelBodyOf(cloud, cloudID(t, st, "30081698")) != "" || cancelBodyOf(cloud, cloudID(t, st, "30081699")) == "" {
		t.Errorf("%+v %v; %v", res.Cancels, cloud.cancelBodies, res.Problems)
	}
}

// TestCancelMainOlderMessageInRun: the main guest's earlier share message in the same run as its
// cancel does not hold the sharers: the cancel replaces that message, so they are cancelled.
func TestCancelMainOlderMessageInRun(t *testing.T) {
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	host := hostFile(t, "30081698")
	if res, _ := Post(context.Background(), []string{host}, sharerCancelOptions(t, st, cloud)); *res.Shares != (ShareCounts{Created: 1}) {
		t.Fatalf("share message: %+v %v", res.Shares, errorsOf(res.Problems))
	}
	res, _ := Post(context.Background(), []string{host, cancelled(t, filepath.Dir(host), "c.xml", "03")}, sharerCancelOptions(t, st, cloud))
	if *res.Cancels != (CancelCounts{Cancelled: 2}) || cancelBodyOf(cloud, cloudID(t, st, "30081698")) == "" {
		t.Errorf("%+v %v; %v", res.Cancels, cloud.cancelBodies, errorsOf(res.Problems))
	}
}

// TestCancelMainSharerOwnCancel: a sharer whose own cancel message is in the run is cancelled by
// it, once.
func TestCancelMainSharerOwnCancel(t *testing.T) {
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	cancelFile := postEmbeddedShare(t, st, cloud, "30081698")
	own := ownMessage(t, "30081698")
	b := strings.Replace(string(mustRead(t, own)), `reservationStatusType="RESERVED"`, `reservationStatusType="CANCELED"`, 1)
	b = strings.Replace(b, "</Reservation>", "<cancellationID>9002</cancellationID><mfCancellationCode>03</mfCancellationCode></Reservation>", 1)
	os.WriteFile(own, []byte(b), 0o644)
	res, _ := Post(context.Background(), []string{cancelFile, own}, sharerCancelOptions(t, st, cloud))
	body := cancelBodyOf(cloud, cloudID(t, st, "30081698"))
	if *res.Cancels != (CancelCounts{Cancelled: 2}) || len(cloud.cancelBodies) != 2 || !strings.Contains(body, `"externalCancellationId":"9002"`) {
		t.Errorf("%+v %v; %v", res.Cancels, cloud.cancelBodies, errorsOf(res.Problems))
	}
}

// TestCancelMainTwoFilePairUntouched: the partner of a share in files of their own is never
// cancelled with the main guest: V5 sends its own cancel.
func TestCancelMainTwoFilePairUntouched(t *testing.T) {
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	if res, _ := Post(context.Background(), shareFiles(t, "30081651", "30081652"), sharerCancelOptions(t, st, cloud)); *res.Shares != (ShareCounts{Created: 1}) {
		t.Fatalf("pair: %+v %v", res.Shares, errorsOf(res.Problems))
	}
	res, _ := Post(context.Background(), []string{cancelled(t, t.TempDir(), "c.xml", "03")}, sharerCancelOptions(t, st, cloud))
	if *res.Cancels != (CancelCounts{Cancelled: 1}) || len(cloud.cancelBodies) != 1 || cancelBodyOf(cloud, cloudID(t, st, "30081651")) == "" {
		t.Errorf("%+v %v", res.Cancels, cloud.cancelBodies)
	}
}

// TestCancelMainSharerStates: a sharer cancelled in OPERA Cloud already is done with no call; one
// in house fails and is reported on the main guest's cancel file; one whose join was broken
// since is no longer the main guest's and is not touched.
func TestCancelMainSharerStates(t *testing.T) {
	for _, tc := range []struct {
		name  string
		set   func(t *testing.T, st *store.Store, cloud *fakeCloud, id string)
		want  CancelCounts
		calls int
		issue string
	}{
		{"cancelled already", func(t *testing.T, st *store.Store, cloud *fakeCloud, id string) {
			cloud.stays[id] = ohip.ReservationStay{Status: "Cancelled"}
		}, CancelCounts{Cancelled: 1, Existing: 1}, 1, ""},
		{"in house", func(t *testing.T, st *store.Store, cloud *fakeCloud, id string) {
			cloud.stays[id] = ohip.ReservationStay{Status: "InHouse"}
		}, CancelCounts{Cancelled: 1, Failed: 1}, 1, "is InHouse: not cancelled"},
		{"join broken", func(t *testing.T, st *store.Store, cloud *fakeCloud, id string) {
			if ok, err := st.MarkCombineBroken(context.Background(), "30081698", cloudID(t, st, cancelledRID)); !ok || err != nil {
				t.Fatal(ok, err)
			}
		}, CancelCounts{Cancelled: 1}, 1, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cloud := newFakeCloud()
			st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
			cancelFile := postEmbeddedShare(t, st, cloud, "30081698")
			tc.set(t, st, cloud, cloudID(t, st, "30081698"))
			res, _ := Post(context.Background(), []string{cancelFile}, sharerCancelOptions(t, st, cloud))
			if *res.Cancels != tc.want || len(cloud.cancelBodies) != tc.calls {
				t.Errorf("%+v, %v; %v", res.Cancels, cloud.cancelBodies, res.Problems)
			}
			if tc.issue != "" && (!hasProblem(res.Problems, tc.issue) || res.Files[cancelFile] == FileSuccess) {
				t.Errorf("not reported on %s (%s): %v", cancelFile, res.Files[cancelFile], res.Problems)
			}
		})
	}
}

// TestCancelMainSharersDryRun: the dry run plans and counts the sharer cancels from the job
// store (OPERA Cloud is not read) and names them; after the live post it plans none.
func TestCancelMainSharersDryRun(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	sharers := []string{"30081698", "30081699"}
	cancelFile := postEmbeddedShare(t, st, cloud, sharers...)
	opt := options(t, 4, st)
	opt.Reservation.Resolver.Mapping.Files[mapping.CancellationReasonFile] = cancelOptions(t, nil, nil).Reservation.Resolver.Mapping.File(mapping.CancellationReasonFile)
	opt.Reservation.CancellationSync = true
	reads := cloud.stayReads
	p, err := BuildPlan(ctx, []string{cancelFile}, opt)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, r := range p.Requests {
		if r.Operation == "postCancelReservation" {
			b, _ := json.Marshal(r.Body)
			if r.SrcID != cancelledRID && strings.Contains(string(b), "externalCancellationId") {
				t.Errorf("sharer %s planned with a cancellation number: %s", r.SrcID, b)
			}
			paths = append(paths, r.SrcID+" "+r.Path)
		}
	}
	want := []string{cancelledRID + " /rsv/v1/hotels/AJM/reservations/" + transform.ReservationPlaceholder(cancelledRID) + "/cancellations"}
	for _, s := range sharers {
		want = append(want, s+" /rsv/v1/hotels/AJM/reservations/"+cloudID(t, st, s)+"/cancellations")
		if !hasProblem(p.Problems, "sharer "+s+" of cancelled main guest "+cancelledRID+" is cancelled with it") {
			t.Errorf("sharer %s not named: %v", s, p.Problems)
		}
	}
	if strings.Join(paths, "\n") != strings.Join(want, "\n") || p.Operations.Cancels != 3 || cloud.stayReads != reads {
		t.Errorf("planned\n%s\nwant\n%s\ncounted %d, %d reads", strings.Join(paths, "\n"), strings.Join(want, "\n"), p.Operations.Cancels, cloud.stayReads-reads)
	}

	if _, err := Post(ctx, []string{cancelFile}, sharerCancelOptions(t, st, cloud)); err != nil {
		t.Fatal(err)
	}
	p, _ = BuildPlan(ctx, []string{cancelFile}, opt)
	if n := cancelRequests(p.Requests); n != 0 || p.Operations.Cancels != 0 {
		t.Errorf("after the post: %d planned, %d counted", n, p.Operations.Cancels)
	}
}
