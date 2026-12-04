package oxi

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// Industry test numbers only (hard rule 2).
const (
	testVisa = "4111111111111111"
	testMC   = "5555555555554444"
)

func writeCardFile(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "r.xml")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

const cardXML = `<?xml version="1.0"?>
<Reservation xmlns="reservation.fidelio.5.0">
  <reservationID>100</reservationID>
  <ResGuests><ResGuest><reservationID>101</reservationID></ResGuest></ResGuests>
  <ResCreditCards>
    <ResCreditCard><CreditCard><creditCardCode>VA</creditCardCode><creditCardNumber>` + testVisa + `</creditCardNumber></CreditCard></ResCreditCard>
    <ResCreditCard><CreditCard><creditCardCode>MC</creditCardCode><creditCardNumber>XXXXXXXXXXXX4444</creditCardNumber></CreditCard></ResCreditCard>
    <ResCreditCard><CreditCard><creditCardCode>AX</creditCardCode><creditCardNumber>4111111111111112</creditCardNumber></CreditCard></ResCreditCard>
    <ResCreditCard><CreditCard><creditCardCode>MCW</creditCardCode><creditCardNumber>0408</creditCardNumber></CreditCard></ResCreditCard>
    <ResCreditCard><CreditCard><creditCardCode>VAW</creditCardCode><creditCardNumber>XXXXXXXXXXXX1111</creditCardNumber></CreditCard></ResCreditCard>
    <ResCreditCard><CreditCard><creditCardCode>JC</creditCardCode><creditCardNumber>XXXX</creditCardNumber></CreditCard></ResCreditCard>
  </ResCreditCards>
</Reservation>`

// TestReadCardNumbers: full, Luhn-valid numbers are kept, under every reservation ID of the
// file; any other value ending in 4 digits (masked, last 4 only, or failing Luhn) is kept as
// is (decisions.md 2026-11-21), and a full number wins over a masked one with the same last 4.
// A value without 4 trailing digits is left out; only full numbers are secrets.
func TestReadCardNumbers(t *testing.T) {
	v, skipped, _, _ := ReadCardNumbers(context.Background(), []string{writeCardFile(t, cardXML)})
	if len(skipped) != 0 {
		t.Fatal(skipped)
	}
	for _, rid := range []string{"100", "101"} {
		n, typ, asIs, ok := v.Number(rid, "1111")
		if !ok || n != testVisa || typ != "VA" || asIs || v.AsIs(rid, "1111") {
			t.Errorf("%s: %v %q as is %v", rid, ok, typ, asIs)
		}
	}
	for last4, want := range map[string]string{"4444": "XXXXXXXXXXXX4444", "1112": "4111111111111112", "0408": "0408"} {
		n, _, asIs, ok := v.Number("100", last4)
		if !ok || !asIs || n != want || !v.AsIs("101", last4) {
			t.Errorf("%s: ok %v as is %v value %q", last4, ok, asIs, n)
		}
	}
	if v.Has("999", "1111") || v.Len() != 8 {
		t.Errorf("unknown card kept or value without 4 digits kept: %d entries", v.Len())
	}
	s := v.Secrets()
	sort.Strings(s)
	if len(s) != 2 || s[0] != testVisa || s[1] != "4111111111111112" {
		t.Errorf("secrets: %d", len(s))
	}
	var nilVault *CardVault
	if nilVault.Has("100", "1111") || nilVault.AsIs("100", "1111") || nilVault.Len() != 0 {
		t.Error("nil vault")
	}
}

// TestReadCardNumbersWindows1252: a file that declares UTF-8 but holds Windows-1252 bytes
// (0xAB «, 0xA0, 0xFC ü, as in HRSSG profiles) is read like the parser reads it; a file
// that is not XML is skipped, adds no card and does not stop the other files.
func TestReadCardNumbersWindows1252(t *testing.T) {
	body := strings.Replace(cardXML, "<ResGuests>",
		"<address2>«11 2 Müller</address2><ResGuests>", 1)
	broken := writeCardFile(t, "<Reservation><reservationID>200</reservationID><CreditCard><creditCardNumber>"+testMC)
	good := writeCardFile(t, body)
	v, skipped, _, _ := ReadCardNumbers(context.Background(), []string{broken, good})
	if n, _, _, ok := v.Number("100", "1111"); !ok || n != testVisa {
		t.Error("card of a Windows-1252 file not read")
	}
	if len(skipped) != 1 || skipped[0] != broken || v.Has("200", "4444") {
		t.Errorf("skipped %v; card of the broken file kept: %v", skipped, v.Has("200", "4444"))
	}
}

// TestCardVaultRedacted: the vault never shows a number when printed or marshalled.
func TestCardVaultRedacted(t *testing.T) {
	v, _, _, _ := ReadCardNumbers(context.Background(), []string{writeCardFile(t, cardXML)})
	j, _ := json.Marshal(struct{ V *CardVault }{v})
	for _, out := range []string{fmt.Sprint(v), fmt.Sprintf("%v %+v %s %#v", v, v, v, v), string(j)} {
		if strings.Contains(out, "1111") || !strings.Contains(out, "[redacted]") {
			t.Errorf("vault printed as %q", out)
		}
	}
}

// TestParseStillMasks: reading the numbers into the vault does not unmask the parsed file.
func TestParseStillMasks(t *testing.T) {
	p := writeCardFile(t, strings.Replace(mustReadSample(t), "XXXXXXXXXXXX1799", testMC, 1))
	f, err := ParseFile(p)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(f)
	if strings.Contains(string(b), testMC) {
		t.Error("parsed reservation holds the full number")
	}
	v, _, _, _ := ReadCardNumbers(context.Background(), []string{p})
	if !v.Has("29525401", "4444") {
		t.Error("vault misses the card of the sample")
	}
}

func mustReadSample(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "samples", "reservation", "29525401.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "XXXXXXXXXXXX1799") {
		t.Fatal("sample card changed")
	}
	return string(b)
}
