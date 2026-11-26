package utility

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/v5key"
)

// postedStore holds reservation create jobs done for the given V5 IDs, each to cloud ID 900+n.
func postedStore(t *testing.T, ids ...int) *store.Store {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for _, id := range ids {
		j, err := st.Enqueue(ctx, store.EntityReservation, fmt.Sprint(id), store.StepCreate, "r.xml", "")
		if err == nil {
			j, err = st.Begin(ctx, j)
		}
		if err == nil {
			_, err = st.Done(ctx, j, fmt.Sprint(900+id))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	return st
}

// At a hotel whose OXI ID is CONFIRMATION_NO (PDXSIN), a RESV_NAME_ID can be another guest's
// PMSID: the deposit must go to the reservation found by CONFIRMATION_NO (phase 37h).
func TestDepositByConfirmation(t *testing.T) {
	st := postedStore(t, 51, 52, 53, 54, 55, 56) // posted by their confirmations
	cloud := &fakeDeposits{byPMS: map[string][]string{"1": {"777"}}, paid: map[string]float64{}}
	rows := depositRows(t,
		`H,1,01-DEC-25,51,BTN,100,,CS`, // RESV_NAME_ID 1 is the PMSID of reservation 777, another guest
		`H,2,01-DEC-25,52,BTN,100,,CS`,
		`H,3,01-DEC-25,53,BTN,100,,CS`,
		`H,4,01-DEC-25,54,BTN,100,,CS`,
		`H,5,01-DEC-25,55,BTN,100,,CS`,
		`H,6,01-DEC-25,56,BTN,100,,CS`,
	)
	for _, tt := range []struct {
		setting, want string
	}{
		{v5key.Auto, "951"},         // detected: 6 posted IDs in CONFIRMATION_NO, none in RESV_NAME_ID
		{v5key.Confirmation, "951"}, // set for the hotel
		{v5key.ResvNameID, "777"},   // the wrong column finds another guest's booking: why it matters
	} {
		in := depositInput(t, st)
		in.KeyColumn = tt.setting
		got, err := CheckDeposits(context.Background(), rows, in, cloud)
		if err != nil {
			t.Fatal(err)
		}
		if got[0].Reservation != tt.want || got[0].Key != "1" {
			t.Errorf("setting %q: line 1 reservation %q key %q, want %q key 1", tt.setting, got[0].Reservation, got[0].Key, tt.want)
		}
	}
}

// The guest ledger finds the reservation by CONFIRMATION_NO (always in its export, the PMSID)
// instead of the room.
func TestGuestLedgerByConfirmation(t *testing.T) {
	cloud := &fakeGuest{
		byPMS:    map[string][]string{"51": {"951"}},
		byRoom:   map[string][]string{"0101": {"888"}}, // someone else in house in the room
		status:   map[string]string{"951": "InHouse", "888": "InHouse"},
		currency: map[string]string{},
		postings: map[string][]ohip.Posting{},
	}
	rows := guestRows(t, "CONFIRMATION_NO,CURRENCY,GUEST_BALANCE,FOLIO_VIEW,ROOM", `51,SGD,10,1,0101`)
	in := guestInput(nil)
	in.KeyColumn = v5key.Confirmation
	got, err := CheckGuestLedger(context.Background(), rows, in, cloud)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Reservation != "951" {
		t.Errorf("reservation %q (%s), want 951", got[0].Reservation, got[0].Problem)
	}
	// Auto: CONFIRMATION_NO too (the PMSID), even with nothing posted yet.
	in.KeyColumn = v5key.Auto
	if got, err = CheckGuestLedger(context.Background(), rows, in, cloud); err != nil {
		t.Fatal(err)
	}
	if got[0].Reservation != "951" {
		t.Errorf("auto: reservation %q, want 951", got[0].Reservation)
	}
	// Match by RESV_NAME_ID and an export without it: the room decides, as before 37h.
	if got, err = CheckGuestLedger(context.Background(), rows, guestInput(nil), cloud); err != nil {
		t.Fatal(err)
	}
	if got[0].Reservation != "888" {
		t.Errorf("RESV_NAME_ID, none in the export: reservation %q, want 888 (room)", got[0].Reservation)
	}
}
