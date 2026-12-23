package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
	"oxi2ohip/internal/utility"
)

// arFieldCloud is a fake OPERA Cloud for the AR fields: accounts by ID, found by number.
// ignore answers 2xx and changes nothing.
type arFieldCloud struct {
	mu       sync.Mutex
	accounts map[string]*arAcc
	writes   []string
	nextID   int
	ignore   bool
	typesErr error // the AR account type list cannot be read
}

func (c *arFieldCloud) ARAccountTypes(context.Context) ([]string, error) {
	return []string{"COM", "DFT", "CITY"}, c.typesErr
}

type arAcc struct {
	No, Profile, Type, Name string
	Credit                  *float64
	Notes                   []transform.CloudARNote
}

func (c *arFieldCloud) FindARAccounts(_ context.Context, no string) ([]ohip.ARAccount, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []ohip.ARAccount
	for id, a := range c.accounts {
		if a.No == no {
			out = append(out, ohip.ARAccount{ID: id, AccountNo: no, ProfileID: a.Profile})
		}
	}
	return out, nil
}

func (c *arFieldCloud) GetARAccount(_ context.Context, id string) (json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a, ok := c.accounts[id]
	if !ok {
		return nil, fmt.Errorf("no account %s", id)
	}
	d := map[string]any{"hotelId": "HRSSG", "accountNo": a.No, "accountName": a.Name, "type": a.Type,
		"profileId": map[string]string{"id": a.Profile}, "address": map[string]string{"id": "88"}, "primary": false}
	if a.Credit != nil {
		d["creditLimit"] = map[string]float64{"amount": *a.Credit}
	}
	var notes []any
	for _, n := range a.Notes {
		notes = append(notes, map[string]any{"id": n.ID, "comment": map[string]any{"text": map[string]string{"value": n.Text}, "commentTitle": n.Title, "type": n.Type}})
	}
	d["notes"] = notes
	return json.Marshal(map[string]any{"accountDetails": d})
}

func (c *arFieldCloud) UpdateARAccount(_ context.Context, id string, body []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.writes = append(c.writes, "PUT "+id+" "+string(body))
	if c.ignore {
		return nil
	}
	var b transform.ARAccountTypeBody
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	a := c.accounts[id]
	a.Type = b.AccountDetails.Type
	if b.AccountDetails.CreditLimit != nil {
		v := b.AccountDetails.CreditLimit.Amount
		a.Credit = &v
	}
	return nil
}

func (c *arFieldCloud) AddARNote(_ context.Context, id string, body []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.writes = append(c.writes, "POST "+id+" "+string(body))
	if c.ignore {
		return nil
	}
	var b transform.ARNoteBody
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	c.nextID++
	n := b.CommentInfo.Comment
	a := c.accounts[id]
	a.Notes = append(a.Notes, transform.CloudARNote{ID: fmt.Sprint(900 + c.nextID), Type: n.Type, Title: n.CommentTitle, Text: n.Text.Value})
	return nil
}

var arTypeAction, arNoteAction = FieldAction{ARType}, FieldAction{ARNote}

// arFieldFixture: CO001 (account 4021, DFT, credit 500, one AR note) and CO002 (4022, CITY) are in
// OPERA Cloud; DUP is on two accounts; CO009 was renamed AR9 by Create AR accounts (store).
func arFieldFixture(t *testing.T, a FieldAction, csv string) (Env, *arFieldCloud) {
	t.Helper()
	st := openStore(t)
	ctx := context.Background()
	j, err := st.Enqueue(ctx, store.EntityARAccount, "CO009", store.StepCreate, "ar.csv", "")
	if err == nil {
		j, err = st.Begin(ctx, j)
	}
	if err == nil {
		_, err = st.Done(ctx, j, "4029")
	}
	if err != nil {
		t.Fatal(err)
	}
	credit := 500.0
	cloud := &arFieldCloud{accounts: map[string]*arAcc{
		"4021": {No: "CO001", Profile: "7970519", Type: "DFT", Name: "Acme", Credit: &credit,
			Notes: []transform.CloudARNote{{ID: "77", Type: "AR_NOTES", Title: "Terms", Text: "Pay by 30"}}},
		"4022": {No: "CO002", Profile: "7970600", Type: "CITY", Name: "Beta"},
		"4023": {No: "DUP", Profile: "1", Type: "DFT"},
		"4024": {No: "DUP", Profile: "2", Type: "DFT"},
		"4029": {No: "AR9", Profile: "7970601", Type: "DFT", Name: "Gamma"},
	}}
	env := Env{
		Cloud: cloud, Store: st, Settings: config.Settings{Workers: 2}, File: "ar.csv", HotelID: "HRSSG",
		Rows:     csvRows(t, a.Input(), csv),
		Resolver: transform.Resolver{Mapping: mappingSet(t)},
	}
	return env, cloud
}

