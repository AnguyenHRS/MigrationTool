package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/utility"
)

// arCloud is a fake OPERA Cloud for Create AR accounts: accounts by number, profiles' details by
// cloud ID. A create adds the account (ID "A<n>") unless refuse is set.
type arCloud struct {
	mu       sync.Mutex
	accounts map[string][]ohip.ARAccount
	profiles map[string]string // cloud profile ID -> profileDetails JSON
	creates  []string          // bodies sent
	refuse   error
}

func (c *arCloud) FindARAccounts(_ context.Context, no string) ([]ohip.ARAccount, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]ohip.ARAccount(nil), c.accounts[no]...), nil
}

func (c *arCloud) GetProfileDetails(_ context.Context, id string) (json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p, ok := c.profiles[id]
	if !ok {
		return nil, errors.New("getProfile " + id + ": 404")
	}
	return json.RawMessage(p), nil
}

func (c *arCloud) CreateARAccount(_ context.Context, body []byte) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.creates = append(c.creates, string(body))
	if c.refuse != nil {
		return "", c.refuse
	}
	var b struct {
		Criteria struct {
			AccountNo, AccountName string
			ProfileID              struct{ ID string }
		}
	}
	if err := json.Unmarshal(body, &b); err != nil {
		return "", err
	}
	id := fmt.Sprintf("A%d", len(c.creates))
	c.accounts[b.Criteria.AccountNo] = append(c.accounts[b.Criteria.AccountNo],
		ohip.ARAccount{ID: id, AccountNo: b.Criteria.AccountNo, ProfileID: b.Criteria.ProfileID.ID, Name: b.Criteria.AccountName})
	return id, nil
}

// cloudCompany is a cloud company profile with an AR address, an email and two telephones, the
// second without its tech type (never sent).
func cloudCompany(name string) string {
	return `{"profileType":"Company","company":{"companyName":"` + name + `"},
		"addresses":{"addressInfo":[{"id":"55","type":"Address","address":{"type":"AR ADDRESS","addressLine":["1 Road"]}}]},
		"emails":{"emailInfo":[{"id":"8","email":{"emailAddress":"ar@acme.test","primaryInd":true,"type":"EMAIL"}}]},
		"telephones":{"telephoneInfo":[{"telephone":{"phoneNumber":"6561234","phoneTechType":"PHONE","phoneUseType":"BUSINESS","primaryInd":true}},
			{"telephone":{"phoneNumber":"999"}}]}}`
}

