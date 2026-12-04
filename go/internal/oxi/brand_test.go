package oxi

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// Industry test numbers only (hard rule 2).
func TestCardBrand(t *testing.T) {
	for number, want := range map[string]string{
		"4111111111111111":    "VA",
		"5555555555554444":    "MC",
		"2223000048400011":    "MC",
		"378282246310005":     "AX",
		"3530111333300000":    "JC",
		"30569309025904":      "DC",
		"6011111111111117":    "DS",
		"6200000000000005":    "CU",
		"4111 1111 1111 1111": "VA",
		"9999999999999995":    "",
		"XXXXXXXXXXXX1111":    "",
		"1111":                "",
	} {
		if got := CardBrand(number); got != want {
			t.Errorf("CardBrand(%s) = %q, want %q", number, got, want)
		}
	}
}

func TestBrandOfCode(t *testing.T) {
	for code, want := range map[string]string{
		"VA": "VA", " mc ": "MC", "EC": "MC", "UP": "CU", "AX": "AX",
		"VAW": "", "PLVA": "", "JB": "", "": "",
	} {
		if got := BrandOfCode(code); got != want {
			t.Errorf("BrandOfCode(%q) = %q, want %q", code, got, want)
		}
	}
}

// TestVaultBrand: the brand of a full number comes from its digits, whatever the V5 type
// (VAW); a masked value has none.
func TestVaultBrand(t *testing.T) {
	p := filepath.Join(t.TempDir(), "r.xml")
	os.WriteFile(p, []byte(`<Reservation xmlns="reservation.fidelio.5.0"><reservationID>7</reservationID>`+
		`<CreditCard><creditCardCode>VAW</creditCardCode><creditCardNumber>4111111111111111</creditCardNumber></CreditCard>`+
		`<CreditCard><creditCardCode>MCW</creditCardCode><creditCardNumber>XXXXXXXXXXXX0408</creditCardNumber></CreditCard></Reservation>`), 0o644)
	v, _, _, _ := ReadCardNumbers(context.Background(), []string{p})
	if got := v.Brand("7", "1111"); got != "VA" {
		t.Errorf("full number brand %q", got)
	}
	if got := v.Brand("7", "0408"); got != "" {
		t.Errorf("masked value brand %q", got)
	}
	if got := (*CardVault)(nil).Brand("7", "1111"); got != "" {
		t.Errorf("nil vault brand %q", got)
	}
}