// TestARTypeCheck: every line's outcome. AR type is sent with PUT, so OPERA Cloud is not read
// for it (phase 55): the type held, another credit limit or another type are all Ready (sent,
// overwritten); not in OPERA Cloud = Waiting; a number on two accounts, an empty type or a bad
// credit limit = Error; the store's account (renamed number) is found by the V5 number.
func TestARTypeCheck(t *testing.T) {
	env, _ := arFieldFixture(t, arTypeAction, "AR_NUMBER,AR_TYPE,CREDIT_LIMIT\n"+
		"CO002,city,\n"+ // 2: the type held
		"CO001,DFT,500\n"+ // 3: type and credit held
		"CO001,DFT,900\n"+ // 4: other credit
		"CO001,CITY,\n"+ // 5: other type
		"NONE,CITY,\n"+ // 6: no such account
		"DUP,CITY,\n"+ // 7: two accounts
		"CO002,,\n"+ // 8: no type
		"CO002,CITY,abc\n"+ // 9: bad credit
		"CO009,CITY,\n") // 10: the store's account 4029
	rows, err := arTypeAction.Check(context.Background(), env)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := lineStatuses(rows), "2:Ready 3:Ready 4:Ready 5:Ready 6:Waiting 7:Error 8:Error 9:Error 10:Ready"; got != want {
		t.Fatalf("statuses = %s, want %s", got, want)
	}
	if rows[8].Account != "4029" || rows[3].Account != "4021" {
		t.Errorf("accounts = %q %q", rows[8].Account, rows[3].Account)
	}
}

// TestARTypePost: the PUT carries the new type, the account's flags and address; a rerun finds
// the line Done in the job store and sends nothing.
func TestARTypePost(t *testing.T) {
	env, cloud := arFieldFixture(t, arTypeAction, "AR_NUMBER,AR_TYPE,CREDIT_LIMIT\nCO001,CITY,1500\n")
	ctx := context.Background()
	rows, err := arTypeAction.Check(ctx, env)
	if err != nil {
		t.Fatal(err)
	}
	sum, err := arTypeAction.Post(ctx, env, rows)
	if err != nil || sum.Changed != 1 || rows[0].Status != utility.Changed {
		t.Fatalf("post: %v %+v %+v", err, sum, rows)
	}
	a := cloud.accounts["4021"]
	if a.Type != "CITY" || *a.Credit != 1500 || len(cloud.writes) != 1 {
		t.Errorf("account %+v, writes %v", a, cloud.writes)
	}
	w := cloud.writes[0]
	if !strings.HasPrefix(w, "PUT 4021 ") || !strings.Contains(w, `"accountNo":"CO001"`) || !strings.Contains(w, `"primary":false`) || !strings.Contains(w, `"id":"88"`) {
		t.Errorf("body = %s", w)
	}
	rows, _ = arTypeAction.Check(ctx, env)
	if rows[0].Status != utility.Done {
		t.Errorf("rerun: %+v", rows[0])
	}
}

// TestARTypeAnswerIsResult: OHIP's 2xx is the result: no read-back (phase 55).
func TestARTypeAnswerIsResult(t *testing.T) {
	env, cloud := arFieldFixture(t, arTypeAction, "AR_NUMBER,AR_TYPE\nCO001,CITY\n")
	cloud.ignore = true
	ctx := context.Background()
	rows, _ := arTypeAction.Check(ctx, env)
	if _, err := arTypeAction.Post(ctx, env, rows); err != nil {
		t.Fatal(err)
	}
	if rows[0].Status != utility.Changed || len(cloud.writes) != 1 {
		t.Errorf("%+v, writes %d", rows[0], len(cloud.writes))
	}
}

