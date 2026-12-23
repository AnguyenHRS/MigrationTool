package orchestrator

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// commissionLists are the HRSSG UAT bank accounts and commission codes (2026-11-04).
var commissionLists = map[string]string{
	catalogue.ListBankAccounts:    `{"items": [{"code": "44331", "description": "TEST Bank"}], "list": "bankAccounts", "source": "cloud"}`,
	catalogue.ListCommissionCodes: `{"items": [{"code": "NON", "description": "Non Commissionable"}], "list": "commissionCodes", "source": "cloud"}`,
}

// withCatalogue gives opt the golden catalogue plus the given list files.
func withCatalogue(t *testing.T, opt PostOptions, lists map[string]string) PostOptions {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(testdata, "catalogue")
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, filepath.Join(dir, e.Name()), string(data))
	}
	for name, content := range lists {
		writeTestFile(t, filepath.Join(dir, name+".json"), content)
	}
	cat, err := catalogue.Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	opt.Profile.Resolver.Catalogue = cat
	opt.Reservation.Resolver.Catalogue = cat
	opt.Block.Resolver.Catalogue = cat
	return opt
}

// agentFile writes a travel agent export (made-up name) with commission plan NON.
func agentFile(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "agent.xml")
	writeTestFile(t, path, `<?xml version="1.0" encoding="UTF-8"?><Profile xmlns="profile.fidelio.5.0" profileType="TRAVEL">`+
		`<IndividualName><nameSur>Example Travel</nameSur></IndividualName>`+
		`<ResortCommissions><ResortCommission><mfResort>AJM</mfResort><commissionPlanCode>NON</commissionPlanCode><mfCommissionCurrencyCode>SGD</mfCommissionCurrencyCode></ResortCommission></ResortCommissions>`+
		`<mfResort>AJM</mfResort><mfResortProfileID>55501</mfResortProfileID></Profile>`)
	return path
}

func commissionOptions(t *testing.T, st *store.Store, cloud Cloud) PostOptions {
	t.Helper()
	opt := withCatalogue(t, postOptions(t, st, cloud), commissionLists)
	opt.Profile.CommissionBankAccount = "44331"
	return opt
}

// TestPostCommissionAccount (phase 17m): set once after the create and read back; a re-run skips
// it without a call; a fresh store finds it on the read first.
func TestPostCommissionAccount(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	dir := t.TempDir()
	st := openStore(t, filepath.Join(dir, "store.db"))
	files := []string{agentFile(t, dir)}

	res, err := Post(ctx, files, commissionOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	id, _, _ := st.DstID(ctx, store.EntityProfile, "55501")
	want := []ohip.CommissionAccountKey{{HotelID: "AJM", BankAccount: "44331", Code: "NON"}}
	if res.Commissions == nil || *res.Commissions != (ARCounts{Created: 1}) || cloud.commPuts != 1 || len(cloud.commissions[id]) != 1 || cloud.commissions[id][0] != want[0] {
		t.Fatalf("run 1: %+v, %d puts, accounts %v; %v", res.Commissions, cloud.commPuts, cloud.commissions, errorsOf(res.Problems))
	}
	if j, _, _ := st.Get(ctx, store.EntityProfile, "55501", store.StepCommissionAccount); j.Status != store.Done || j.DstID != id {
		t.Errorf("job %+v", j)
	}
	res, _ = Post(ctx, files, commissionOptions(t, st, cloud))
	if *res.Commissions != (ARCounts{Existing: 1}) || cloud.commPuts != 1 {
		t.Errorf("re-run: %+v, %d puts", res.Commissions, cloud.commPuts)
	}
	fresh := openStore(t, filepath.Join(dir, "fresh.db"))
	res, _ = Post(ctx, files, commissionOptions(t, fresh, cloud))
	if *res.Commissions != (ARCounts{Existing: 1}) || cloud.commPuts != 1 {
		t.Errorf("fresh store: %+v, %d puts; %v", res.Commissions, cloud.commPuts, errorsOf(res.Problems))
	}

	// Without the setting nothing is sent and nothing is counted.
	cloud2 := newFakeCloud()
	opt := commissionOptions(t, openStore(t, filepath.Join(dir, "none.db")), cloud2)
	opt.Profile.CommissionBankAccount = ""
	res, _ = Post(ctx, files, opt)
	if res.Commissions != nil || cloud2.commPuts != 0 || !hasProblem(res.Problems, "setting commissionBankAccount is empty") {
		t.Errorf("no setting: %+v, %d puts", res.Commissions, cloud2.commPuts)
	}
}

// TestPostCommissionAccountAnswers: a lost answer is unfinished and found on the next run; an add
// OHIP accepts without storing it fails on the read-back.
func TestPostCommissionAccountAnswers(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	cloud.commErr = func(int) (error, bool) { return errors.New("context deadline exceeded"), true }
	dir := t.TempDir()
	st := openStore(t, filepath.Join(dir, "store.db"))
	files := []string{agentFile(t, dir)}
	res, _ := Post(ctx, files, commissionOptions(t, st, cloud))
	if *res.Commissions != (ARCounts{Unfinished: 1}) || cloud.commPuts != 1 {
		t.Fatalf("lost answer: %+v, %d puts", res.Commissions, cloud.commPuts)
	}
	cloud.commErr = nil
	res, _ = Post(ctx, files, commissionOptions(t, st, cloud))
	if *res.Commissions != (ARCounts{Existing: 1}) || cloud.commPuts != 1 {
		t.Errorf("next run: %+v, %d puts", res.Commissions, cloud.commPuts)
	}

	cloud = newFakeCloud()
	cloud.commDrop = true
	res, _ = Post(ctx, files, commissionOptions(t, openStore(t, filepath.Join(dir, "drop.db")), cloud))
	if *res.Commissions != (ARCounts{Failed: 1}) || !hasProblem(res.Problems, "accepted by OHIP but is not on profile") {
		t.Errorf("not stored: %+v %v", res.Commissions, errorsOf(res.Problems))
	}
}

// TestDryRunCommissionAccount: the POST follows the create, with the profile placeholder.
func TestDryRunCommissionAccount(t *testing.T) {
	popt := commissionOptions(t, nil, nil)
	opt := options(t, 1, nil)
	opt.Profile, opt.Reservation, opt.Block = popt.Profile, popt.Reservation, popt.Block
	plan, err := BuildPlan(context.Background(), []string{agentFile(t, t.TempDir())}, opt)
	if err != nil {
		t.Fatal(err)
	}
	var put *Request
	for i, r := range plan.Requests {
		if r.Operation == "postProfileCommissionAccount" {
			put = &plan.Requests[i]
		}
	}
	want := transform.NewAddCommissionAccountBody("AJM", "{{profile:55501}}", transform.CommissionAccount{Code: "NON", BankAccount: "44331"})
	if put == nil || put.Method != "POST" || put.Path != "/crm/v1/profiles/{{profile:55501}}/commissionAccount" || put.Body != want {
		t.Errorf("request %+v", put)
	}
}

// TestPostCommissionAccountNewCode (phase 62e, R-22): no account at the hotel = one add. Another
// code already there is deleted, then added: the fake, as OPERA, refuses a second account, and the
// PUT that UAT refused is gone from the interface.
func TestPostCommissionAccountNewCode(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	files := []string{agentFile(t, dir)}

	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(dir, "add.db"))
	Post(ctx, files, commissionOptions(t, st, cloud))
	if cloud.commPuts != 1 || len(cloud.commDels) != 0 {
		t.Errorf("new account: %d adds, deletes %v", cloud.commPuts, cloud.commDels)
	}

	// The agent is in the cloud with another code: a fresh store finds the profile.
	id, _, _ := st.DstID(ctx, store.EntityProfile, "55501")
	old := ohip.CommissionAccountKey{HotelID: "AJM", BankAccount: "44331", Code: "10P"}
	cloud.commissions[id] = []ohip.CommissionAccountKey{old}
	res, _ := Post(ctx, files, commissionOptions(t, openStore(t, filepath.Join(dir, "set.db")), cloud))
	if len(cloud.commDels) != 1 || cloud.commDels[0] != old || cloud.commPuts != 2 || *res.Commissions != (ARCounts{Created: 1}) ||
		len(cloud.commissions[id]) != 1 || cloud.commissions[id][0].Code != "NON" {
		t.Errorf("changed code: deletes %v, %d adds, %+v, accounts %v; %v", cloud.commDels, cloud.commPuts, res.Commissions, cloud.commissions[id], errorsOf(res.Problems))
	}
}

