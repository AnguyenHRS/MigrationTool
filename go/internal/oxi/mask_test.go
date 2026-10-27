package oxi

import (
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// Test PANs are built here, never stored under testdata/ (docs/decisions.md).
var testPANs = []string{
	"4111111111111111",                         // Visa
	"5555555555554444",                         // Mastercard
	"378282246310005",                          // Amex, 15 digits
	"6011111111111117",                         // Discover
	"3056930009020004",                         // Diners
	withCheckDigit("4000000000000000002"[:18]), // 19 digits
	withCheckDigit("400000000000"),             // 13 digits
}

// withCheckDigit appends the Luhn check digit to prefix.
func withCheckDigit(prefix string) string {
	for d := byte('0'); d <= '9'; d++ {
		if IsLuhnPAN(prefix + string(d)) {
			return prefix + string(d)
		}
	}
	panic("unreachable")
}

// TestPaymentWindowCardMasked (phase 17i, hard rule 2): the card of a V5 payment window is
// masked at load like every other card; no digit but the last 4 survives anywhere.
func TestPaymentWindowCardMasked(t *testing.T) {
	pan := testPANs[2] // Amex, as on the windows in the exports
	x := `<Reservation xmlns="reservation.fidelio.5.0"><reservationID>1</reservationID><ResGuests><ResGuest>` +
		`<PaymentWindows><PaymentWindow folio="2"><mfPaymentMethod>AX</mfPaymentMethod>` +
		`<CreditCard xmlns="profile.fidelio.5.0"><creditCardCode>AX</creditCardCode><creditCardNumber>` + pan + `</creditCardNumber>` +
		`<creditCardExpire>2030-07-31</creditCardExpire></CreditCard></PaymentWindow></PaymentWindows></ResGuest></ResGuests></Reservation>`
	r, err := ParseReservation(strings.NewReader(x))
	if err != nil {
		t.Fatal(err)
	}
	w := r.ResGuests[0].PaymentWindows
	if len(w) != 1 || w[0].Folio != "2" || w[0].PaymentMethod != "AX" || w[0].CreditCard == nil {
		t.Fatalf("window %+v", w)
	}
	if got := w[0].CreditCard.Number; got != "XXXXXXXXXXX0005" || w[0].CreditCard.Last4() != "0005" {
		t.Errorf("card number %q, want it masked to the last 4", got)
	}
	if dump := fmt.Sprintf("%+v", *r); strings.Contains(dump, pan) || strings.Contains(dump, pan[:6]) {
		t.Error("the full card number survived the parse")
	}
}

func TestTestPANsAreValid(t *testing.T) {
	for _, pan := range testPANs {
		if !IsLuhnPAN(pan) {
			t.Errorf("%s is not a Luhn-valid PAN", pan)
		}
	}
}

func TestMaskCard(t *testing.T) {
	tests := []struct{ in, want string }{
		{"4111111111111111", "XXXXXXXXXXXX1111"},
		{"4111 1111 1111 1111", "XXXXXXXXXXXX1111"},
		{"3782-822463-10005", "XXXXXXXXXXX0005"},
		{"XXXXXXXXXXXX1234", "XXXXXXXXXXXX1234"}, // already masked: unchanged
		{"", ""},
		{"12", "XX"},
		{"ABCDEFGH", "XXXXXXXX"},
	}
	for _, tt := range tests {
		if got := maskCard(tt.in); got != tt.want {
			t.Errorf("maskCard(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestMaskFreeText(t *testing.T) {
	tests := []struct{ in, want string }{
		{"pay with 4111111111111111 please", "pay with XXXXXXXXXXXX1111 please"},
		{"CC 4111 1111 1111 1111 exp 12/27", "CC XXXX XXXX XXXX 1111 exp 12/27"},
		{"amex 3782-822463-10005.", "amex XXXX-XXXXXX-X0005."},
		{"cc4111111111111111x", "ccXXXXXXXXXXXX1111x"},
		{"4111111111111111 5555555555554444", "XXXXXXXXXXXX1111 XXXXXXXXXXXX4444"},
		// Not cards: unchanged.
		{"stay 2024-01-05 to 2024-01-09", "stay 2024-01-05 to 2024-01-09"},
		{"member 12345678901234", "member 12345678901234"}, // fails Luhn
		{"tel +66 2 123 4567", "tel +66 2 123 4567"},
		{"4111111111111112", "4111111111111112"}, // fails Luhn
		{"", ""},
	}
	for _, tt := range tests {
		if got := maskFreeText(tt.in); got != tt.want {
			t.Errorf("maskFreeText(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// TestNoPANSurvivesParsing: acceptance check "no 13-19 digit card number survives parsing".
// Test PANs are injected into the card fields of a reservation (and its embedded profiles)
// and into free-text fields, then the file is parsed.
func TestNoPANSurvivesParsing(t *testing.T) {
	raw := pickSample(t, "reservation", "<creditCardNumber>", "<comment>", "<traceText>", "<udfValue>")
	doc := string(raw)
	n := 0
	next := func() string { pan := testPANs[n%len(testPANs)]; n++; return pan }

	// Every card number in the file, with and without separators.
	doc = regexp.MustCompile(`<creditCardNumber>[^<]*<`).ReplaceAllStringFunc(doc, func(string) string {
		pan := next()
		if n%2 == 0 {
			pan = pan[:4] + " " + pan[4:8] + "-" + pan[8:]
		}
		return "<creditCardNumber>" + pan + "<"
	})
	// Free text a user may type a card into.
	for _, tag := range []string{"comment", "traceText", "udfValue", "alertDescription", "requestComments", "address1", "name2"} {
		doc = regexp.MustCompile(`<`+tag+`>`).ReplaceAllStringFunc(doc, func(m string) string {
			return m + "card " + next() + " exp 12/27; "
		})
	}
	if n < 10 {
		t.Fatalf("only %d PANs injected; pick a richer sample", n)
	}

	r, err := ParseReservation(strings.NewReader(doc))
	if err != nil {
		t.Fatal(err)
	}
	assertNoPAN(t, r)

	// Card fields keep the last 4 digits, so the token file can still be joined.
	for _, rc := range r.ResCreditCards {
		if rc.CreditCard == nil || rc.CreditCard.Last4() == "" || !strings.HasPrefix(rc.CreditCard.Number, "XXXX") {
			t.Errorf("reservation card not masked to X...last4: %+v", rc.CreditCard)
		}
	}
	// And nothing leaks when the struct is written back out.
	out, err := xml.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, pan := range testPANs {
		if strings.Contains(string(out), pan) {
			t.Errorf("PAN ending %s in marshalled output", pan[len(pan)-4:])
		}
	}
}

func TestIdentifiersAreNotMasked(t *testing.T) {
	// A Luhn-valid membership number must survive: it is an identifier, not a card.
	doc := `<Profile xmlns="profile.fidelio.5.0"><Memberships><Membership><accountID>` + testPANs[0] +
		`</accountID></Membership></Memberships><PhoneNumbers><PhoneNumber><phoneNumber>` + testPANs[1] +
		`</phoneNumber></PhoneNumber></PhoneNumbers></Profile>`
	p, err := ParseProfile(strings.NewReader(doc))
	if err != nil {
		t.Fatal(err)
	}
	if p.Memberships[0].AccountID != testPANs[0] || p.PhoneNumbers[0].PhoneNumber != testPANs[1] {
		t.Errorf("identifiers changed: %q %q", p.Memberships[0].AccountID, p.PhoneNumbers[0].PhoneNumber)
	}

	// The real 14-digit membership number in the samples is kept as exported.
	raw, err := os.ReadFile(filepath.Join(samplesDir, "profile", "49463.xml"))
	if err != nil {
		t.Fatal(err)
	}
	want := regexp.MustCompile(`<accountID>(\d{13,19})</accountID>`).FindStringSubmatch(string(raw))
	if want == nil {
		t.Skip("sample no longer has a long membership number")
	}
	p, err = ParseProfile(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range p.Memberships {
		found = found || m.AccountID == want[1]
	}
	if !found {
		t.Error("long membership accountID was changed by parsing")
	}
}

// assertNoPAN walks every string reachable from v and fails on any test PAN (separators
// ignored) or, outside identifier fields, any Luhn-valid 13-19 digit run.
func assertNoPAN(t *testing.T, v any) {
	t.Helper()
	var walk func(reflect.Value, string, string)
	walk = func(v reflect.Value, path, tag string) {
		switch v.Kind() {
		case reflect.Pointer:
			if !v.IsNil() {
				walk(v.Elem(), path, tag)
			}
		case reflect.Struct:
			for i := range v.NumField() {
				f := v.Type().Field(i)
				if f.IsExported() {
					walk(v.Field(i), path+"."+f.Name, f.Tag.Get("mask"))
				}
			}
		case reflect.Slice:
			for i := range v.Len() {
				walk(v.Index(i), path, tag)
			}
		case reflect.String:
			s := v.String()
			compact := strings.NewReplacer(" ", "", "-", "").Replace(s)
			for _, pan := range testPANs {
				if strings.Contains(compact, pan) {
					t.Errorf("%s still holds the test PAN ending %s", path, pan[len(pan)-4:])
				}
			}
			if tag != "id" {
				for _, run := range regexp.MustCompile(`\d{13,19}`).FindAllString(compact, -1) {
					if IsLuhnPAN(run) {
						t.Errorf("%s holds a Luhn-valid %d-digit number", path, len(run))
					}
				}
			}
		}
	}
	walk(reflect.ValueOf(v), "", "")
}

// pickSample returns the first sample of a kind that contains all the given markers.
func pickSample(t *testing.T, kind string, markers ...string) []byte {
	t.Helper()
	for _, path := range sampleFiles(t, kind) {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		ok := true
		for _, m := range markers {
			ok = ok && strings.Contains(string(raw), m)
		}
		if ok {
			return raw
		}
	}
	t.Fatalf("no %s sample contains all of %v", kind, markers)
	return nil
}
