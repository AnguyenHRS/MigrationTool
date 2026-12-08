package preflight

import (
	"context"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

var labelLine = regexp.MustCompile(`<\?Label [^?]*\?>`)

// withLabel gives an export its OXI label: the sample's Label line replaced, or one added after
// the XML declaration.
func withLabel(x, kind, label string) string {
	l := "<?Label AJM|" + kind + "|" + label + "|SUCCESS?>"
	if labelLine.MatchString(x) {
		return labelLine.ReplaceAllString(x, l)
	}
	return strings.Replace(x, "?>", "?>"+l, 1)
}

// kemVersion writes the sample block KEM080725X with an OXI label, old replaced by new.
func kemVersion(t *testing.T, dir, name, label, old, new string) string {
	t.Helper()
	b := readFile(t, filepath.Join(testdataDir, "samples", "block", "KEM080725X.xml"))
	if old != "" {
		if !strings.Contains(b, old) {
			t.Fatalf("%q not in the block sample", old)
		}
		b = strings.Replace(b, old, new, 1)
	}
	p := filepath.Join(dir, name)
	writeFile(t, p, withLabel(b, "ALLOTMENT", label))
	return filepath.ToSlash(p)
}

func issuesOf(is []Issue, file string) []Issue {
	var out []Issue
	for _, i := range is {
		if i.File == file {
			out = append(out, i)
		}
	}
	return out
}

// TestOfflineNewestProfileAndBlock: phase 59a. Validate keeps the file the post keeps, the
// newest message of each profile and block, and checks only that one: an error in an older
// message is not reported; the older file has the superseded warning and is Ignore whatever
// the newest file's outcome (FileOutcomes; user, 2026-12-06).
func TestOfflineNewestProfileAndBlock(t *testing.T) {
	dir := t.TempDir()
	long := `<IndividualName><nameSur>` + strings.Repeat("b", 41) + `</nameSur></IndividualName>`
	short := `<IndividualName><nameSur>Guest</nameSur></IndividualName>`
	write := func(name, id, label, extra string) string {
		p := filepath.Join(dir, name)
		writeFile(t, p, withLabel(guestXML(id, extra), "PROFILE", label))
		return filepath.ToSlash(p)
	}
	// Profile 7: the older message has an error, the newer is fine.
	old7, new7 := write("ajm.profile.100.xml", "7", "100", long), write("ajm.profile.200.xml", "7", "200", short)
	// Profile 8: the newer message, with the earlier file name, has the error.
	new8, old8 := write("ajm.profile.150.xml", "8", "500", long), write("ajm.profile.300.xml", "8", "300", short)
	// Block KEM080725X: an unmapped market code in the older message only.
	oldB := kemVersion(t, dir, "ajm.allotment.KEM080725X.b.xml", "10", "<mfMarketCode>GGOV<", "<mfMarketCode>QQQQ<")
	newB := kemVersion(t, dir, "ajm.allotment.KEM080725X.a.xml", "20", "", "")
	files := []string{old7, new7, new8, old8, oldB, newB}

	is, facts := OfflineFiles(context.Background(), files, testOptions(t))
	for _, i := range is {
		if i.Code == "QQQQ" {
			t.Errorf("the older block message was validated: %+v", i)
		}
	}
	if got := find(is, "7", "IndividualName/nameSur"); len(got) != 0 {
		t.Errorf("the older message of profile 7 was validated: %+v", got)
	}
	if got := find(is, "8", "IndividualName/nameSur"); len(got) != 1 || got[0].File != new8 || got[0].Severity != transform.SeverityError {
		t.Errorf("profile 8: want the error of the newest message %s: %+v", new8, got)
	}
	for _, c := range []struct{ file, id, entity, problem string }{
		{old7, "7", store.EntityProfile, "older message (OXI label 100) of the profile: not posted (Ignore); the newest message is " + new7 + " (label 200)"},
		{old8, "8", store.EntityProfile, "older message (OXI label 300) of the profile: not posted (Ignore); the newest message is " + new8 + " (label 500)"},
		{oldB, "KEM080725X", store.EntityBlock, "older message (OXI label 10) of the block: not posted (Ignore); the newest message is " + newB + " (label 20)"},
	} {
		got := issuesOf(is, c.file)
		if len(got) != 1 || got[0].Problem != c.problem || got[0].SrcID != c.id || got[0].Entity != c.entity || got[0].Severity != transform.SeverityWarning {
			t.Errorf("%s: want only the warning %q, got %+v", filepath.Base(c.file), c.problem, got)
		}
	}
	out := FileOutcomes(files, is, facts)
	if out[old7] != FileIgnore || out[new7] != FileReady {
		t.Errorf("profile 7: older %s, newest %s; want Ignore and Ready", out[old7], out[new7])
	}
	if out[old8] != FileIgnore || out[new8] != FileFailed {
		t.Errorf("profile 8: older %s, newest %s; want Ignore and Failed", out[old8], out[new8])
	}
	if out[oldB] != FileIgnore || out[newB] == FileIgnore {
		t.Errorf("block: older %s, newest %s; want the older Ignore", out[oldB], out[newB])
	}
}

// TestOnlineBlockCountedOnce: two messages of one block need its grid once (26 DXAK rooms on
// 2025-07-09, 30 available); before phase 59a both grids were added up (52).
func TestOnlineBlockCountedOnce(t *testing.T) {
	dir := t.TempDir()
	files := []string{
		kemVersion(t, dir, "ajm.allotment.1.xml", "1", "", ""),
		kemVersion(t, dir, "ajm.allotment.2.xml", "2", "", ""),
	}
	nights := []string{"2025-07-08", "2025-07-09", "2025-07-10"}
	avail := ohip.Availability{House: map[string]int{}, RoomTypes: map[string]map[string]int{"DXAK": {}, "DXAT": {}}}
	for _, n := range nights {
		avail.House[n], avail.RoomTypes["DXAK"][n], avail.RoomTypes["DXAT"][n] = 200, 30, 99
	}
	is, err := Online(context.Background(), files, testOptions(t), nil, &fakeCloud{businessDate: "2025-07-01", avail: avail})
	if err != nil {
		t.Fatal(err)
	}
	if len(is) != 0 {
		t.Errorf("the block's grid is counted once and fits: %+v", is)
	}
	avail.RoomTypes["DXAK"]["2025-07-09"] = 20
	is, err = Online(context.Background(), files, testOptions(t), nil, &fakeCloud{businessDate: "2025-07-01", avail: avail})
	if err != nil || len(is) != 1 || !strings.HasPrefix(is[0].Problem, "2025-07-09: the run needs 26 room(s) of room type DXAK") {
		t.Errorf("want 26 rooms needed: %v %+v", err, is)
	}
}

// TestOfflineReinstatedCancel: phase 59f. A cancelled message older than an active message of the
// same reservation is left out of the check as the post leaves it out: its warning, the file
// Ignore; the active message is checked. With Cancel reservations off nothing changes.
func TestOfflineReinstatedCancel(t *testing.T) {
	dir := t.TempDir()
	b := readFile(t, filepath.Join(testdataDir, "samples", "reservation", "30081651.xml"))
	active := filepath.ToSlash(filepath.Join(dir, "ajm.reservation.30.xml"))
	writeFile(t, active, withLabel(b, "RESERVATION", "30"))
	cancelled := filepath.ToSlash(filepath.Join(dir, "ajm.reservation.20.xml"))
	c := strings.Replace(b, `reservationStatusType="RESERVED"`, `reservationStatusType="CANCELED"`, 1)
	c = strings.Replace(c, "</Reservation>", "<cancellationID>9001</cancellationID><mfCancellationCode>QQ</mfCancellationCode></Reservation>", 1)
	writeFile(t, cancelled, withLabel(c, "RESERVATION", "20"))
	files := []string{cancelled, active}

	opt := testOptions(t)
	opt.Reservation.CancellationSync = true
	is, facts := OfflineFiles(context.Background(), files, opt)
	got := issuesOf(is, cancelled)
	if len(got) != 1 || !strings.Contains(got[0].Problem, "cancelled in V5 (OXI label 20) and active again (OXI label 30)") || got[0].Severity != transform.SeverityWarning {
		t.Errorf("cancelled file issues %+v", got)
	}
	if !facts.Older[cancelled] {
		t.Errorf("cancelled file not Ignore: %v", facts.Older)
	}
	if out := FileOutcomes(files, is, facts); out[cancelled] != "Ignore" {
		t.Errorf("outcomes %v", out)
	}

	opt.Reservation.CancellationSync = false
	is, facts = OfflineFiles(context.Background(), files, opt)
	if facts.Older[cancelled] || len(issuesOf(is, cancelled)) == 0 {
		t.Errorf("switch off: older %v, issues %+v", facts.Older, issuesOf(is, cancelled))
	}
}
