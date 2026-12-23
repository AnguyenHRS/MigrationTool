package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"oxi2ohip/internal/monitor"
	"oxi2ohip/internal/store"
)

// TestLeftOutOfRun: a post run folder gives the Ignore and UPDATE files, the superseded
// messages and the shares of 3+ legs, each with its V5 ID and reason; Success and Pending
// files are not left out.
func TestLeftOutOfRun(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{"in/past.xml": "Ignore", "in/changed.xml": "Update", "in/ok.xml": "Success", "in/wait.xml": "Pending"}
	issues := []map[string]string{
		{"entity": "reservation", "file": "in/past.xml", "srcId": "100", "severity": "warning", "problem": "stay is over (departed 2026-11-01); not migrated"},
		{"entity": "reservation", "file": "in/changed.xml", "srcId": "101", "severity": "warning", "problem": "changed since the create"},
		{"entity": "reservation", "file": "in/old.xml", "srcId": "102", "severity": "warning",
			"problem": "older message (OXI label 4) of the reservation; not posted, in/ok.xml (label 7) is"},
		{"entity": "reservation", "file": "in/chain.xml", "srcId": "103", "severity": "error", "field": "RoomStay/mfshareCode",
			"problem": "share partner 104 names 105, not this reservation; not combined"},
		{"entity": "reservation", "file": "in/wait.xml", "srcId": "106", "severity": "warning", "problem": "waits for profile 9"},
	}
	for name, v := range map[string]any{"files.json": files, "problems.json": issues} {
		b, _ := json.Marshal(v)
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := map[string]monitor.LeftOut{}
	for _, l := range leftOutOfRun(dir) {
		got[l.V5ID] = l
	}
	want := map[string]string{"100": monitor.LeftIgnore, "101": monitor.LeftByChoice, "102": monitor.LeftSuperseded, "103": monitor.LeftShare3}
	if len(got) != len(want) {
		t.Fatalf("left out %+v", got)
	}
	for id, kind := range want {
		if got[id].Kind != kind || got[id].Reason == "" {
			t.Errorf("%s: %+v, want kind %s", id, got[id], kind)
		}
	}
	if !strings.Contains(got["100"].Reason, "stay is over") {
		t.Errorf("Ignore reason not the file's problem: %q", got["100"].Reason)
	}
}

// TestLeftOutOfRunOlderOnce: phase 59i. An older message of a reservation is Ignore in
// files.json and has its superseded warning: it is listed once, as superseded, not also as an
// Ignore file. The warning text before 59i is still read from older run folders.
func TestLeftOutOfRunOlderOnce(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{"in/old.xml": "Ignore", "in/legacy.xml": "Ignore", "in/new.xml": "Success"}
	issues := []map[string]string{
		{"entity": "reservation", "file": "in/old.xml", "srcId": "200", "severity": "warning",
			"problem": "older message (OXI label 4) of the reservation: not posted (Ignore); the newest message is in/new.xml (label 7)"},
		{"entity": "reservation", "file": "in/legacy.xml", "srcId": "201", "severity": "warning",
			"problem": "older message (OXI label 3) of the reservation; not posted, in/new.xml (label 7) is"},
	}
	for name, v := range map[string]any{"files.json": files, "problems.json": issues} {
		b, _ := json.Marshal(v)
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := leftOutOfRun(dir)
	if len(got) != 2 {
		t.Fatalf("want each older file once: %+v", got)
	}
	for _, l := range got {
		if l.Kind != monitor.LeftSuperseded {
			t.Errorf("%s: kind %s, want %s", l.File, l.Kind, monitor.LeftSuperseded)
		}
	}
}

func verifyFixtures(readAt time.Time, missing bool) (tracking, avail string) {
	rows := `[]`
	if missing {
		rows = `[{"kind":"missing","v5Id":"7","arrival":"2026-12-01","departure":"2026-12-03","roomType":"DXK","issue":"not sent yet","problems":["not sent yet"],"next":"","link":"post","fields":[]}]`
	}
	at := readAt.UTC().Format(time.RFC3339Nano)
	tracking = fmt.Sprintf(`{"summary":{"posted":2},"rows":%s,"readback":[{"from":"2026-11-09","to":"2027-11-09","readAt":%q,"count":2}]}`, rows, at)
	avail = fmt.Sprintf(`{"summary":{"cells":4,"same":4},"readback":[{"from":"2026-11-09","to":"2027-11-09","readAt":%q}],`+
		`"balance":{"cells":[],"notExplained":0,"reservations":[],"v5Check":{"cells":4,"explained":4,"remainder":0}}}`, at)
	return
}

// TestVerifyAndMarkComplete: Verify runs both monitors offline on the remembered files;
// "Mark migration complete" is refused while a check fails or the Hotel ID is not typed, then
// stored in hotel.json and shown on the card; a later post keeps the mark and is flagged, and
// makes the OPERA Cloud read stale.
func TestVerifyAndMarkComplete(t *testing.T) {
	root := legacySetup(t)
	a, f := hotelsApp(t, root)
	extract := filepath.Join(root, "in", "future.csv")
	report := filepath.Join(root, "in", "detail_avail.txt")
	for _, p := range []string{extract, report} {
		os.WriteFile(p, []byte("x"), 0o644)
		old := time.Now().Add(-2 * time.Hour)
		os.Chtimes(p, old, old)
	}
	// The balance is saved first without an extract: since 20o an empty extract saved on either
	// screen clears the one value, and the balance must use the extract chosen in tracking.
	if err := a.SetAvailabilityInputs(AvailabilityFiles{Report: report}); err != nil {
		t.Fatal(err)
	}
	if err := a.SetTrackingFiles(extract, ""); err != nil {
		t.Fatal(err)
	}
	f.tracking, f.avail = verifyFixtures(time.Now().Add(-time.Hour), true)

	r, err := a.Verify()
	if err != nil {
		t.Fatal(err)
	}
	if r.Complete || r.Checks[0].Pass || !r.Checks[1].Pass || !r.Checks[2].Pass || !r.Checks[3].Pass {
		t.Fatalf("want only posted failing: %+v", r.Checks)
	}
	var avArgs []string
	for _, c := range f.calls {
		if slices.Contains(c, "monitor") {
			if slices.Contains(c, "--refresh") {
				t.Errorf("offline Verify refreshed: %v", c)
			}
			if slices.Contains(c, "availability") {
				avArgs = c
			}
		}
	}
	if !slices.Contains(avArgs, extract) {
		t.Errorf("the balance did not get the tracking's extract: %v", avArgs)
	}
	if _, err := a.MarkComplete("HRSSG"); err == nil || !strings.Contains(err.Error(), "not complete") {
		t.Fatalf("marked with a failing check: %v", err)
	}

	f.tracking, f.avail = verifyFixtures(time.Now().Add(-time.Hour), false)
	// Phase 21d: an open step in the job store blocks the mark, whatever else passes.
	storePath := filepath.Join(root, hotelsDir, "HRSSG-UAT", "store", "store.db")
	os.Remove(storePath) // the legacy fixture's placeholder bytes
	ctx := context.Background()
	st, err := store.Open(storePath)
	if err != nil {
		t.Fatal(err)
	}
	link, _ := st.Enqueue(ctx, store.EntityReservation, "2", store.StepBlockLink, "r2.xml", "GRP1|h")
	st.Wait(ctx, link, []string{"block:GRP1"})
	st.Close()
	if r, err := a.Verify(); err != nil || r.Complete || r.Checks[4].ID != monitor.CheckOpen || r.Checks[4].Pass {
		t.Fatalf("open step passed: %+v %v", r.Checks, err)
	}
	if _, err := a.MarkComplete("hrssg"); err == nil || !strings.Contains(err.Error(), "No open steps") {
		t.Fatalf("marked with an open step: %v", err)
	}
	st, _ = store.Open(storePath) // the block is posted: the link is done
	link, _ = st.Release(ctx, link)
	link, _ = st.Begin(ctx, link)
	if _, err := st.Done(ctx, link, "9002"); err != nil {
		t.Fatal(err)
	}
	st.Close()

	// Phase 62c (F-06): the ledgers were never compared nor marked as not used. Before 62c every
	// check passed here.
	if _, err := a.MarkComplete("hrssg"); err == nil || err.Error() != "the migration is not complete: Ledgers match V5; In house matches V5" {
		t.Fatalf("marked with the ledgers not checked: %v", err)
	}
	for _, l := range ledgers {
		if err := a.SetLedgerNotUsed(l.kind, true); err != nil {
			t.Fatal(err)
		}
	}
	// Phase 62g: the guests in house were not checked either. The mark "no guests in house" needs
	// a read of OPERA Cloud that shows nobody.
	if _, err := a.MarkComplete("hrssg"); err == nil || err.Error() != "the migration is not complete: In house matches V5" {
		t.Fatalf("marked with the guests in house not checked: %v", err)
	}
	if err := a.SetNoGuestsInHouse(true); err != nil {
		t.Fatal(err)
	}
	if r, err := a.Verify(); err != nil || r.InHouse.Situation != monitor.InHouseStale {
		t.Fatalf("never read: %+v %v", r.InHouse, err)
	}
	st, _ = store.Open(storePath)
	if err := st.ReplaceInHouseReadback(ctx, "r1", "2026-11-09", nil); err != nil {
		t.Fatal(err)
	}
	st.Close()
	if _, err := a.MarkComplete("OTHER"); err == nil {
		t.Fatal("marked without the Hotel ID")
	}
	card, err := a.MarkComplete("hrssg")
	if err != nil {
		t.Fatal(err)
	}
	if card.Completed == nil || card.PostedSinceComplete || card.OpenSteps != 0 || !strings.Contains(card.Completed.Summary, "2 future reservations posted") {
		t.Fatalf("card %+v", card.Completed)
	}
	if !strings.Contains(card.Completed.Summary, "In house: No guests in house") {
		t.Fatalf("summary %q", card.Completed.Summary)
	}
	raw, _ := os.ReadFile(filepath.Join(root, hotelsDir, "HRSSG-UAT", hotelFile))
	if !strings.Contains(string(raw), `"completed"`) || !strings.Contains(string(raw), `"noGuests": true`) {
		t.Fatalf("hotel.json without the mark: %s", raw)
	}
	if h, err := readHotel(filepath.Join(root, hotelsDir, "HRSSG-UAT")); err != nil || h.Completed == nil {
		t.Fatalf("hotel.json read back: %+v %v", h, err)
	}

	// A post after the mark: the mark stays, flagged, and the read is now older than the post.
	// An open step after the mark (a mark made before phase 21d): the mark stays, the card
	// counts the step so Verify is asked again, and Verify no longer passes.
	st, _ = store.Open(storePath)
	st.Enqueue(ctx, store.EntityProfile, "4", store.StepKeywords, "p4.xml", "h")
	st.Close()
	if c := a.Hotel(); c.Completed == nil || c.OpenSteps != 1 || c.PostedSinceComplete {
		t.Fatalf("open step after the mark: %+v open %d", c.Completed, c.OpenSteps)
	}
	if r, err := a.Verify(); err != nil || r.Complete || r.Completed == nil {
		t.Fatalf("verify with an open step after the mark: %+v %v", r, err)
	}

	time.Sleep(1100 * time.Millisecond) // the mark has whole seconds
	// A ledger line posted after the mark (phase 62c) is flagged too; it is no main post, so the
	// reservations read before it stay fresh.
	st, _ = store.Open(storePath)
	dep, _ := st.Enqueue(ctx, store.EntityDeposit, "9", store.StepDeposit, "dep.csv", "h")
	dep, _ = st.Begin(ctx, dep)
	if _, err := st.Done(ctx, dep, "9002"); err != nil {
		t.Fatal(err)
	}
	st.Close()
	if c := a.Hotel(); c.Completed == nil || !c.PostedSinceComplete {
		t.Fatalf("after a later ledger posting %+v %v", c.Completed, c.PostedSinceComplete)
	}
	if r, err := a.Verify(); err != nil || !r.PostedSinceComplete || !r.Checks[3].Pass || r.Checks[5].ID != monitor.CheckLedgers || r.Checks[5].Pass {
		t.Fatalf("verify after a later ledger posting: %+v %v", r, err)
	}
	st, err = store.Open(storePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.StartRun(context.Background(), "20261109-120000", "post"); err != nil {
		t.Fatal(err)
	}
	st.Close()
	if c := a.Hotel(); c.Completed == nil || !c.PostedSinceComplete {
		t.Fatalf("after a later post %+v %v", c.Completed, c.PostedSinceComplete)
	}
	r, err = a.Verify()
	if err != nil {
		t.Fatal(err)
	}
	if r.Complete || r.Checks[3].Pass || !r.PostedSinceComplete || r.Completed == nil {
		t.Fatalf("stale read passed: %+v", r)
	}
}

// TestVerifyInHouse (phase 62g): the differences of the in-house comparison are listed, accepted
// with a reason for exactly those rows, and asked again when they change.
func TestVerifyInHouse(t *testing.T) {
	root := legacySetup(t)
	a, f := hotelsApp(t, root)
	storePath := filepath.Join(root, hotelsDir, "HRSSG-UAT", "store", "store.db")
	os.Remove(storePath) // the legacy fixture's placeholder bytes
	extract := filepath.Join(root, "in", "inhouse.csv")
	os.WriteFile(extract, []byte("x"), 0o644)
	old := time.Now().Add(-time.Hour)
	os.Chtimes(extract, old, old)
	if err := a.SetInHouseFile(extract); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	st, err := store.Open(storePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceInHouseReadback(ctx, "r1", "2026-11-09", []store.Readback{{DstID: "902"}}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	extra := `{"summary":{"inV5":1,"ok":1,"needAttention":1,"byState":{"extra":1}},"rows":[` +
		`{"state":"extra","ocId":"%s","room":"0102","fields":[]},{"state":"inHouse","v5Id":"1","ocId":"901","fields":[]}]}`
	f.inhouse = fmt.Sprintf(extra, "902")

	r, err := a.Verify()
	if err != nil {
		t.Fatal(err)
	}
	v := r.InHouse
	if v.Pass || v.Situation != monitor.InHouseDiffers || len(v.Rows) != 1 || v.Rows[0].OCID != "902" || v.Fingerprint == "" ||
		r.Checks[6].ID != monitor.CheckInHouse || r.Checks[6].Pass {
		t.Fatalf("%+v %+v", v, r.Checks)
	}
	if err := a.AcceptInHouse(v.Fingerprint, " "); err == nil {
		t.Fatal("accepted without a reason")
	}
	if err := a.AcceptInHouse("other", "a walk-in"); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("accepted other differences: %v", err)
	}
	if err := a.AcceptInHouse(v.Fingerprint, "a walk-in"); err != nil {
		t.Fatal(err)
	}
	h, err := readHotel(filepath.Join(root, hotelsDir, "HRSSG-UAT"))
	if err != nil || h.InHouse == nil || h.InHouse.Reason != "a walk-in" {
		t.Fatalf("hotel.json: %+v %v", h.InHouse, err)
	}
	if r, err := a.Verify(); err != nil || !r.InHouse.Pass || r.InHouse.Situation != monitor.InHouseAccepted || r.InHouse.Reason != "a walk-in" {
		t.Fatalf("%+v %v", r.InHouse, err)
	}
	f.inhouse = fmt.Sprintf(extra, "903")
	if r, err := a.Verify(); err != nil || r.InHouse.Pass || r.InHouse.Reason != "" {
		t.Fatalf("another guest passed: %+v %v", r.InHouse, err)
	}
	f.inhouse = fmt.Sprintf(extra, "902")
	if err := a.WithdrawInHouse(); err != nil {
		t.Fatal(err)
	}
	if r, err := a.Verify(); err != nil || r.InHouse.Pass {
		t.Fatalf("after withdraw: %+v %v", r.InHouse, err)
	}
	// Read back again reads the in-house list: with the extract, and alone without one.
	for _, want := range []string{extract, ""} {
		if err := a.SetInHouseFile(want); err != nil {
			t.Fatal(err)
		}
		f.calls = nil
		if _, err := a.VerifyRefresh(); err != nil {
			t.Fatal(err)
		}
		found := false
		for _, c := range f.calls {
			if i := slices.Index(c, "inhouse"); i >= 0 && slices.Contains(c, "--refresh") {
				found = true
				if (want != "") != slices.Contains(c[i:], want) {
					t.Errorf("extract %q: %v", want, c[i:])
				}
			}
		}
		if !found {
			t.Errorf("extract %q: the in-house list was not read: %v", want, f.calls)
		}
	}
}

// TestHotelWithoutCompletion: a hotel.json from before phase 20h loads, with no mark.
func TestHotelWithoutCompletion(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "H1-UAT")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, hotelFile), []byte(`{"created":"2026-11-07","hotelId":"H1","mappingFrom":"HRSSG-UAT","production":false}`), 0o644)
	h, err := readHotel(dir)
	if err != nil || h.Completed != nil {
		t.Fatalf("%+v %v", h, err)
	}
}

// TestLeftOutOptionsOnlyFromAPost: the post options count as off only when a post ran with them
// off; with no post from Step 5 (whatever the settings file says) both count as on.
func TestLeftOutOptionsOnlyFromAPost(t *testing.T) {
	a, _, root := testApp(t)
	os.WriteFile(filepath.Join(root, "settings.json"), []byte(`{"combineShares":false,"cancellationSync":false}`), 0o644)
	if _, combine, cancel := a.leftOut(); !combine || !cancel {
		t.Fatalf("no post: combine %v cancel %v, want both on", combine, cancel)
	}
	run := filepath.Join(root, "runs", "20261109-120000")
	os.MkdirAll(run, 0o755)
	os.WriteFile(filepath.Join(run, "summary.json"), []byte(`{"mode":"post","shares":{"combined":1}}`), 0o644)
	a.mu.Lock()
	a.lastPost[a.abs("in")] = run
	a.mu.Unlock()
	if _, combine, cancel := a.leftOut(); !combine || cancel {
		t.Fatalf("post with sync off: combine %v cancel %v, want on, off", combine, cancel)
	}
}

// TestVerifyChildAges (phase 26b, docs/child-ages.md rule 5): Verify lists the child ages
// adjusted or assumed that the posts kept in the hotel's job store; no store yet = none.
func TestVerifyChildAges(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "store.db")
	if got := childAgesIn(path); got == nil || len(got) != 0 {
		t.Fatalf("no store: %#v, want an empty list", got)
	}
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	st.SetChildAgeNotes(ctx, "1", "in/r1.xml", []string{"child age 12 is outside the OPERA Cloud child buckets (0–6, 7–11): sent as 11"})
	st.SetChildAgeNotes(ctx, "2", "in/r2.xml", []string{"2 children in no V5 bucket: age 8 assumed (childAgeNoBucket)"})
	st.Close()
	got := childAgesIn(path)
	if len(got) != 2 || got[0].V5ID != "1" || !strings.Contains(got[0].Note, "sent as 11") || got[1].File != "in/r2.xml" {
		t.Fatalf("notes %+v", got)
	}
}