// arProfileXML is a V5 company profile carrying an AR number.
func arProfileXML(name, arNo string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><Profile xmlns="profile.fidelio.5.0" profileType="CORPORATE">
<IndividualName><nameSur>` + name + `</nameSur></IndividualName>
<mfResort>HRS</mfResort><mfARNumber>` + arNo + `</mfARNumber></Profile>`
}

// arFixture: V5 profiles 11 (CO001), 12 (CO002), 15 (CO005), 16 (CO006) and 18 (CO008) migrated
// to cloud 7001, 7002, 7005, 7006, 7008; 13 (CO003) posted but not created; 14 (CO009, CO010)
// carried by two V5 profiles (14, 19). The app moved profile 11's file into Success. In OPERA
// Cloud: CO002 on 7002, CO005 on 9999, CO008 on 7008; 7006 has no AR address.
func arFixture(t *testing.T, csv string) (Env, *arCloud) {
	t.Helper()
	dir := t.TempDir()
	st := openStore(t)
	ctx := context.Background()
	write := func(name, xml string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(xml), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	post := func(v5, cloud, file string) {
		j, err := st.Enqueue(ctx, store.EntityProfile, v5, store.StepCreate, file, "h")
		if err == nil && cloud != "" {
			if j, err = st.Begin(ctx, j); err == nil {
				_, err = st.Done(ctx, j, cloud)
			}
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "Success"), 0o755); err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(dir, "p11.xml")
	if err := os.WriteFile(filepath.Join(dir, "Success", "p11.xml"), []byte(arProfileXML("ACME", "CO001")), 0o644); err != nil {
		t.Fatal(err)
	}
	post("11", "7001", moved)
	post("12", "7002", write("p12.xml", arProfileXML("BETA", "CO002")))
	post("13", "", write("p13.xml", arProfileXML("GAMMA", "CO003")))
	post("14", "7004", write("p14.xml", arProfileXML("DELTA", "CO009")))
	post("19", "7019", write("p19.xml", arProfileXML("DELTA 2", "CO009")))
	post("15", "7005", write("p15.xml", arProfileXML("EPS", "CO005")))
	post("16", "7006", write("p16.xml", arProfileXML("ZETA", "CO006")))
	post("18", "7008", write("p18.xml", arProfileXML("THETA", "CO008")))
	cloud := &arCloud{
		accounts: map[string][]ohip.ARAccount{
			"CO002": {{ID: "900", AccountNo: "CO002", ProfileID: "7002"}},
			"CO005": {{ID: "901", AccountNo: "CO005", ProfileID: "9999"}},
			"CO008": {{ID: "902", AccountNo: "CO008", ProfileID: "7008"}},
		},
		profiles: map[string]string{
			"7001": cloudCompany("ACME Cloud"), "7002": cloudCompany("BETA"), "7005": cloudCompany("EPS"),
			"7006": `{"profileType":"Company","company":{"companyName":"ZETA"},"addresses":{"addressInfo":[{"id":"60","address":{"type":"BUSINESS"}}]}}`,
			"7008": cloudCompany("THETA"),
		},
	}
	env := Env{
		Cloud: cloud, Store: st, File: "ar-list.csv", HotelID: "HRSSG",
		Settings: config.Settings{Workers: 2, ARAccountType: "DFT", ARAddressType: "AR ADDRESS"},
		Rows:     csvRows(t, ARAccounts{}.Input(), csv),
	}
	return env, cloud
}

func arCheck(t *testing.T, env Env) []utility.Result {
	t.Helper()
	rows, err := ARAccounts{}.Check(context.Background(), env)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// TestARAccountsTemplate: OLD_ACCOUNT_NO required (aliases ACCOUNT_NO, V5_ACCOUNT_NO), then
// NEW_ACCOUNT_NO optional; a tab of Update OPERA Cloud (no group).
func TestARAccountsTemplate(t *testing.T) {
	a, ok := Lookup("ar-accounts")
	if !ok {
		t.Fatal("ar-accounts not listed")
	}
	tm := a.(Templated)
	if tm.Group() != "" {
		t.Errorf("group %q", tm.Group())
	}
	cols := tm.Template()
	if len(cols) != 2 || cols[0].Name != "OLD_ACCOUNT_NO" || !cols[0].Required || cols[1].Name != "NEW_ACCOUNT_NO" || cols[1].Required {
		t.Errorf("template %+v", cols)
	}
	rows := csvRows(t, a.Input(), "ACCOUNT_NO\nCO001\n")
	if rows[0].Get("OLD_ACCOUNT_NO") != "CO001" {
		t.Errorf("alias not read: %+v", rows[0])
	}
}

// TestARAccountsCheck decides every kind of line.
func TestARAccountsCheck(t *testing.T) {
	env, cloud := arFixture(t, strings.Join([]string{
		"OLD_ACCOUNT_NO,NEW_ACCOUNT_NO",
		"CO001,AR1001",                 // 2 Ready: profile 11 read from Success, new number
		"CO002,",                       // 3 Done: CO002 on 7002 already
		"CO003,",                       // 4 Waiting: profile 13 not in OPERA Cloud
		"CO004,",                       // 5 Waiting: no migrated profile carries it
		"CO001,AR1002",                 // 6 Error: CO001 listed twice
		"CO005,",                       // 7 Error: CO005 on another cloud profile
		"CO006,",                       // 8 Error: 7006 has no AR address
		"CO007,AR1001",                 // 9 Error: AR1001 given twice
		"CO009,",                       // 10 Error: on two V5 profiles
		"CO008,AR1008",                 // 11 Error: 7008 already holds CO008
		",AR1009",                      // 12 Error: no V5 number
		"CO011,CO002",                  // 13 Error: CO002 is the V5 number of line 3
		"CO012,ABCDEFGHIJKLMNOPQRSTUV", // 14 Error: longer than 20
	}, "\n")+"\n")
	rows := arCheck(t, env)
	want := "2:Ready 3:Done 4:Waiting 5:Waiting 6:Error 7:Error 8:Error 9:Error 10:Error 11:Error 12:Error 13:Error 14:Error"
	if got := lineStatuses(rows); got != want {
		t.Fatalf("statuses\n got %s\nwant %s", got, want)
	}
	for _, c := range []struct {
		i    int
		part string
	}{
		{0, ""}, {4, "listed twice"}, {5, "belongs to cloud profile 9999"}, {6, "no AR ADDRESS address"},
		{7, "given twice"}, {8, "V5 profiles 14, 19"}, {9, "already has AR account CO008"}, {10, "OLD_ACCOUNT_NO is empty"},
		{11, "V5 number of line 3"}, {12, "longer than 20"},
	} {
		if !strings.Contains(rows[c.i].Problem, c.part) {
			t.Errorf("line %d problem %q, want %q", rows[c.i].Line, rows[c.i].Problem, c.part)
		}
	}
	if rows[0].Profile != "7001" || rows[0].Target != "CO001 -> AR1001" || rows[0].Key != "CO001" {
		t.Errorf("ready row %+v", rows[0])
	}
	if len(cloud.creates) != 0 {
		t.Errorf("a check sent %d creates", len(cloud.creates))
	}
}

// TestARAccountsDryRunSendsNothing: the plan holds one postAccount for the Ready line, built from
// the cloud profile under the new number; nothing is created.
func TestARAccountsDryRunSendsNothing(t *testing.T) {
	env, cloud := arFixture(t, "OLD_ACCOUNT_NO,NEW_ACCOUNT_NO\nCO001,AR1001\nCO002,\n")
	reqs, err := ARAccounts{}.Plan(env, arCheck(t, env))
	if err != nil {
		t.Fatal(err)
	}
	if len(reqs) != 1 || reqs[0].Operation != "postAccount" || reqs[0].Path != "/ars/v1/hotels/HRSSG/accounts" || reqs[0].Name != "AR1001" {
		t.Fatalf("plan %+v", reqs)
	}
	var b struct {
		Criteria struct {
			AccountNo, AccountName, HotelID, Type string
			Primary                               bool
			Address                               struct{ ID, Type string }
			ProfileID                             struct{ ID, IDContext, Type string }
			Email                                 struct{ Email struct{ EmailAddress string } }
			Telephones                            []struct{ Telephone struct{ PhoneNumber string } }
		}
	}
	if err := json.Unmarshal(reqs[0].Body, &b); err != nil {
		t.Fatal(err)
	}
	c := b.Criteria
	if c.AccountNo != "AR1001" || c.AccountName != "ACME Cloud" || c.HotelID != "HRSSG" || c.Type != "DFT" || !c.Primary ||
		c.Address.ID != "55" || c.ProfileID.ID != "7001" || c.ProfileID.IDContext != "OPERA" ||
		c.Email.Email.EmailAddress != "ar@acme.test" || len(c.Telephones) != 1 || c.Telephones[0].Telephone.PhoneNumber != "6561234" {
		t.Errorf("body %s", reqs[0].Body)
	}
	if len(cloud.creates) != 0 {
		t.Errorf("dry run sent %d creates", len(cloud.creates))
	}
}

// TestARAccountsPostAndReRun: the Ready line is created and read back; the job store gets the
// EntityARAccount row (V5 number -> cloud number, mark arList) and the profile's AR step, so the
// AR ledger follows the new number and a profile post creates nothing; the Done line's jobs are
// closed too. A re-run finds both Done and sends nothing.
func TestARAccountsPostAndReRun(t *testing.T) {
	env, cloud := arFixture(t, "OLD_ACCOUNT_NO,NEW_ACCOUNT_NO\nCO001,AR1001\nCO002,\n")
	ctx := context.Background()
	rows := arCheck(t, env)
	sum, err := ARAccounts{}.Post(ctx, env, rows)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Changed != 1 || sum.Done != 1 || len(cloud.creates) != 1 || lineStatuses(rows) != "2:Changed 3:Done" {
		t.Fatalf("summary %+v, %d creates, %s", sum, len(cloud.creates), lineStatuses(rows))
	}
	for _, c := range []struct{ v5No, cloudNo, id, v5Profile string }{
		{"CO001", "AR1001", "A1", "11"}, {"CO002", "CO002", "900", "12"},
	} {
		no, id, ok, err := env.Store.ResolvedAR(ctx, c.v5No)
		if err != nil || !ok || no != c.cloudNo || id != c.id {
			t.Errorf("%s: resolved %q %q %v %v", c.v5No, no, id, ok, err)
		}
		j, ok, err := env.Store.Get(ctx, store.EntityARAccount, c.v5No, store.StepCreate)
		if err != nil || !ok || j.Mark != store.MarkARList {
			t.Errorf("%s: arAccount job %+v %v", c.v5No, j, err)
		}
		p, ok, err := env.Store.Get(ctx, store.EntityProfile, c.v5Profile, store.StepARAccount)
		if err != nil || !ok || p.Status != store.Done || p.DstID != c.id {
			t.Errorf("profile %s AR step %+v %v", c.v5Profile, p, err)
		}
	}
	again := arCheck(t, env)
	if lineStatuses(again) != "2:Done 3:Done" {
		t.Errorf("re-run %s", lineStatuses(again))
	}
	if _, err := (ARAccounts{}).Post(ctx, env, again); err != nil || len(cloud.creates) != 1 {
		t.Errorf("re-run sent %d creates, %v", len(cloud.creates), err)
	}
}

// TestARAccountsRefused: a refused create fails the line and its job; the next check finds it
// Ready again.
func TestARAccountsRefused(t *testing.T) {
	env, cloud := arFixture(t, "OLD_ACCOUNT_NO,NEW_ACCOUNT_NO\nCO001,AR1001\n")
	cloud.refuse = &ohip.HTTPError{Op: "postAccount", Status: 400, Detail: "FOF00290"}
	ctx := context.Background()
	rows := arCheck(t, env)
	sum, err := ARAccounts{}.Post(ctx, env, rows)
	if err != nil || sum.Failed != 1 || rows[0].Status != utility.Failed {
		t.Fatalf("summary %+v %v %+v", sum, err, rows[0])
	}
	j, _, _ := env.Store.Get(ctx, store.EntityARAccount, "CO001", store.StepCreate)
	if j.Status != store.Failed {
		t.Errorf("job %+v", j)
	}
	if _, _, ok, _ := env.Store.ResolvedAR(ctx, "CO001"); ok {
		t.Error("a failed account is resolved")
	}
	if lineStatuses(arCheck(t, env)) != "2:Ready" {
		t.Error("not Ready again")
	}
}

// TestARAccountsNeedsSettings: the AR type and address type are needed also when arAccounts is
// off, and the hotel.
func TestARAccountsNeedsSettings(t *testing.T) {
	env, _ := arFixture(t, "OLD_ACCOUNT_NO\nCO001\n")
	for _, c := range []struct {
		edit func(*Env)
		part string
	}{
		{func(e *Env) { e.Settings.ARAccountType = "" }, "arAccountType"},
		{func(e *Env) { e.Settings.ARAddressType = "" }, "arAddressType"},
		{func(e *Env) { e.HotelID = "" }, "hotel"},
	} {
		e := env
		c.edit(&e)
		if err := (ARAccounts{}).Validate(e); err == nil || !strings.Contains(err.Error(), c.part) {
			t.Errorf("%s: %v", c.part, err)
		}
	}
}
