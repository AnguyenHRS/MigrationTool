package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const guestCSV = "CONFIRMATION_NO,CURRENCY,GUEST_BALANCE,FOLIO_VIEW,ROOM\n1,SGD,5,1,0101\n2,SGD,6,1,0102\n3,SGD,7,1,0103\n"

// TestUtilityWaitingRemembered: a ledger check keeps its Waiting lines for that file; they
// survive a restart, are not shown for another file or another hotel, and a check without
// waiting lines clears them. Room status has none.
func TestUtilityWaitingRemembered(t *testing.T) {
	root := legacySetup(t)
	a, f := hotelsApp(t, root)
	csv := filepath.Join(root, "in", "Guest_Ledger.csv")
	os.WriteFile(csv, []byte(guestCSV), 0o644)

	f.checkOut = `[{"key":"1/1","line":2,"status":"Ready"},{"key":"2/1","line":3,"status":"Waiting"},{"key":"3/1","line":4,"status":"Waiting"}]`
	a.UtilityCheck("guest-ledger", csv)
	want := []WaitingLine{{Key: "2/1", Line: 3}, {Key: "3/1", Line: 4}}
	if w := a.UtilityWaiting("guest-ledger", csv); !slices.Equal(w, want) {
		t.Fatalf("waiting %v", w)
	}
	if w := a.UtilityWaiting("guest-ledger", filepath.Join(root, "in", "other.csv")); len(w) != 0 {
		t.Errorf("another file: %v", w)
	}
	a.UtilityCheck("room-status", csv)
	if w := a.UtilityWaiting("room-status", csv); len(w) != 0 {
		t.Errorf("room status waiting: %v", w)
	}

	b, _ := hotelsApp(t, root) // restart
	if w := b.UtilityWaiting("guest-ledger", csv); !slices.Equal(w, want) {
		t.Errorf("after a restart: %v", w)
	}
	b.AddHotel(AddHotelRequest{HotelID: "OTHER", MappingFrom: "HRSSG-UAT"})
	if _, err := b.SelectHotel("OTHER-UAT"); err != nil {
		t.Fatal(err)
	}
	if w := b.UtilityWaiting("guest-ledger", csv); len(w) != 0 {
		t.Errorf("another hotel sees the waiting lines: %v", w)
	}

	f.checkOut = `[{"key":"1/1","line":2,"status":"Done"}]`
	a.UtilityCheck("guest-ledger", csv)
	if w := a.UtilityWaiting("guest-ledger", csv); len(w) != 0 {
		t.Errorf("not cleared: %v", w)
	}
}

// TestUtilityRecheckWaiting: checking the waiting lines again sorts them into Ready now, still
// waiting and other; a line whose key changed (edited file) is never Ready.
func TestUtilityRecheckWaiting(t *testing.T) {
	a, f, root := testApp(t)
	csv := filepath.Join(root, "in", "Guest_Ledger.csv")
	os.WriteFile(csv, []byte(guestCSV), 0o644)
	if _, err := a.UtilityRecheckWaiting("guest-ledger", csv); err == nil {
		t.Error("recheck without waiting lines")
	}
	if _, err := a.UtilityRecheckWaiting("room-status", csv); err == nil {
		t.Error("recheck of room status")
	}
	f.checkOut = `[{"key":"2/1","line":3,"status":"Waiting"},{"key":"3/1","line":4,"status":"Waiting"},{"key":"4/1","line":5,"status":"Waiting"},{"key":"5/1","line":6,"status":"Waiting"}]`
	a.UtilityCheck("guest-ledger", csv)

	f.checkOut = `[{"key":"2/1","line":3,"status":"Ready"},{"key":"3/1","line":4,"status":"Waiting","problem":"not in house"},{"key":"4/1","line":5,"status":"Done"},{"key":"9/1","line":6,"status":"Ready"}]`
	r, err := a.UtilityRecheckWaiting("guest-ledger", csv)
	if err != nil {
		t.Fatal(err)
	}
	lines := func(ls []LineStatus) (n []int) {
		for _, l := range ls {
			n = append(n, l.Line)
		}
		return n
	}
	if !slices.Equal(lines(r.NowReady), []int{3}) || !slices.Equal(lines(r.StillWaiting), []int{4}) || !slices.Equal(lines(r.Other), []int{5, 6}) {
		t.Errorf("recheck %+v", r)
	}
	if r.StillWaiting[0].Problem != "not in house" || r.Other[1].Status != "Gone" {
		t.Errorf("details %+v", r)
	}
	if w := a.UtilityWaiting("guest-ledger", csv); !slices.Equal(w, []WaitingLine{{Key: "3/1", Line: 4}}) {
		t.Errorf("remembered after the recheck: %v", w)
	}
}

