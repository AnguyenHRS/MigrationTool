package utility

import (
	"context"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/transform"
)

// TestPendingSeverityLedgers (phase 23a): a ledger line whose reservation or AR account is not
// in OPERA Cloud yet waits with severity pending, its text unchanged; a line that cannot be
// posted stays an error and a line left out stays a warning.
func TestPendingSeverityLedgers(t *testing.T) {
	ctx := context.Background()
	check := func(t *testing.T, got []Result, problem string) {
		t.Helper()
		n := 0
		for _, r := range got {
			if !strings.Contains(r.Problem, problem) {
				continue
			}
			n++
			if r.Status != Waiting || r.Severity != transform.SeverityPending {
				t.Errorf("%q: status %s severity %s", r.Problem, r.Status, r.Severity)
			}
		}
		if n == 0 {
			t.Errorf("no line %q: %+v", problem, got)
		}
		for _, r := range got {
			if r.Status != Waiting && r.Severity == transform.SeverityPending {
				t.Errorf("pending on a %s line: %+v", r.Status, r)
			}
		}
	}

	t.Run("AR account not in OPERA Cloud yet", func(t *testing.T) {
		cloud := &fakeAR{accounts: map[string][]ohip.ARAccount{}, postings: map[string][]ohip.ARPosting{}}
		got, err := CheckARLedger(ctx, arRows(t, `X,CO1,N,2026-08-12,100,500,20,SGD,10`), arInput(nil), cloud)
		if err != nil {
			t.Fatal(err)
		}
		check(t, results(got), "AR account CO1 not in OPERA Cloud yet (it comes with its profile): posted on a later run")
	})

	t.Run("deposit reservation not in OPERA Cloud yet", func(t *testing.T) {
		cloud := &fakeDeposits{byPMS: map[string][]string{"1": {"901"}}}
		rows := depositRows(t, `H,1,01-DEC-25,C1,BTN,100.50,30-JUL-26,CS`, `H,5,01-DEC-25,C5,BTN,25,,CS`, `H,7,01-DEC-25,C7,BTN,0,,CS`)
		got, err := CheckDeposits(ctx, rows, depositInput(t, nil), cloud)
		if err != nil {
			t.Fatal(err)
		}
		check(t, results(got), "reservation not in OPERA Cloud yet: posted on a later run")
		if got[2].Severity != transform.SeverityWarning { // nothing paid: left out, still a warning
			t.Errorf("ignored line %+v", got[2])
		}
	})

	t.Run("guest ledger", func(t *testing.T) {
		cloud := &fakeGuest{
			byRoom: map[string][]string{"0101": {"901"}},
			byPMS:  map[string][]string{},
			status: map[string]string{"901": "InHouse"},
		}
		h := "CONFIRMATION_NO,CURRENCY,GUEST_BALANCE,FOLIO_VIEW,ROOM,RESV_NAME_ID"
		got, err := CheckGuestLedger(ctx, guestRows(t, h, `C4,BTN,10,1,0104,`, `C8,BTN,5,1,0101,88`), guestInput(nil), cloud)
		if err != nil {
			t.Fatal(err)
		}
		check(t, results(got), "no reservation in house in room 0104 yet: posted on a later run")
		check(t, results(got), "reservation 88 not in OPERA Cloud yet: posted on a later run")
	})
}

// results takes the Result of each ledger row.
func results[R interface{ ARRow | DepositRow | GuestRow }](rows []R) []Result {
	out := make([]Result, len(rows))
	for i, r := range rows {
		switch v := any(r).(type) {
		case ARRow:
			out[i] = v.Result
		case DepositRow:
			out[i] = v.Result
		case GuestRow:
			out[i] = v.Result
		}
	}
	return out
}
