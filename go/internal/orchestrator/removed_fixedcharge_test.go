package orchestrator

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"oxi2ohip/internal/ohip"
)

// chargeOnly posts the sample with its fixed charge, then returns the options and files for a
// newer export in which only the fixed charges differ.
func chargeOnly(t *testing.T) (context.Context, *fakeCloud, PostOptions, []string, string) {
	t.Helper()
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := withFixedCharge(t)
	if res, _ := Post(ctx, files, postOptions(t, st, cloud)); *res.FixedCharges != (ARCounts{Created: 1}) {
		t.Fatalf("create: %+v", res.FixedCharges)
	}
	id := ""
	for k := range cloud.fixed {
		id = k
	}
	return ctx, cloud, updateOptions(t, st, cloud), files, id
}

func dropCharges(t *testing.T, file string) {
	t.Helper()
	changeFile(t, file, regexp.MustCompile(`(?s)<ReservationFixedCharges>.*</ReservationFixedCharges>`).FindString(string(mustRead(t, file))), "")
}

const secondCharge = "<ReservationFixedCharge><transactionCode>2010</transactionCode><quantity>1</quantity>" +
	"<price>15</price><frequency>D</frequency><beginDate>2026-05-29</beginDate><endDate>2026-05-30</endDate></ReservationFixedCharge></ReservationFixedCharges>"

const goneWarning = "fixed charge 1034 2026-05-29..2026-05-30 D 100 in OPERA Cloud is not in the V5 export; left as it is"

// TestPostFixedChargesAllRemoved (phase 62f, R-04): V5 removes the reservation's only fixed
// charge and changes nothing else: the charge stays in OPERA Cloud and a warning says so;
// nothing is sent, and a re-run is silent.
func TestPostFixedChargesAllRemoved(t *testing.T) {
	ctx, cloud, opt, files, _ := chargeOnly(t)
	dropCharges(t, files[0])
	res, _ := Post(ctx, files, opt)
	if !hasProblem(res.Problems, goneWarning) || cloud.fixedPosts != 1 || len(errorsOf(res.Problems)) > 0 || len(cloud.linkBodies) != 0 {
		t.Fatalf("%+v fixed %+v, %d posts; %v", res.Reservations, res.FixedCharges, cloud.fixedPosts, res.Problems)
	}
	if res, _ = Post(ctx, files, opt); hasProblem(res.Problems, goneWarning) {
		t.Errorf("re-run warns again: %v", res.Problems)
	}
}

// TestPostFixedChargeAddedAlone: a charge added in V5 is posted although nothing else changed.
func TestPostFixedChargeAddedAlone(t *testing.T) {
	ctx, cloud, opt, files, id := chargeOnly(t)
	changeFile(t, files[0], "</ReservationFixedCharges>", secondCharge)
	res, _ := Post(ctx, files, opt)
	codes := []string{}
	for _, k := range cloud.fixed[id] {
		codes = append(codes, k.Code)
	}
	if *res.FixedCharges != (ARCounts{Created: 1}) || !slices.Equal(codes, []string{"1034", "2010"}) || len(cloud.linkBodies) != 0 {
		t.Fatalf("%+v %v; %v", res.FixedCharges, codes, errorsOf(res.Problems))
	}
	if Post(ctx, files, opt); cloud.fixedPosts != 2 {
		t.Errorf("re-run: %d posts", cloud.fixedPosts)
	}
}

// TestPostFixedChargeAmountAlone: a changed amount is reported and nothing is added.
func TestPostFixedChargeAmountAlone(t *testing.T) {
	ctx, cloud, opt, files, id := chargeOnly(t)
	changeFile(t, files[0], "<price>100</price>", "<price>120</price>")
	res, _ := Post(ctx, files, opt)
	if !hasProblem(res.Problems, "changed, not added") || cloud.fixedPosts != 1 || !slices.Equal(cloud.fixed[id], []ohip.FixedChargeKey{{Code: "1034", Start: "2026-05-29", End: "2026-05-30", Frequency: "D", Amount: 100}}) {
		t.Errorf("%+v %v; %v", res.FixedCharges, cloud.fixed[id], res.Problems)
	}
}

// TestPostFixedChargeNotRechecked: with updates off a changed export sends nothing; an older
// export posted after a newer one does not bring back a charge the newer one no longer has.
func TestPostFixedChargeNotRechecked(t *testing.T) {
	ctx, cloud, opt, files, id := chargeOnly(t)
	off := opt
	off.UpdateChanged = false
	changeFile(t, files[0], "</ReservationFixedCharges>", secondCharge)
	if Post(ctx, files, off); cloud.fixedPosts != 1 {
		t.Fatalf("updates off: %d posts", cloud.fixedPosts)
	}

	older := string(mustRead(t, files[0])) // holds both charges
	label := regexp.MustCompile(`(\|RESERVATION\|)(\d+)(\|)`)
	if !label.MatchString(older) {
		t.Fatal("sample has no label")
	}
	dropCharges(t, files[0])
	newer := label.ReplaceAllString(string(mustRead(t, files[0])), "${1}999999999${3}")
	if err := os.WriteFile(files[0], []byte(newer), 0o644); err != nil {
		t.Fatal(err)
	}
	Post(ctx, files, opt)
	cloud.fixed[id] = nil // the hotel removes the charge in OPERA Cloud
	if err := os.WriteFile(files[0], []byte(older), 0o644); err != nil {
		t.Fatal(err)
	}
	if Post(ctx, files, opt); cloud.fixedPosts != 1 {
		t.Errorf("older export: %d posts, charges %v", cloud.fixedPosts, cloud.fixed[id])
	}
}