// TestUtilityPostWaitingOnlyReady: only the lines the last recheck found Ready are posted (with
// --lines); a still-waiting line, a changed file, or another check since refuse with nothing sent.
func TestUtilityPostWaitingOnlyReady(t *testing.T) {
	root := legacySetup(t)
	a, f := hotelsApp(t, root)
	csv := filepath.Join(root, "in", "Guest_Ledger.csv")
	os.WriteFile(csv, []byte(guestCSV), 0o644)
	f.checkOut = `[{"key":"2/1","line":3,"status":"Waiting"},{"key":"3/1","line":4,"status":"Waiting"}]`
	a.UtilityCheck("guest-ledger", csv)
	if _, err := a.UtilityPostWaiting("guest-ledger", csv, []int{3}, "hrssg"); err == nil {
		t.Error("post before a recheck")
	}
	f.checkOut = `[{"key":"2/1","line":3,"status":"Ready"},{"key":"3/1","line":4,"status":"Waiting"}]`
	if _, err := a.UtilityRecheckWaiting("guest-ledger", csv); err != nil {
		t.Fatal(err)
	}

	posts := func() (n int) {
		for _, c := range f.calls {
			if slices.Contains(c, "post") {
				n++
			}
		}
		return n
	}
	for _, bad := range [][]int{{4}, {3, 4}, {2}, nil} {
		if _, err := a.UtilityPostWaiting("guest-ledger", csv, bad, "HRSSG"); err == nil {
			t.Errorf("lines %v posted", bad)
		}
	}
	for _, code := range []string{"", "OTHER"} {
		if _, err := a.UtilityPostWaiting("guest-ledger", csv, []int{3}, code); err == nil || !strings.Contains(err.Error(), "hotel code HRSSG") {
			t.Errorf("hotel code %q: %v", code, err)
		}
	}
	if posts() != 0 {
		t.Fatalf("a refused post reached the CLI: %v", f.calls)
	}

	f.postOut = `{"mode":"post","rows":[{"key":"2/1","line":3,"status":"Changed"},{"key":"3/1","line":4,"status":"Waiting"}]}`
	if _, err := a.UtilityPostWaiting("guest-ledger", csv, []int{3}, "hrssg"); err != nil {
		t.Fatal(err)
	}
	last := f.calls[len(f.calls)-1]
	if i := slices.Index(last, "--lines"); i < 0 || last[i+1] != "3" || slices.Contains(last, "--dry-run") {
		t.Errorf("post args %v", last)
	}
	if w := a.UtilityWaiting("guest-ledger", csv); !slices.Equal(w, []WaitingLine{{Key: "3/1", Line: 4}}) {
		t.Errorf("waiting after the post: %v", w)
	}
	if _, err := a.UtilityPostWaiting("guest-ledger", csv, []int{3}, "hrssg"); err == nil || !strings.Contains(err.Error(), "again first") {
		t.Errorf("second post without a recheck: %v", err)
	}

	// A file edited after the recheck refuses.
	a.UtilityRecheckWaiting("guest-ledger", csv)
	os.WriteFile(csv, []byte(guestCSV+"4,SGD,8,1,0104\n"), 0o644)
	n := posts()
	if _, err := a.UtilityPostWaiting("guest-ledger", csv, []int{3}, "hrssg"); err == nil || posts() != n {
		t.Errorf("changed file posted: %v", err)
	}
}

