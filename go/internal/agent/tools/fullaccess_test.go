package tools

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/agent/mask"
)

// fullDoc is a profile with a name, e-mails and a card. 4111111111111111 is the industry test
// number (decisions.md 2026-10-08), built here and never stored under testdata/.
const fullDoc = `<?xml version="1.0" encoding="UTF-8"?>
<Profile xmlns="profile.fidelio.5.0" profileType="GUEST">
  <IndividualName>
    <nameFirst>Ann</nameFirst>
    <nameSur>Lee</nameSur>
  </IndividualName>
  <CreditCards>
    <CreditCard>
      <creditCardCode>VA</creditCardCode>
      <creditCardNumber>4111111111111111</creditCardNumber>
      <creditCardExpire>2030-12-31</creditCardExpire>
    </CreditCard>
  </CreditCards>
  <PhoneNumbers>
    <PhoneNumber phoneNumberType="ALT_EMAIL"><phoneNumber>Ann &lt;ann@example.com&gt;</phoneNumber></PhoneNumber>
  </PhoneNumbers>
  <ElectronicAddresses>
    <ElectronicAddress electronicAddressType="EMAIL"><eAddress>ann.lee@example,com</eAddress></ElectronicAddress>
    <ElectronicAddress electronicAddressType="EMAIL"><eAddress>ann@localhost</eAddress></ElectronicAddress>
    <ElectronicAddress electronicAddressType="EMAIL"><eAddress>ann@example.com</eAddress></ElectronicAddress>
  </ElectronicAddresses>
</Profile>
`

