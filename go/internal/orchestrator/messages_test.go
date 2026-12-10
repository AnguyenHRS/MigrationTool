package orchestrator

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/transform"
)

func message(id, file string, label int64, action string) reservationSource {
	return reservationSource{file: file, res: &oxi.Reservation{ReservationID: id, Label: label, ReservationAction: action}}
}

// TestLatestReservations: the newest full message of each reservation is kept; older ones and
// share action messages are superseded; a reservation with only share messages keeps the newest.
func TestLatestReservations(t *testing.T) {
	kept, issues := latestReservations([]reservationSource{
		message("1", "a.xml", 10, "SYNCH"),
		message("1", "c.xml", 30, "SHARE"),
		message("1", "b.xml", 20, "CHECKIN"),
		message("2", "d.xml", 5, "SYNCH"),
		message("3", "e.xml", 7, "SHARE"),
		message("3", "f.xml", 8, "SHARE"),
		message("4", "h.xml", 0, "SYNCH"), // no label: the file name decides
		message("4", "g.xml", 0, "SYNCH"),
	})
	got := map[string]string{}
	sup := map[string][]string{}
	for _, k := range kept {
		got[k.res.ReservationID] = k.file
		sup[k.res.ReservationID] = k.superseded
	}
	want := map[string]string{"1": "b.xml", "2": "d.xml", "3": "f.xml", "4": "h.xml"}
	for id, f := range want {
		if got[id] != f {
			t.Errorf("reservation %s: kept %s, want %s", id, got[id], f)
		}
	}
	if len(kept) != 4 || strings.Join(sup["1"], ",") != "c.xml,a.xml" || len(sup["2"]) != 0 || strings.Join(sup["4"], ",") != "g.xml" {
		t.Errorf("kept %d, superseded %v", len(kept), sup)
	}
	if len(issues) != 4 || !hasProblem(issues, "share action message") || !hasProblem(issues, "older message") {
		t.Errorf("issues %v", issues)
	}
}