// TestARNoteCheckAndPost: AR notes are sent with POST, so the post reads the account first
// (phase 55): the same note (case and spaces aside) = Done, not sent; a new one is added with
// the account's number and profile. The check reads no notes.
func TestARNoteCheckAndPost(t *testing.T) {
	env, cloud := arFieldFixture(t, arNoteAction, "AR_NUMBER,NOTE_TITLE,NOTES\n"+
		"CO001,terms,pay  BY 30\n"+ // 2: held
		"CO001,Terms,Pay by 15\n"+ // 3: new
		"CO002,,\n"+ // 4: no text
		"NONE,,x\n") // 5: waits
	ctx := context.Background()
	rows, err := arNoteAction.Check(ctx, env)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := lineStatuses(rows), "2:Ready 3:Ready 4:Error 5:Waiting"; got != want {
		t.Fatalf("statuses = %s, want %s", got, want)
	}
	if _, err := arNoteAction.Post(ctx, env, rows); err != nil {
		t.Fatal(err)
	}
	if rows[0].Status != utility.Done || rows[1].Status != utility.Changed || len(cloud.writes) != 1 {
		t.Fatalf("post: %+v %v", rows[1], cloud.writes)
	}
	w := cloud.writes[0]
	for _, s := range []string{"POST 4021 ", `"type":"AR_NOTES"`, `"accountNo":"CO001"`, `"id":"7970519"`, `"id":"4021","type":"AccountId"`} {
		if !strings.Contains(w, s) {
			t.Errorf("body lacks %s: %s", s, w)
		}
	}
	if n := len(cloud.accounts["4021"].Notes); n != 2 {
		t.Errorf("%d notes", n)
	}
}

// TestARNotePlan: the dry run's request is the postAccountComment of the account.
func TestARNotePlan(t *testing.T) {
	env, cloud := arFieldFixture(t, arNoteAction, "AR_NUMBER,NOTES\nCO002,Call before billing\n")
	rows, _ := arNoteAction.Check(context.Background(), env)
	reqs, err := arNoteAction.Plan(env, rows)
	if err != nil || len(reqs) != 1 {
		t.Fatalf("plan: %v %v", err, reqs)
	}
	if r := reqs[0]; r.Method != "POST" || r.Path != "/ars/v1/hotels/HRSSG/accounts/4022/comments" || r.Operation != "postAccountComment" {
		t.Errorf("request = %+v", r)
	}
	if len(cloud.writes) != 0 {
		t.Errorf("plan wrote: %v", cloud.writes)
	}
}

// TestARTypeUnknown (phase 62e, R-24): a type the hotel does not have is an error naming the
// hotel's types, in the check and the post, and nothing is planned or sent. A line an earlier run
// reported as sent is an error too.
func TestARTypeUnknown(t *testing.T) {
	env, cloud := arFieldFixture(t, arTypeAction, "AR_NUMBER,AR_TYPE\nCO001,NOPE\nCO002,com\n")
	ctx := context.Background()
	rows, err := arTypeAction.Check(ctx, env)
	if err != nil {
		t.Fatal(err)
	}
	if got := lineStatuses(rows); got != "2:Error 3:Ready" {
		t.Fatalf("statuses = %s", got)
	}
	if want := "AR_TYPE NOPE is not one of the hotel's AR account types (COM, DFT, CITY)"; rows[0].Problem != want || rows[0].Code != "NOPE" {
		t.Errorf("row = %+v", rows[0])
	}
	if reqs, err := arTypeAction.Plan(env, rows); err != nil || len(reqs) != 1 {
		t.Errorf("plan: %v %v", err, reqs)
	}
	if _, err := arTypeAction.Post(ctx, env, rows); err != nil || len(cloud.writes) != 1 || !strings.HasPrefix(cloud.writes[0], "PUT 4022 ") {
		t.Errorf("post: %v %v", err, cloud.writes)
	}
}

// TestARTypeListReadFails: without the list nothing is sent.
func TestARTypeListReadFails(t *testing.T) {
	env, cloud := arFieldFixture(t, arTypeAction, "AR_NUMBER,AR_TYPE\nCO001,CITY\n")
	cloud.typesErr = errors.New("HTTP 503")
	rows, err := arTypeAction.Check(context.Background(), env)
	if err != nil {
		t.Fatal(err)
	}
	if rows[0].Status != utility.Error || !strings.Contains(rows[0].Problem, "read the hotel's AR account types: HTTP 503") || len(cloud.writes) != 0 {
		t.Errorf("row = %+v", rows[0])
	}
}
