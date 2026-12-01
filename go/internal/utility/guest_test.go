package utility

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/csvin"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/v5key"
)

// fakeGuest is an OPERA Cloud with in-house reservations by room and by PMSID, their status and
// currency, and their MIG-GL postings; refuse fails a POST, lose loses its answer after storing it.
type fakeGuest struct {
	byRoom   map[string][]string
	byPMS    map[string][]string
	status   map[string]string
	currency map[string]string
	postings map[string][]ohip.Posting
	posts    []string
	refuse   error
	lose     bool
	miss     bool
}

func (f *fakeGuest) FindReservations(_ context.Context, _, id string) ([]string, error) {
	return f.byPMS[id], nil
}
func (f *fakeGuest) InHouseInRoom(_ context.Context, room string) ([]string, error) {
	return f.byRoom[room], nil
}
func (f *fakeGuest) GetReservationStay(_ context.Context, id string) (ohip.ReservationStay, error) {
	return ohip.ReservationStay{Status: f.status[id]}, nil
}
func (f *fakeGuest) DepositState(_ context.Context, id string) (ohip.Deposit, error) {
	return ohip.Deposit{Currency: f.currency[id]}, nil
}
func (f *fakeGuest) GuestPostings(_ context.Context, id, _ string) ([]ohip.Posting, error) {
	if f.miss {
		return nil, nil
	}
	return f.postings[id], nil
}
func (f *fakeGuest) post(kind, id string, body []byte) error {
	f.posts = append(f.posts, kind+":"+id)
	if f.refuse != nil {
		return f.refuse
	}
	var b struct {
		Criteria struct {
			PostingReference string
			FolioWindowNo    int
			Charges          *struct { // one object, as the hotel's template
				PostingReference string
				FolioWindowNo    int
			}
		}
	}
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	ref, win := b.Criteria.PostingReference, b.Criteria.FolioWindowNo
	if b.Criteria.Charges != nil {
		ref, win = b.Criteria.Charges.PostingReference, b.Criteria.Charges.FolioWindowNo
	}
	f.postings[id] = append(f.postings[id], ohip.Posting{Window: win, Reference: ref})
	if f.miss {
		return nil // stored, but the read-back of this run misses it (the trailing-space case)
	}
	if f.lose {
		return errors.New("timeout")
	}
	return nil
}
func (f *fakeGuest) PostCharge(_ context.Context, id string, body []byte) error {
	return f.post("charge", id, body)
}

func guestInput(st *store.Store) GuestInput {
	return GuestInput{
		PostingSetup: PostingSetup{CashierID: 24, Cashiers: map[int]string{24: "DEMO"}, PaymentMethod: "CA", CloudMethods: map[string]bool{"CA": true},
			TransactionCode: "9451", CloudCodes: map[string]bool{"9451": true}},
		CloudRooms: map[string]bool{"0101": true, "0102": true, "0103": true, "0104": true, "0105": true},
		HotelID:    "H", Store: st,
		KeyColumn: v5key.ResvNameID, // the fixtures' PMSIDs are RESV_NAME_IDs, else the room (Match by, phase 37h)
	}
}