// TestUtilityOverview: the five utilities in menu order, each with its file, post gate, waiting
// count and newest run and compare (the main post's summary, without a kind, is skipped).
func TestUtilityOverview(t *testing.T) {
	a, f, root := testApp(t)
	a.paths.Store = filepath.Join(root, "runs", "store.db")
	write := func(rel, body string) {
		p := filepath.Join(root, "runs", rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(body), 0o644)
	}
	write("20261101-100000/summary.json", `{"kind":"guest-ledger","mode":"dry-run","summary":{"done":1}}`)
	write("20261102-100000/summary.json", `{"kind":"guest-ledger","mode":"post","summary":{"changed":2,"waiting":1}}`)
	write("20261103-100000/summary.json", `{"mode":"post","summary":{"created":5}}`)
	write("20261103-110000/compare.json", `{"kind":"guest-ledger","summary":{"Match":4}}`)
	write("20261104-100000/summary.json", `{"kind":"unknown","mode":"post","summary":{}}`)
	// The main post's summary is post history: the store must be there, or the posts close (32n).
	makeStore(t, a.paths.Store)

	csv := filepath.Join(root, "in", "Guest_Ledger.csv")
	os.WriteFile(csv, []byte(guestCSV), 0o644)
	a.SetUtilityFile("guest-ledger", csv)
	f.checkOut = `[{"key":"1/1","line":2,"status":"Ready"},{"key":"2/1","line":3,"status":"Waiting"}]`
	a.UtilityCheck("guest-ledger", csv)

	cards := a.UtilityOverview()
	var kinds []string
	for _, c := range cards {
		kinds = append(kinds, c.Kind)
	}
	if !slices.Equal(kinds, utilityKinds) {
		t.Fatalf("kinds %v", kinds)
	}
	g := cards[0]
	if g.File != csv || !g.PostOpen || g.Waiting != 1 {
		t.Errorf("guest card %+v", g)
	}
	if g.Last == nil || g.Last.Run != "20261102-100000" || g.Last.Mode != "post" || g.Last.Summary["changed"] != 2 {
		t.Errorf("last run %+v", g.Last)
	}
	if g.Compare == nil || g.Compare.Run != "20261103-110000" || g.Compare.Summary["Match"] != 4 {
		t.Errorf("compare %+v", g.Compare)
	}
	if r := cards[4]; r.File != "" || r.PostOpen || r.Last != nil {
		t.Errorf("room status card %+v", r)
	}
}

// TestUtilityPostConfirmed: the new layout's utility post needs the hotel code typed; the old
// screen's UtilityPost is unchanged.
func TestUtilityPostConfirmed(t *testing.T) {
	root := legacySetup(t)
	a, f := hotelsApp(t, root)
	csv := filepath.Join(root, "in", "Room_Status.csv")
	os.WriteFile(csv, []byte("RESORT,ROOM,ROOM_STATUS\nH,0101,DI\n"), 0o644)
	f.checkOut = `[{"key":"0101","line":2,"status":"Ready"}]`
	a.UtilityCheck("room-status", csv)
	n := len(f.calls)
	for _, code := range []string{"", "HRSSG-UAT", "X"} {
		if _, err := a.UtilityPostConfirmed("room-status", csv, nil, code); err == nil {
			t.Errorf("posted with code %q", code)
		}
	}
	if len(f.calls) != n {
		t.Fatalf("a refused post reached the CLI")
	}
	if _, err := a.UtilityPostConfirmed("room-status", csv, nil, " hrssg "); err != nil || !slices.Contains(f.calls[len(f.calls)-1], "post") {
		t.Errorf("post with the code: %v", err)
	}
}