// TestPostCommissionAccountAddFailsAfterDelete (phase 62e): the error says the old account is
// gone, and the next run of the same file adds the new one.
func TestPostCommissionAccountAddFailsAfterDelete(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	files := []string{agentFile(t, dir)}
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(dir, "a.db"))
	Post(ctx, files, commissionOptions(t, st, cloud))
	id, _, _ := st.DstID(ctx, store.EntityProfile, "55501")
	cloud.commissions[id] = []ohip.CommissionAccountKey{{HotelID: "AJM", BankAccount: "44331", Code: "10P"}}

	cloud.commErr = func(int) (error, bool) {
		return &ohip.HTTPError{Op: "postProfileCommissionAccount", Status: 400, Detail: "refused"}, false
	}
	other := openStore(t, filepath.Join(dir, "b.db"))
	res, _ := Post(ctx, files, commissionOptions(t, other, cloud))
	if *res.Commissions != (ARCounts{Failed: 1}) || !hasProblem(res.Problems, "was deleted, the new one is not there yet") || len(cloud.commissions[id]) != 0 {
		t.Fatalf("failed add: %+v, accounts %v; %v", res.Commissions, cloud.commissions[id], errorsOf(res.Problems))
	}
	cloud.commErr = nil
	res, _ = Post(ctx, files, commissionOptions(t, other, cloud))
	if *res.Commissions != (ARCounts{Created: 1}) || len(cloud.commissions[id]) != 1 || cloud.commissions[id][0].Code != "NON" {
		t.Errorf("next run: %+v, accounts %v; %v", res.Commissions, cloud.commissions[id], errorsOf(res.Problems))
	}
}

// TestPostCommissionAccountNewBank: an account with another bank account is deleted, then the new
// one is posted (UAT 2026-11-05).
func TestPostCommissionAccountNewBank(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	files := []string{agentFile(t, dir)}
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(dir, "a.db"))
	Post(ctx, files, commissionOptions(t, st, cloud))
	id, _, _ := st.DstID(ctx, store.EntityProfile, "55501")
	old := ohip.CommissionAccountKey{HotelID: "AJM", BankAccount: "44332", Code: "10P"}
	cloud.commissions[id] = []ohip.CommissionAccountKey{old}
	res, _ := Post(ctx, files, commissionOptions(t, openStore(t, filepath.Join(dir, "b.db")), cloud))
	want := ohip.CommissionAccountKey{HotelID: "AJM", BankAccount: "44331", Code: "NON"}
	if len(cloud.commDels) != 1 || cloud.commDels[0] != old || cloud.commPuts != 2 ||
		*res.Commissions != (ARCounts{Created: 1}) || len(cloud.commissions[id]) != 1 || cloud.commissions[id][0] != want {
		t.Errorf("deletes %v, %d adds, %+v, accounts %v; %v", cloud.commDels, cloud.commPuts, res.Commissions, cloud.commissions[id], errorsOf(res.Problems))
	}
}
