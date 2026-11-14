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
