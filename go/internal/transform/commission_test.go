package transform

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/oxi"
)

// withCatalogueLists returns opt with the golden catalogue plus the given list files
// (name -> snapshot JSON).
func withCatalogueLists(t *testing.T, opt ProfileOptions, lists map[string]string) ProfileOptions {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(testdataDir, "catalogue")
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, e.Name()), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range lists {
		if err := os.WriteFile(filepath.Join(dir, name+".json"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cat, err := catalogue.Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	opt.Resolver.Catalogue = cat
	return opt
}

// hrssgCommission is the HRSSG UAT bank accounts and commission codes (2026-11-04).
var hrssgCommission = map[string]string{
	catalogue.ListBankAccounts:    `{"items": [{"code": "44331", "description": "TEST Bank"}, {"code": "44332", "description": "TestBank2"}], "list": "bankAccounts", "source": "cloud"}`,
	catalogue.ListCommissionCodes: `{"items": [{"code": "10P", "description": "10% Commission"}, {"code": "NON", "description": "Non Commissionable"}], "list": "commissionCodes", "source": "cloud"}`,
}

func agent(codes ...string) *oxi.Profile {
	p := company("TRAVEL")
	for _, c := range codes {
		p.ResortCommissions = append(p.ResortCommissions, oxi.Commission{Resort: "AJM", PlanCode: c, CurrencyCode: "SGD"})
	}
	return p
}

// TestCommissionAccount (phase 17m): the first resolved code with the bank account setting; a
// second code, no setting or a bank account the hotel lacks are warnings and the profile is
// still posted.
func TestCommissionAccount(t *testing.T) {
	opt := withCatalogueLists(t, goldenOptions(t), hrssgCommission)
	opt.CommissionBankAccount = "44331"
	body, ps := Profile(agent("NON"), opt)
	if body == nil || body.CommissionAccount == nil || *body.CommissionAccount != (CommissionAccount{Code: "NON", BankAccount: "44331"}) || len(ps) != 0 {
		t.Fatalf("account %+v problems %+v", body.CommissionAccount, ps)
	}

	body, ps = Profile(agent("NON", "10P"), opt)
	if body.CommissionAccount == nil || body.CommissionAccount.Code != "NON" || len(ps) != 1 || !strings.Contains(ps[0].Problem, "only NON is sent") {
		t.Errorf("two codes: %+v %+v", body.CommissionAccount, ps)
	}

	for name, bank := range map[string]string{"no setting": "", "unknown bank account": "99999"} {
		o := opt
		o.CommissionBankAccount = bank
		body, ps := Profile(agent("NON"), o)
		if body == nil || body.CommissionAccount != nil || HasErrors(ps) || len(ps) != 1 || !strings.Contains(ps[0].Problem, "commission account not sent") {
			t.Errorf("%s: %+v %+v", name, body.CommissionAccount, ps)
		}
	}

	if body, _ := Profile(agent("25%"), opt); body.CommissionAccount != nil {
		t.Errorf("unmapped code sent: %+v", body.CommissionAccount)
	}
	if body, _ := Profile(guest(), opt); body.CommissionAccount != nil {
		t.Errorf("guest has a commission account: %+v", body.CommissionAccount)
	}
}

// TestCommissionAccountBody: the shape of the user's request and Oracle's sample.
func TestCommissionAccountBody(t *testing.T) {
	got, err := json.Marshal(NewCommissionAccountBody("HRSSG", "7834471", CommissionAccount{Code: "NON", BankAccount: "44331"}))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"criteria":{"hotelId":"HRSSG","profileId":{"id":"7834471","type":"Profile"},"bankAccountId":{"id":"44331","type":"BankAccount"},"commissionCode":{"code":"NON"},"validatePending":false}}`
	if string(got) != want {
		t.Errorf("body\n%s\nwant\n%s", got, want)
	}
}

// TestAddCommissionAccountBody: the POST copies the values getProfileCommissionAccount returns.
func TestAddCommissionAccountBody(t *testing.T) {
	got, err := json.Marshal(NewAddCommissionAccountBody("HRSSG", "7832585", CommissionAccount{Code: "10P", BankAccount: "44331"}))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"criteria":{"hotelId":"HRSSG","profileId":{"id":"7832585","type":"Profile","idContext":"OPERA"},"bankAccountId":{"id":"44331","type":"BankAccountId"},"commissionCode":{"code":"10P"}}}`
	if string(got) != want {
		t.Errorf("body\n%s\nwant\n%s", got, want)
	}
}
