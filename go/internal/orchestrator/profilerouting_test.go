package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

func (f *fakeCloud) ProfileCashiering(_ context.Context, id string) ([]ohip.CashieringDetail, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]ohip.CashieringDetail(nil), f.cashiering[id]...), nil
}

// ChangeProfileCashiering behaves as OPERA on UAT HRSSG (2026-11-21): one cashiering entry per
// hotel, replaced by the PUT; with two entries for one hotel the last one wins.
func (f *fakeCloud) ChangeProfileCashiering(_ context.Context, id string, body []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cashPuts++
	f.cashBodies = append(f.cashBodies, string(body))
	var err error
	lost := false
	if f.cashErr != nil {
		err, lost = f.cashErr(f.cashPuts)
	}
	if err != nil && !lost {
		return err
	}
	if f.cashDrop || f.profiles[id] == nil {
		return err
	}
	var b transform.ProfileRoutingBody
	if e := json.Unmarshal(body, &b); e != nil {
		return e
	}
	var list []ohip.CashieringDetail
	for _, e := range b.List {
		d := ohip.CashieringDetail{HotelID: e.HotelID, TaxType: e.TaxType, AutoPopulate: e.RoutingInstructions.AutoPopulateRouting}
		if e.PaymentMethod != nil {
			d.PaymentMethod = e.PaymentMethod.Code
		}
		for _, bi := range e.RoutingInstructions.BillingInstructions {
			d.Codes = append(d.Codes, bi.BillingCode)
		}
		// One entry per hotel: a later entry of the same hotel replaces the earlier one.
		list = slices.DeleteFunc(list, func(x ohip.CashieringDetail) bool { return x.HotelID == d.HotelID })
		list = append(list, d)
	}
	if f.cashiering == nil {
		f.cashiering = map[string][]ohip.CashieringDetail{}
	}
	f.cashiering[id] = list
	return err
}

// routedGuestFile writes a guest export (made-up name) with the given ProfRoutingInstruction rows.
func routedGuestFile(t *testing.T, dir, rows string) string {
	t.Helper()
	path := filepath.Join(dir, "routed.xml")
	writeTestFile(t, path, `<?xml version="1.0" encoding="UTF-8"?><Profile xmlns="profile.fidelio.5.0" profileType="GUEST">`+
		`<IndividualName><nameFirst>Alex</nameFirst><nameSur>Example</nameSur></IndividualName>`+
		`<primaryLanguageID>E</primaryLanguageID>`+
		`<ProfRoutingInstructions>`+rows+`</ProfRoutingInstructions>`+
		`<mfResort>AJM</mfResort><mfResortProfileID>66601</mfResortProfileID></Profile>`)
	return path
}

const routingRB = `<ProfRoutingInstruction routingCode="RB"><mfResort>AJM</mfResort></ProfRoutingInstruction>`
const routingROInactive = `<ProfRoutingInstruction mfInactiveDate="2023-09-19T00:00:00.000" routingCode="RO"><mfResort>AJM</mfResort></ProfRoutingInstruction>`

