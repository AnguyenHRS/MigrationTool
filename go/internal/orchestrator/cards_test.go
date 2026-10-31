package orchestrator

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
)

const testMC = "5555555555554444" // industry test number (hard rule 2)

// TestPostReservationCardNumber: setting postCardNumbers (decisions.md 2026-10-31). The
// request holds the card number in place of the {{card:...}} placeholder; problems, the
// error stored and the store file never do, even when OHIP quotes the number back.
func TestPostReservationCardNumber(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	cloud.resErr = func(int) (error, bool) {
		return &ohip.HTTPError{Op: "postReservation", Status: 400, Detail: "Invalid card " + testMC}, false
	}
	dbPath := filepath.Join(t.TempDir(), "store.db")
	st := openStore(t, dbPath)
	st.SetSecrets([]string{testMC})
	opt := postOptions(t, st, cloud)
	opt.Reservation.HasToken = func(string, string) bool { return false }
	opt.Reservation.HasCardNumber = func(rid, last4 string) bool { return rid == "29525401" && last4 == "1799" }
	opt.CardNumber = func(rid, last4 string) (string, bool) { return testMC, rid == "29525401" && last4 == "1799" }
	res, err := Post(ctx, copyReservations(t, "29525401"), opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Reservations.Failed != 1 || len(cloud.resBodies) != 1 {
		t.Fatalf("%+v %v", res.Reservations, errorsOf(res.Problems))
	}
	b := cloud.resBodies[0]
	if !strings.Contains(b, `"cardNumber":"`+testMC+`"`) || !strings.Contains(b, `"cardOrToken":"Token"`) || !strings.Contains(b, `"cardNumberMasked":"XXXXXXXXXXXX1799"`) || strings.Contains(b, "{{card") {
		t.Errorf("request card not swapped")
	}
	for _, i := range res.Problems {
		if strings.Contains(i.Problem, testMC) {
			t.Errorf("problem holds the number: %s", i.Problem)
		}
	}
	j, _, _ := st.Get(ctx, store.EntityReservation, "29525401", store.StepCreate)
	if strings.Contains(j.LastError, testMC) || !strings.Contains(j.LastError, "[redacted]") {
		t.Errorf("last error %q", j.LastError)
	}
	st.Close()
	if db, _ := os.ReadFile(dbPath); strings.Contains(string(db), testMC) {
		t.Error("store file holds the number")
	}
}

// TestPostReservationCardNumberMissing: a {{card:...}} placeholder without a number is never
// sent.
func TestPostReservationCardNumberMissing(t *testing.T) {
	cloud := newFakeCloud()
	opt := postOptions(t, openStore(t, filepath.Join(t.TempDir(), "store.db")), cloud)
	opt.Reservation.HasToken = func(string, string) bool { return false }
	opt.Reservation.HasCardNumber = func(string, string) bool { return true }
	res, _ := Post(context.Background(), copyReservations(t, "29525401"), opt)
	if res.Reservations.Invalid != 1 || cloud.resCreates != 0 || !hasProblem(res.Problems, "no card number for the card ending 1799") {
		t.Errorf("%+v, %d creates", res.Reservations, cloud.resCreates)
	}
}
