package utility

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
)

// TestResolveARAccountUsedByLedger: an AR account made by hand under another number (resolved
// by `resolve apply`, phase 23c) is the account of the V5 number's ledger lines: they wait while
// it is not resolved and are Ready on it once it is.
func TestResolveARAccountUsedByLedger(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cloud := &fakeAR{accounts: map[string][]ohip.ARAccount{"HAND7": {arAcc("7", "HAND7")}}, postings: map[string][]ohip.ARPosting{}}
	rows := arRows(t, `X,CO1,N,2026-08-12,100,500,20,SGD,10`)
	out, err := CheckARLedger(ctx, rows, arInput(st), cloud)
	if err != nil || out[0].Status != Waiting || !strings.Contains(out[0].Problem, "not in OPERA Cloud yet") {
		t.Fatalf("before: %+v %v", out, err)
	}
	if err := st.ResolveManual(ctx, []store.Manual{{Entity: store.EntityARAccount, SrcID: "CO1", DstID: "7", Confirmation: "HAND7"}}); err != nil {
		t.Fatal(err)
	}
	out, err = CheckARLedger(ctx, rows, arInput(st), cloud)
	if err != nil || out[0].Status != Ready || out[0].Account.ID != "7" {
		t.Errorf("after: %+v %v", out, err)
	}
}

// TestARLedgerListedOnly (phase 22d): with arAccounts off the AR accounts come from the hotel's
// list. A line of an account neither in OPERA Cloud nor created from the list is Ignore (not
// migrated); a listed account under a new number is followed to it; an account in OPERA Cloud is
// used as before; with arAccounts on the missing account still waits.
func TestARLedgerListedOnly(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	j, err := st.Enqueue(ctx, store.EntityARAccount, "CO1", store.StepCreate, "ar-list.csv", "")
	if err == nil {
		err = st.SetConfirmation(ctx, store.EntityARAccount, "CO1", "AR1001")
	}
	if err == nil {
		err = st.SetMark(ctx, store.EntityARAccount, "CO1", store.StepCreate, store.MarkARList)
	}
	if err == nil {
		j, err = st.Begin(ctx, j)
	}
	if err == nil {
		_, err = st.Done(ctx, j, "7")
	}
	if err != nil {
		t.Fatal(err)
	}
	cloud := &fakeAR{accounts: map[string][]ohip.ARAccount{
		"AR1001": {arAcc("7", "AR1001")}, "CO3": {arAcc("9", "CO3")},
	}, postings: map[string][]ohip.ARPosting{}}
	rows := arRows(t,
		`X,CO1,N,2026-08-12,100,500,20,SGD,10`,
		`X,CO2,N,2026-08-12,101,501,20,SGD,10`,
		`X,CO3,N,2026-08-12,102,502,20,SGD,10`)
	in := arInput(st)
	in.ListedOnly = true
	out, err := CheckARLedger(ctx, rows, in, cloud)
	if err != nil {
		t.Fatal(err)
	}
	if out[0].Status != Ready || out[0].Account.ID != "7" {
		t.Errorf("listed, new number: %+v", out[0].Result)
	}
	if out[1].Status != Ignore || !strings.Contains(out[1].Problem, "not migrated") {
		t.Errorf("not listed: %+v", out[1].Result)
	}
	if out[2].Status != Ready || out[2].Account.ID != "9" {
		t.Errorf("in OPERA Cloud: %+v", out[2].Result)
	}
	in.ListedOnly = false
	if out, err = CheckARLedger(ctx, rows, in, cloud); err != nil || out[1].Status != Waiting {
		t.Errorf("arAccounts on: %+v %v", out[1].Result, err)
	}
}
