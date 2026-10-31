package orchestrator

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/oxi"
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
// the older files follow its outcome and are counted superseded.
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
	for _, f := range []string{oldest, newest, share} {
		if res.Files[f] != FileSuccess {
			t.Errorf("%s: %s, want Success", filepath.Base(f), res.Files[f])
		}
	}
	if !hasProblem(res.Problems, "share action message") || hasProblem(res.Problems, "same V5 reservation ID") {
		t.Errorf("problems %v", res.Problems)
	}
}