func fullEnv(t *testing.T, full bool) (Env, string) {
	t.Helper()
	env := testEnv(t)
	env.XMLAccess, env.XMLFullAccess = true, full
	file := filepath.Join(t.TempDir(), "profile.xml")
	if err := os.WriteFile(file, []byte(fullDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	return env, file
}

func proposeOne(t *testing.T, env Env, file, changes string) error {
	t.Helper()
	_, err := call(t, env, "propose_xml_changes", `{"file":`+jsonString(file)+`,"reason":"test","changes":`+changes+`}`)
	return err
}

// applyOnly accepts the one proposal there is and returns the file after it.
func applyOnly(t *testing.T, env Env, file string) []byte {
	t.Helper()
	list, _ := LoadXMLChanges(env.RunsDir)
	if len(list) != 1 {
		t.Fatalf("want one proposal, got %+v", list)
	}
	if _, backup, err := ApplyXMLChange(env.RunsDir, list[0].ID); err != nil {
		t.Fatal(err)
	} else if b, _ := os.ReadFile(backup); string(b) != fullDoc {
		t.Error("the backup is not the original")
	}
	out, _ := os.ReadFile(file)
	return out
}

// TestFullAccessSetsPersonalField: with full XML access a name and an e-mail can change (also to
// non-ASCII text); without it they are refused.
func TestFullAccessSetsPersonalField(t *testing.T) {
	changes := `[{"path":"IndividualName/nameFirst","from":"Ann","to":"Anné"},{"path":"ElectronicAddresses/ElectronicAddress[1]/eAddress","from":"ann.lee@example,com","to":"ann.lee@example.com"}]`
	env, file := fullEnv(t, false)
	if err := proposeOne(t, env, file, changes); err == nil || !strings.Contains(err.Error(), "personal") {
		t.Fatalf("without full access: %v", err)
	}
	env, file = fullEnv(t, true)
	if err := proposeOne(t, env, file, changes); err != nil {
		t.Fatal(err)
	}
	list, _ := LoadXMLChanges(env.RunsDir)
	if len(list) != 1 || !list[0].Full {
		t.Fatalf("the proposal must carry its access level: %+v", list)
	}
	want := strings.NewReplacer("<nameFirst>Ann<", "<nameFirst>Anné<", "ann.lee@example,com", "ann.lee@example.com").Replace(fullDoc)
	if got := applyOnly(t, env, file); string(got) != want {
		t.Errorf("applied:\n%s", got)
	}
}

// TestFullAccessRefusesCard: card fields, a card number as a new value and masked values are
// refused whatever the access level.
func TestFullAccessRefusesCard(t *testing.T) {
	env, file := fullEnv(t, true)
	for name, changes := range map[string]string{
		"card field":       `[{"path":"CreditCards/CreditCard/creditCardExpire","from":"2030-12-31","to":"2031-12-31"}]`,
		"card code":        `[{"path":"CreditCards/CreditCard/creditCardCode","from":"VA","to":"MC"}]`,
		"pan as new value": `[{"path":"IndividualName/nameSur","from":"Lee","to":"4111 1111 1111 1111"}]`,
		"masked value":     `[{"path":"IndividualName/nameSur","from":"Lee","to":"` + mask.Masked + `"}]`,
		"remove card":      `[{"op":"remove","path":"CreditCards"}]`,
		"add card":         `[{"op":"add","path":"PhoneNumbers","xml":"<CreditCard><creditCardCode>VA</creditCardCode></CreditCard>"}]`,
	} {
		if err := proposeOne(t, env, file, changes); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if list, _ := LoadXMLChanges(env.RunsDir); len(list) != 0 {
		t.Errorf("proposals left: %+v", list)
	}
}

// TestReadXMLFullAccessMasksCardsOnly: full access shows names and e-mails; the card block is a
// placeholder and its number is nowhere.
func TestReadXMLFullAccessMasksCardsOnly(t *testing.T) {
	env, file := fullEnv(t, true)
	out, err := call(t, env, "read_xml", `{"file":`+jsonString(file)+`}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "<nameFirst>Ann</nameFirst>") || !strings.Contains(out, "ann@example.com") || !strings.Contains(out, mask.CardPlaceholder(1)) {
		t.Errorf("full view:\n%s", out)
	}
	if strings.Contains(out, "1111") || strings.Contains(out, "creditCardExpire") {
		t.Errorf("card data in the full view:\n%s", out)
	}
	env.XMLFullAccess = false
	if out, _ = call(t, env, "read_xml", `{"file":`+jsonString(file)+`}`); strings.Contains(out, "Ann<") || strings.Contains(out, "ann@example.com") {
		t.Errorf("masked view shows personal data:\n%s", out)
	}
}

// TestReplaceElement: a whole element is rewritten; elsewhere nothing changes.
func TestReplaceElement(t *testing.T) {
	env, file := fullEnv(t, true)
	if err := proposeOne(t, env, file, `[{"op":"replace","path":"IndividualName","xml":"<IndividualName>\n    <nameFirst>Anne</nameFirst>\n    <nameSur>Lee-Smith</nameSur>\n  </IndividualName>"}]`); err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(strings.Replace(fullDoc, "<nameFirst>Ann<", "<nameFirst>Anne<", 1), "<nameSur>Lee<", "<nameSur>Lee-Smith<", 1)
	if got := applyOnly(t, env, file); string(got) != want {
		t.Errorf("applied:\n%s", got)
	}
	// Without full access an element holding personal data cannot be rewritten.
	env, file = fullEnv(t, false)
	if err := proposeOne(t, env, file, `[{"op":"replace","path":"IndividualName","xml":"<IndividualName/>"}]`); err == nil {
		t.Error("replace of personal data without full access accepted")
	}
}

// TestReplaceRootKeepsCards: the whole document can be rewritten from read_xml's view; the card
// comes back byte for byte from the placeholder. Dropping, moving out of range or repeating a
// placeholder, or writing a card, is refused.
func TestReplaceRootKeepsCards(t *testing.T) {
	env, file := fullEnv(t, true)
	view, err := call(t, env, "read_xml", `{"file":`+jsonString(file)+`}`)
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(view, "<Profile")
	body := strings.Replace(view[start:], "ann@localhost", "ann@example.org", 1)
	if err := proposeOne(t, env, file, `[{"op":"replace","path":"/","xml":`+jsonString(body)+`}]`); err != nil {
		t.Fatal(err)
	}
	got := applyOnly(t, env, file)
	if want := strings.Replace(fullDoc, "ann@localhost", "ann@example.org", 1); !bytes.Equal(got, []byte(want)) {
		t.Errorf("applied:\n%s", got)
	}

	env, file = fullEnv(t, true)
	ph := mask.CardPlaceholder(1)
	for name, xml := range map[string]string{
		"card dropped":    strings.Replace(body, ph, "", 1),
		"card twice":      strings.Replace(body, ph, ph+ph, 1),
		"unknown card":    strings.Replace(body, ph, mask.CardPlaceholder(2), 1),
		"card written":    strings.Replace(body, ph, "<CreditCards><CreditCard><creditCardCode>VA</creditCardCode></CreditCard></CreditCards>", 1),
		"not well-formed": strings.Replace(body, "</Profile>", "", 1),
	} {
		if err := proposeOne(t, env, file, `[{"op":"replace","path":"/","xml":`+jsonString(xml)+`}]`); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// A placeholder may not leave its element: replacing IndividualName cannot take the card.
	if err := proposeOne(t, env, file, `[{"op":"replace","path":"IndividualName","xml":`+jsonString("<IndividualName>"+ph+"</IndividualName>")+`}]`); err == nil {
		t.Error("a card placeholder outside its element accepted")
	}
}

// TestCheckEmailsTool: partly shown without full access, whole with it; the ALT_EMAIL phone
// entry is checked; a valid address is not listed.
func TestCheckEmailsTool(t *testing.T) {
	env, file := fullEnv(t, false)
	out, err := call(t, env, "check_emails", `{"path":`+jsonString(filepath.Dir(file))+`}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "1 files checked: 2 e-mails with a safe fix, 1 to check by hand") ||
		!strings.Contains(out, "PhoneNumbers[1]/PhoneNumber[1]/phoneNumber[1]") || !strings.Contains(out, "fix: a***@example.com") ||
		!strings.Contains(out, "domain has no dot | no safe fix") || strings.Contains(out, "ann.lee") || strings.Contains(out, "ElectronicAddress[3]") {
		t.Errorf("check:\n%s", out)
	}
	env.XMLFullAccess = true
	if out, _ = call(t, env, "check_emails", `{"path":`+jsonString(file)+`}`); !strings.Contains(out, "fix: ann.lee@example.com") {
		t.Errorf("full check:\n%s", out)
	}
}

// TestFixEmailsNeedsFullAccess: one proposal for the file with the safe fixes; Accept changes
// only those fields; without full access nothing is proposed.
func TestFixEmailsNeedsFullAccess(t *testing.T) {
	env, file := fullEnv(t, false)
	if _, err := call(t, env, "fix_emails", `{"path":`+jsonString(file)+`}`); err == nil || !strings.Contains(err.Error(), "full XML access") {
		t.Fatalf("without full access: %v", err)
	}
	env.XMLFullAccess = true
	out, err := call(t, env, "fix_emails", `{"path":`+jsonString(file)+`}`)
	if err != nil || !strings.Contains(out, "proposed: 2 e-mail fixes in 1 files") || !strings.Contains(out, "1 e-mails have no safe fix") {
		t.Fatalf("fix: %s %v", out, err)
	}
	if now, _ := os.ReadFile(file); string(now) != fullDoc {
		t.Fatal("fix_emails changed the file before Accept")
	}
	want := strings.NewReplacer("Ann &lt;ann@example.com&gt;", "ann@example.com", "ann.lee@example,com", "ann.lee@example.com").Replace(fullDoc)
	if got := applyOnly(t, env, file); string(got) != want {
		t.Errorf("applied:\n%s", got)
	}
}