// TestPostNewestMessage: three messages of one reservation give one create, from the newest;
// the older files and the share action message go to Ignore (phase 59i; they followed its
// outcome before) and are counted superseded.
func TestPostNewestMessage(t *testing.T) {
	files := copyReservations(t, "30081651")
	src := string(mustRead(t, files[0]))
	dir := filepath.Dir(files[0])
	write := func(name, label, action, marker string) string {
		b := strings.Replace(src, "|43750339|", "|"+label+"|", 1)
		b = strings.Replace(b, `mfReservationAction="SYNCH"`, `mfReservationAction="`+action+`"`, 1)
		b = strings.Replace(b, "</RoomStay>", "<roomID>"+marker+"</roomID></RoomStay>", 1)
		f := filepath.Join(dir, name)
		if err := os.WriteFile(f, []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
		return f
	}
	os.Remove(files[0])
	oldest := write("kibkk1.reservation.100.xml", "100", "SYNCH", "1201")
	newest := write("kibkk1.reservation.300.xml", "300", "EDIT", "1209")
	share := write("kibkk1.reservation.400.xml", "400", "SHARE", "1301")
	cloud := newFakeCloud()
	res, err := Post(context.Background(), []string{oldest, newest, share}, postOptions(t, openStore(t, filepath.Join(t.TempDir(), "store.db")), cloud))
	if err != nil {
		t.Fatal(err)
	}
	if res.Reservations.Created != 1 || res.Reservations.Superseded != 2 || len(cloud.resBodies) != 1 {
		t.Fatalf("%+v, %d bodies; %v", res.Reservations, len(cloud.resBodies), errorsOf(res.Problems))
	}
	if !strings.Contains(cloud.resBodies[0], `"roomId":"1209"`) {
		t.Errorf("not posted from the newest full message: %s", cloud.resBodies[0])
	}
	for f, want := range map[string]string{oldest: FileIgnore, newest: FileSuccess, share: FileIgnore} {
		if res.Files[f] != want {
			t.Errorf("%s: %s, want %s", filepath.Base(f), res.Files[f], want)
		}
	}
	if !hasProblem(res.Problems, "share action message") || hasProblem(res.Problems, "same V5 reservation ID") {
		t.Errorf("problems %v", res.Problems)
	}
}

// Phase 35d: the embedded sharers whose PMSID is the main leg's are reported in ONE warning for
// the run (PDXSIN has thousands), and each kept sharer carries its own ID as PMSID.
func TestPrepareReservationsPMSIDOnce(t *testing.T) {
	share := func(main, sharer, file string) reservationSource {
		pms := []oxi.Reference{{Type: "PMSID", ReferenceNumber: main, LegNumber: "1"}}
		return reservationSource{file: file, res: &oxi.Reservation{ReservationID: main,
			RoomStays: []oxi.RoomStay{{ResGuestRPHs: "0", ReservationStatusType: "INHOUSE"}},
			ResGuests: []oxi.ResGuest{
				{ResGuestRPH: "0", ReservationID: main, References: pms},
				{ResGuestRPH: "1", ReservationID: sharer, References: pms},
			}}}
	}
	kept, issues := prepareReservations([]reservationSource{share("100", "101", "a.xml"), share("200", "201", "b.xml")}, true)
	var pmsid []Issue
	for _, i := range issues {
		if strings.Contains(i.Problem, "PMSID") {
			pmsid = append(pmsid, i)
		}
	}
	if len(pmsid) != 1 || pmsid[0].Problem != PMSIDSharersProblem(2) || !strings.HasPrefix(pmsid[0].Problem, "2 sharers carry") || pmsid[0].SrcID != "" || pmsid[0].File != "" {
		t.Fatalf("PMSID issues %+v", pmsid)
	}
	got := map[string]string{}
	for _, k := range kept {
		got[k.res.ReservationID] = k.res.ResGuests[0].References[0].ReferenceNumber
	}
	if len(kept) != 4 || got["100"] != "100" || got["101"] != "101" || got["200"] != "200" || got["201"] != "201" {
		t.Errorf("kept PMSIDs %v", got)
	}
	if _, issues := prepareReservations([]reservationSource{message("1", "c.xml", 1, "SYNCH")}, true); len(issues) != 0 {
		t.Errorf("no sharer: issues %v", issues)
	}
	// A sharer whose own newer message supersedes the embedded copy is not counted (35e).
	own := message("101", "z.xml", 9, "SYNCH")
	own.res.ResGuests = []oxi.ResGuest{{ReservationID: "101", References: []oxi.Reference{{Type: "PMSID", ReferenceNumber: "101"}}}}
	_, issues = prepareReservations([]reservationSource{share("100", "101", "a.xml"), share("200", "201", "b.xml"), own}, true)
	n := 0
	for _, i := range issues {
		if strings.Contains(i.Problem, "PMSID") {
			n++
			if i.Problem != PMSIDSharersProblem(1) {
				t.Errorf("superseded sharer counted: %q", i.Problem)
			}
		}
	}
	if n != 1 {
		t.Errorf("%d PMSID lines, want 1", n)
	}
	// Setting sharerOwnPMSID off (35e): no summary line, and the sharer keeps the exported PMSID
	// (the transform reports it as an error).
	kept, issues = prepareReservations([]reservationSource{share("100", "101", "a.xml")}, false)
	for _, i := range issues {
		if strings.Contains(i.Problem, "PMSID") {
			t.Errorf("summary with the setting off: %+v", i)
		}
	}
	for _, k := range kept {
		if k.res.ReservationID == "101" && k.res.ResGuests[0].References[0].ReferenceNumber != "100" {
			t.Errorf("sharer corrected with the setting off: %+v", k.res.ResGuests[0].References)
		}
	}
}

// TestOtherPMSID: the post's refusal adds the sharerOwnPMSID hint only when a PMSID is there.
func TestOtherPMSID(t *testing.T) {
	body := func(refs ...transform.ExternalReference) *transform.ReservationBody {
		b := &transform.ReservationBody{}
		b.Reservations.Reservation = []transform.ReservationItem{{ExternalReferences: refs}}
		return b
	}
	if !otherPMSID(body(transform.ExternalReference{ID: "99", IDContext: "PMSID"})) || otherPMSID(body(transform.ExternalReference{ID: "1", IDContext: "GUESTID"})) {
		t.Error("otherPMSID")
	}
}