func guestRows(t *testing.T, header string, lines ...string) []csvin.Row {
	t.Helper()
	rs, err := csvin.Read(strings.NewReader(header+"\n"+strings.Join(lines, "\n")+"\n"), GuestColumns)
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

// TestGuestSample: the V5 sample parses (29 lines, no RESORT, no RESV_NAME_ID: rooms matched);
// with the rooms in house each line is Ready, a charge on its window (a credit a negative one).
func TestGuestSample(t *testing.T) {
	rs, err := csvin.Load(filepath.Join("..", "..", "..", "Newsamples", "Utilities", "Guest_Ledger.csv"), GuestColumns)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 29 {
		t.Fatalf("%d rows", len(rs))
	}
	cloud := &fakeGuest{byRoom: map[string][]string{}, status: map[string]string{}, postings: map[string][]ohip.Posting{}}
	in := guestInput(nil)
	in.CloudRooms = map[string]bool{}
	for i, r := range rs {
		room := r.Get("ROOM")
		in.CloudRooms[room] = true
		id := fmt.Sprint(900 + i)
		if cloud.byRoom[room] == nil {
			cloud.byRoom[room] = []string{id}
			cloud.status[id] = "InHouse"
		}
	}
	got, err := CheckGuestLedger(context.Background(), rs, in, cloud)
	if err != nil {
		t.Fatal(err)
	}
	credits := 0
	for _, r := range got {
		if r.Status != Ready {
			t.Fatalf("line %+v", r)
		}
		if r.Cents < 0 {
			credits++
		}
	}
	if credits != 8 || got[0].Target != "charge -1024773.75 BTN on window 2" || got[0].Reference != "MIG-GL 293489/2" {
		t.Errorf("credits %d, first %+v", credits, got[0])
	}
}

func TestCheckGuestLedger(t *testing.T) {
	cloud := &fakeGuest{
		byRoom:   map[string][]string{"0101": {"901"}, "0102": {"902"}, "0103": {"903", "933"}, "0105": {"905"}},
		byPMS:    map[string][]string{"77": {"977"}},
		status:   map[string]string{"901": "InHouse", "902": "Reserved", "905": "InHouse", "977": "InHouse"},
		currency: map[string]string{"905": "SGD"},
		postings: map[string][]ohip.Posting{"901": {{Window: 2, Reference: "MIG-GL C1/2"}}},
	}
	h := "CONFIRMATION_NO,CURRENCY,GUEST_BALANCE,FOLIO_VIEW,ROOM,RESV_NAME_ID"
	rows := guestRows(t, h,
		`C1,BTN,100.5,1,0101,`, // charge: Ready
		`C1,BTN,-20,2,0101,`,   // already posted: Done
		`C1,BTN,0,3,0101,`,     // Ignore
		`C2,BTN,10,1,0102,`,    // not in house: Error
		`C3,BTN,10,1,0103,`,    // two in house: Error
		`C4,BTN,10,1,0104,`,    // nobody in house: Waiting
		`C5,BTN,10,1,0105,`,    // other currency: Error
		`C6,BTN,-10,1,9999,`,   // unknown room: Error
		`C7,BTN,-30,1,0101,77`, // by RESV_NAME_ID (room ignored): Ready, credit
		`C8,BTN,5,1,0101,88`,   // RESV_NAME_ID not migrated: Waiting
		`C1,BTN,1,1,0101,`,     // window twice
		`C9,BTN,1,9,0101,`,     // bad window
		`C9,BTN,x,1,0101,`,     // bad amount
	)
	got, err := CheckGuestLedger(context.Background(), rows, guestInput(nil), cloud)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct{ status, reservation, problem string }{
		{Ready, "901", ""},
		{Done, "901", "already has MIG-GL C1/2"},
		{Ignore, "", "balance 0"},
		{Error, "902", "is Reserved in OPERA Cloud, not in house"},
		{Error, "", "room 0103 has 2 reservations in house (903, 933)"},
		{Waiting, "", "no reservation in house in room 0104"},
		{Error, "905", "currency BTN, the reservation is in SGD"},
		{Error, "", `room "9999" is not in OPERA Cloud`},
		{Ready, "977", ""},
		{Waiting, "", "reservation 88 not in OPERA Cloud yet"},
		{Error, "", "window 1 is also on line 2"},
		{Error, "", `FOLIO_VIEW "9" is not a folio window`},
		{Error, "", `"x" is not an amount`},
	}
	for i, w := range want {
		r := got[i]
		if r.Status != w.status || r.Reservation != w.reservation || !strings.Contains(r.Problem, w.problem) {
			t.Errorf("line %d: %+v, want %+v", r.Line, r, w)
		}
	}
	if got[0].Target != "charge 100.50 BTN on window 1" || got[8].Target != "charge -30.00 BTN on window 1" {
		t.Errorf("targets %q %q", got[0].Target, got[8].Target)
	}

	// Settings (decisions.md 2026-12-01): a charge and a credit both need the transaction code and
	// the cashier; the payment method plays no part.
	in := guestInput(nil)
	in.TransactionCode = ""
	got, _ = CheckGuestLedger(context.Background(), guestRows(t, h, `C1,BTN,1,1,0101,`, `C1,BTN,-1,4,0101,`), in, cloud)
	for _, r := range got {
		if r.Status != Error || !strings.Contains(r.Problem, "migrationTransactionCode is not set") {
			t.Errorf("no code: %+v", r)
		}
	}
	in = guestInput(nil)
	in.PaymentMethod = "ZZ"
	got, _ = CheckGuestLedger(context.Background(), guestRows(t, h, `C1,BTN,1,1,0101,`, `C1,BTN,-1,4,0101,`), in, cloud)
	if got[0].Status != Ready || got[1].Status != Ready {
		t.Errorf("bad method: %+v / %+v", got[0], got[1])
	}
}

// TestPostGuestLedger: a charge and a credit on one reservation, read back by reference and
// done; a re-run sends nothing; a refused call fails and a later run tries again; a lost answer
// leaves the job inflight and the next run finds the reference (no second POST) and closes it.
func TestPostGuestLedger(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	cloud := &fakeGuest{byRoom: map[string][]string{"0101": {"905155"}}, status: map[string]string{"905155": "InHouse"}, postings: map[string][]ohip.Posting{}}
	h := "CONFIRMATION_NO,CURRENCY,GUEST_BALANCE,FOLIO_VIEW,ROOM"
	lines := []string{`UAT1,SGD,10,1,0101`, `UAT1,SGD,-10,2,0101`}
	in := guestInput(st)
	run := func() ([]GuestRow, Summary) {
		rows, err := CheckGuestLedger(ctx, guestRows(t, h, lines...), in, cloud)
		if err != nil {
			t.Fatal(err)
		}
		sum, err := PostGuestLedger(ctx, cloud, st, "H", in.PostingSetup, "Guest_Ledger.csv", "h1", rows)
		if err != nil {
			t.Fatal(err)
		}
		return rows, sum
	}
	_, sum := run()
	if fmt.Sprint(cloud.posts) != "[charge:905155 charge:905155]" || sum != (Summary{Changed: 2}) {
		t.Fatalf("posts %v summary %+v", cloud.posts, sum)
	}
	if j, _, _ := st.Get(ctx, store.EntityGuestLedger, "UAT1/2", store.StepPosting); j.Status != store.Done || j.DstID != "905155" {
		t.Errorf("job %+v", j)
	}
	cloud.posts = nil
	if _, sum = run(); len(cloud.posts) != 0 || sum != (Summary{Done: 2}) {
		t.Errorf("re-run posts %v summary %+v", cloud.posts, sum)
	}

	lines = []string{`UAT2,SGD,7,3,0101`}
	cloud.refuse, cloud.posts = &ohip.HTTPError{Op: "postBillingCharges", Status: 400, Detail: "window closed"}, nil
	if rows, sum := run(); sum != (Summary{Failed: 1}) || !strings.Contains(rows[0].Problem, "window closed") {
		t.Errorf("refused %+v %+v", sum, rows[0])
	}
	cloud.refuse, cloud.lose, cloud.posts = nil, true, nil
	if rows, sum := run(); sum != (Summary{Failed: 1}) || !strings.Contains(rows[0].Problem, "answer lost") {
		t.Errorf("lost %+v %+v", sum, rows[0])
	}
	cloud.lose, cloud.posts = false, nil
	if _, sum = run(); len(cloud.posts) != 0 || sum != (Summary{Done: 1}) {
		t.Errorf("after lost answer posts %v summary %+v", cloud.posts, sum)
	}
	if j, _, _ := st.Get(ctx, store.EntityGuestLedger, "UAT2/3", store.StepPosting); j.Status != store.Done {
		t.Errorf("lost job not closed %+v", j)
	}

	// Posted, but the read-back missed it: failed; the next check finds it, posts nothing and
	// closes the failed job.
	lines = []string{`UAT3,SGD,-4,2,0101`}
	cloud.miss, cloud.posts = true, nil
	if rows, sum := run(); sum != (Summary{Failed: 1}) || !strings.Contains(rows[0].Problem, "read back: no posting") {
		t.Errorf("missed %+v %+v", sum, rows[0])
	}
	cloud.miss, cloud.posts = false, nil
	if _, sum = run(); len(cloud.posts) != 0 || sum != (Summary{Done: 1}) {
		t.Errorf("after missed read-back posts %v summary %+v", cloud.posts, sum)
	}
	if j, _, _ := st.Get(ctx, store.EntityGuestLedger, "UAT3/2", store.StepPosting); j.Status != store.Done {
		t.Errorf("missed job not closed %+v", j)
	}
}

// TestGuestBody: a credit is a postBillingCharges body on the balance-forward code with a negative
// amount, the same shape as a charge; no payment method (decisions.md 2026-12-01).
func TestGuestBody(t *testing.T) {
	p := PostingSetup{CashierID: 24, PaymentMethod: "CA", TransactionCode: "9451"}
	for _, tc := range []struct {
		cents int64
		want  float64
	}{{1050, 10.5}, {-107445, -1074.45}, {-1, -0.01}} {
		r := GuestRow{Reservation: "905155", Window: 2, Cents: tc.cents, Currency: "SGD", Reference: "MIG-GL C1/2"}
		body, err := GuestBody(r, "H", p)
		if err != nil {
			t.Fatal(err)
		}
		var b struct {
			Criteria struct {
				Charges struct {
					Price struct {
						Amount       float64
						CurrencyCode string
					}
					TransactionCode json.RawMessage
					FolioWindowNo   int
				}
				CashierID int
			}
		}
		if err := json.Unmarshal(body, &b); err != nil {
			t.Fatal(err)
		}
		c := b.Criteria.Charges
		if c.Price.Amount != tc.want || c.Price.CurrencyCode != "SGD" || string(c.TransactionCode) != "9451" || c.FolioWindowNo != 2 ||
			b.Criteria.CashierID != 24 || strings.Contains(string(body), "paymentMethod") {
			t.Errorf("%d cents: %s", tc.cents, body)
		}
	}
}