// TestPostProfileRouting (phase 31a): the codes are set once after the create, in the shape the
// original tool sent, and read back; a re-run sends nothing; a fresh store finds them on the read.
// An inactive V5 row is sent with a warning (user, 2026-11-21).
func TestPostProfileRouting(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	dir := t.TempDir()
	st := openStore(t, filepath.Join(dir, "store.db"))
	files := []string{routedGuestFile(t, dir, routingRB+routingROInactive)}

	res, err := Post(ctx, files, postOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	id, _, _ := st.DstID(ctx, store.EntityProfile, "66601")
	if res.ProfileRouting == nil || *res.ProfileRouting != (ARCounts{Created: 1}) || cloud.cashPuts != 1 {
		t.Fatalf("run 1: %+v, %d puts; %v", res.ProfileRouting, cloud.cashPuts, errorsOf(res.Problems))
	}
	want := `{"profileCashieringDetailList":[` +
		`{"routingInstructions":{"billingInstructions":[{"billingCode":"RB"},{"billingCode":"RO"}],"autoPopulateRouting":false},"hotelId":"AJM"}]}`
	if cloud.cashBodies[0] != want {
		t.Errorf("body\n got %s\nwant %s", cloud.cashBodies[0], want)
	}
	if !hasProblem(res.Problems, "inactive in V5 since 2023-09-19: sent active") {
		t.Errorf("no inactive warning: %v", res.Problems)
	}
	if hasProblem(res.Problems, "routing instructions not migrated") {
		t.Errorf("old warning still there")
	}
	if j, _, _ := st.Get(ctx, store.EntityProfile, "66601", store.StepProfileRouting); j.Status != store.Done || j.DstID != id {
		t.Errorf("job %+v", j)
	}
	res, _ = Post(ctx, files, postOptions(t, st, cloud))
	if *res.ProfileRouting != (ARCounts{Existing: 1}) || cloud.cashPuts != 1 {
		t.Errorf("re-run: %+v, %d puts", res.ProfileRouting, cloud.cashPuts)
	}
	res, _ = Post(ctx, files, postOptions(t, openStore(t, filepath.Join(dir, "fresh.db")), cloud))
	if *res.ProfileRouting != (ARCounts{Existing: 1}) || cloud.cashPuts != 1 {
		t.Errorf("fresh store: %+v, %d puts; %v", res.ProfileRouting, cloud.cashPuts, errorsOf(res.Problems))
	}
}

// TestPostProfileRoutingKeepsExisting: a code, payment method and tax type already on the cloud
// profile are sent back with the missing code, so a PUT that replaces the list loses nothing.
func TestPostProfileRoutingKeepsExisting(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	dir := t.TempDir()
	st := openStore(t, filepath.Join(dir, "store.db"))
	files := []string{routedGuestFile(t, dir, routingRB+routingROInactive)}
	// First run with the PUT failing for good: the profile exists, its routing step failed.
	cloud.cashErr = func(int) (error, bool) {
		return &ohip.HTTPError{Op: "changeProfileCashieringDetails", Status: 400, Detail: "refused"}, false
	}
	res, _ := Post(ctx, files, postOptions(t, st, cloud))
	if *res.ProfileRouting != (ARCounts{Failed: 1}) {
		t.Fatalf("refused: %+v", res.ProfileRouting)
	}
	id, _, _ := st.DstID(ctx, store.EntityProfile, "66601")
	cloud.cashErr = nil
	cloud.cashiering = map[string][]ohip.CashieringDetail{id: {{HotelID: "AJM", PaymentMethod: "CA", TaxType: "02", Codes: []string{"RB"}}}}
	res, _ = Post(ctx, files, postOptions(t, openStore(t, filepath.Join(dir, "fresh.db")), cloud))
	if *res.ProfileRouting != (ARCounts{Created: 1}) {
		t.Fatalf("second run: %+v; %v", res.ProfileRouting, errorsOf(res.Problems))
	}
	want := `{"profileCashieringDetailList":[` +
		`{"paymentMethod":{"code":"CA"},"routingInstructions":{"billingInstructions":[{"billingCode":"RB"},{"billingCode":"RO"}],"autoPopulateRouting":false},"taxType":"02","hotelId":"AJM"}]}`
	if got := cloud.cashBodies[len(cloud.cashBodies)-1]; got != want {
		t.Errorf("body\n got %s\nwant %s", got, want)
	}
	if got := cloud.cashiering[id]; len(got) != 1 || len(got[0].Codes) != 2 || got[0].PaymentMethod != "CA" || got[0].TaxType != "02" {
		t.Errorf("cloud %+v", got)
	}
}

// TestPostProfileRoutingAnswers: a lost answer is unfinished and found on the next run; a PUT
// OHIP accepts without storing it fails on the read-back.
func TestPostProfileRoutingAnswers(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	cloud.cashErr = func(int) (error, bool) { return errors.New("context deadline exceeded"), true }
	dir := t.TempDir()
	st := openStore(t, filepath.Join(dir, "store.db"))
	files := []string{routedGuestFile(t, dir, routingRB)}
	res, _ := Post(ctx, files, postOptions(t, st, cloud))
	if *res.ProfileRouting != (ARCounts{Unfinished: 1}) || cloud.cashPuts != 1 {
		t.Fatalf("lost answer: %+v, %d puts", res.ProfileRouting, cloud.cashPuts)
	}
	cloud.cashErr = nil
	res, _ = Post(ctx, files, postOptions(t, st, cloud))
	if *res.ProfileRouting != (ARCounts{Existing: 1}) || cloud.cashPuts != 1 {
		t.Errorf("next run: %+v, %d puts", res.ProfileRouting, cloud.cashPuts)
	}

	cloud = newFakeCloud()
	cloud.cashDrop = true
	res, _ = Post(ctx, files, postOptions(t, openStore(t, filepath.Join(dir, "drop.db")), cloud))
	if *res.ProfileRouting != (ARCounts{Failed: 1}) || !hasProblem(res.Problems, "accepted by OHIP but is not on profile") {
		t.Errorf("not stored: %+v %v", res.ProfileRouting, errorsOf(res.Problems))
	}
}

// TestPostProfileRoutingUnmapped: an unmapped routing code is an error before posting (hard
// rule 1): the profile is not sent.
func TestPostProfileRoutingUnmapped(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	dir := t.TempDir()
	files := []string{routedGuestFile(t, dir, `<ProfRoutingInstruction routingCode="ZZ"><mfResort>AJM</mfResort></ProfRoutingInstruction>`)}
	res, _ := Post(ctx, files, postOptions(t, openStore(t, filepath.Join(dir, "store.db")), cloud))
	if res.ProfileRouting != nil || cloud.cashPuts != 0 || res.Profiles.Invalid != 1 || !hasProblem(res.Problems, "ZZ") {
		t.Errorf("%+v, profiles %+v, %d puts; %v", res.ProfileRouting, res.Profiles, cloud.cashPuts, errorsOf(res.Problems))
	}
}

// TestDryRunProfileRouting: the PUT follows the create, with the profile placeholder.
func TestDryRunProfileRouting(t *testing.T) {
	popt := postOptions(t, nil, nil)
	opt := options(t, 1, nil)
	opt.Profile, opt.Reservation, opt.Block = popt.Profile, popt.Reservation, popt.Block
	plan, err := BuildPlan(context.Background(), []string{routedGuestFile(t, t.TempDir(), routingRB)}, opt)
	if err != nil {
		t.Fatal(err)
	}
	var put *Request
	for i, r := range plan.Requests {
		if r.Operation == "changeProfileCashieringDetails" {
			put = &plan.Requests[i]
		}
	}
	if put == nil || put.Method != "PUT" || put.Path != "/crm/v1/profiles/{{profile:66601}}/cashieringDetails" {
		t.Fatalf("request %+v", put)
	}
	got, _ := json.Marshal(put.Body)
	want := `{"profileCashieringDetailList":[{"routingInstructions":{"billingInstructions":[{"billingCode":"RB"}],"autoPopulateRouting":false},"hotelId":"AJM"}]}`
	if string(got) != want {
		t.Errorf("body %s", got)
	}
}
