package transform

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

// arTemplate reads a docs/ohip-templates file with its comment lines removed and the
// placeholders filled.
func arTemplate(t *testing.T, name string, vals map[string]string) map[string]any {
	t.Helper()
	b, err := os.ReadFile("../../../docs/ohip-templates/" + name)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, l := range strings.Split(string(b), "\n") {
		if !strings.HasPrefix(strings.TrimSpace(l), "//") {
			lines = append(lines, l)
		}
	}
	s := strings.Join(lines, "\n")
	for k, v := range vals {
		s = strings.ReplaceAll(s, "{{"+k+"}}", v)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return m
}

func asMap(t *testing.T, v any) map[string]any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

const arRead = `{"accountDetails": {"hotelId": "HRSSG", "accountName": "Acme", "accountId": {"id": "4021"},
 "accountNo": "CO001", "profileId": {"id": "7970519", "type": "Profile"}, "creditLimit": {"amount": 500},
 "address": {"id": "88", "type": "Address"}, "email": {"email": {"emailAddress": "ar@acme.test"}},
 "telephones": [{"telephone": {"phoneNumber": "2"}}, {"telephone": {"phoneNumber": "1"}}],
 "notes": [{"id": "77", "comment": {"text": {"value": "Pay by 30"}, "commentTitle": "Terms", "type": "AR_NOTES"}}],
 "status": {"restricted": false}, "batchStatement": true, "emailStatementsReminders": false,
 "primary": true, "type": "DFT", "permanent": true}}`

// TestParseCloudARAccount: every value the two fields need, the values kept and the notes.
func TestParseCloudARAccount(t *testing.T) {
	a, err := ParseCloudARAccount([]byte(arRead))
	if err != nil {
		t.Fatal(err)
	}
	if a.AccountNo != "CO001" || a.ProfileID != "7970519" || a.AddressID != "88" || a.Type != "DFT" || a.CreditLimit == nil || *a.CreditLimit != 500 {
		t.Errorf("account = %+v", a)
	}
	if a.Keep["accountName"] != "Acme" || a.Keep["email"] != "ar@acme.test" || a.Keep["telephones"] != "1,2" {
		t.Errorf("keep = %v", a.Keep)
	}
	if len(a.Notes) != 1 || a.Notes[0] != (CloudARNote{"77", "AR_NOTES", "Terms", "Pay by 30"}) {
		t.Errorf("notes = %+v", a.Notes)
	}
}

// TestARAccountTypeBodyTemplate: the body is the user's working request, filled from the read
// and the CSV.
func TestARAccountTypeBodyTemplate(t *testing.T) {
	a, _ := ParseCloudARAccount([]byte(arRead))
	credit := 1500.0
	b, err := NewARAccountTypeBody("HRSSG", a, " city ", &credit)
	if err != nil {
		t.Fatal(err)
	}
	want := arTemplate(t, "putAccount.jsonc", map[string]string{"hotelidd": "HRSSG", "arnumber": "CO001",
		"profileid": "7970519", "accountcredit": "1500", "addressid": "88", "accounttype": "CITY"})
	if got := asMap(t, b); !reflect.DeepEqual(got, want) {
		t.Errorf("body = %v\nwant %v", got, want)
	}
}

// TestARAccountTypeBodyKeepsFlags: flags and credit limit come from the read; no type, no
// account number or no profile is an error, never "".
func TestARAccountTypeBodyKeepsFlags(t *testing.T) {
	a, _ := ParseCloudARAccount([]byte(strings.Replace(arRead, `"primary": true`, `"primary": false`, 1)))
	b, err := NewARAccountTypeBody("HRSSG", a, "CITY", nil)
	if err != nil {
		t.Fatal(err)
	}
	if b.AccountDetails.Primary || b.AccountDetails.CreditLimit == nil || b.AccountDetails.CreditLimit.Amount != 500 {
		t.Errorf("body = %+v", b.AccountDetails)
	}
	a.CreditLimit, a.AddressID = nil, ""
	b, _ = NewARAccountTypeBody("HRSSG", a, "CITY", nil)
	if m := asMap(t, b)["accountDetails"].(map[string]any); m["creditLimit"] != nil || m["address"] != nil {
		t.Errorf("empty credit limit or address sent: %v", m)
	}
	if _, err := NewARAccountTypeBody("HRSSG", a, " ", nil); err == nil {
		t.Error("empty type accepted")
	}
	a.ProfileID = ""
	if _, err := NewARAccountTypeBody("HRSSG", a, "CITY", nil); err == nil {
		t.Error("no profile accepted")
	}
}

// TestARNoteBodyTemplate: the body is the user's working request; an empty title is left out.
func TestARNoteBodyTemplate(t *testing.T) {
	a, _ := ParseCloudARAccount([]byte(arRead))
	b, err := NewARNoteBody("HRSSG", "4021", a, "Terms", "Pay by 15")
	if err != nil {
		t.Fatal(err)
	}
	want := arTemplate(t, "postAccountComment.jsonc", map[string]string{"hotelidd": "HRSSG", "arnumber": "CO001",
		"profileid": "7970519", "accountid": "4021", "accountnotes": "Pay by 15", "accountnotestitle": "Terms"})
	if got := asMap(t, b); !reflect.DeepEqual(got, want) {
		t.Errorf("body = %v\nwant %v", got, want)
	}
	b, _ = NewARNoteBody("HRSSG", "4021", a, "", "x")
	if c := asMap(t, b)["commentInfo"].(map[string]any)["comment"].(map[string]any); c["commentTitle"] != nil {
		t.Errorf("empty title sent: %v", c)
	}
	if _, err := NewARNoteBody("HRSSG", "4021", a, "t", " "); err == nil {
		t.Error("empty text accepted")
	}
}

// TestARKeys: case and spaces aside; the credit limit only when given.
func TestARKeys(t *testing.T) {
	c := 1500.0
	if ARTypeKey(" city", nil) != "type=CITY" || ARTypeKey("CITY", &c) != "type=CITY|credit=1500" {
		t.Error(ARTypeKey("CITY", &c))
	}
	if ARNoteKey("ar_notes", " Terms ", "Pay  by 15") != ARNoteKey("AR_NOTES", "terms", "pay by 15") {
		t.Error("note keys differ")
	}
}
