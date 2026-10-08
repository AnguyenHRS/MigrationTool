package tokens

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/oxi"
)

// Fake provider tokens, built in code (the real token file is gitignored and never committed).
const (
	tokA = "tok_8f3a1c9e2b7d"
	tokB = "tok_51d0e6a4c3f2"
)

func TestReadAndLookup(t *testing.T) {
	csv := "reservationId,last4,expiry,token\n" +
		"28486651,1111,2027-12," + tokA + "\n" +
		"\n" + // blank lines are skipped
		"28486651,4444,2028-01," + tokB + "\n"
	f, err := Read(strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	if f.Len() != 2 {
		t.Errorf("Len = %d", f.Len())
	}
	tests := []struct {
		resv, last4, want string
		ok                bool
	}{
		{"28486651", "1111", tokA, true},
		{"28486651", "4444", tokB, true},
		{"28486651", "9999", "", false}, // other card
		{"28486652", "1111", "", false}, // other reservation
	}
	for _, tt := range tests {
		e, ok := f.Lookup(tt.resv, tt.last4)
		if ok != tt.ok || e.Token.Reveal() != tt.want {
			t.Errorf("Lookup(%s, %s) = %v, %v", tt.resv, tt.last4, ok, e.Token.Reveal())
		}
	}
	if e, _ := f.Lookup("28486651", "1111"); e.Expiry != "2027-12" {
		t.Errorf("expiry = %q", e.Expiry)
	}
}

func TestColumnsInAnyOrder(t *testing.T) {
	csv := "\xef\xbb\xbftoken, expiry ,reservationId,last4\r\n" + tokA + ",2027-12,1,1111\r\n"
	f, err := Read(strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	if e, ok := f.Lookup("1", "1111"); !ok || e.Token.Reveal() != tokA {
		t.Errorf("lookup failed: %v", ok)
	}
}

func TestReadErrors(t *testing.T) {
	const header = "reservationId,last4,expiry,token\n"
	tests := []struct{ name, csv, wantErr string }{
		{"empty", "", "empty file"},
		{"missing column", "reservationId,last4,token\n", `column "expiry" missing`},
		{"extra column", "reservationId,last4,expiry,token,cvv\n", "unexpected columns"},
		{"duplicate column", "reservationId,last4,expiry,token,token\n", "twice"},
		{"short row", header + "1,1111,2027-12\n", "line 2: 3 fields"},
		{"empty reservation", header + ",1111,2027-12," + tokA + "\n", "line 2: reservationId is empty"},
		{"last4 letters", header + "1,11a1,2027-12," + tokA + "\n", "line 2: last4 must be 4 digits"},
		{"last4 too long", header + "1,11111,2027-12," + tokA + "\n", "last4 must be 4 digits"},
		{"expiry format", header + "1,1111,12/27," + tokA + "\n", "line 2: expiry must be YYYY-MM"},
		{"expiry month", header + "1,1111,2027-13," + tokA + "\n", "expiry must be YYYY-MM"},
		{"empty token", header + "1,1111,2027-12,\n", "token is empty"},
		{"pan as token", header + "1,1111,2027-12,4111111111111111\n", "token looks like a card number"},
		{"spaced pan as token", header + "1,1111,2027-12,4111 1111 1111 1111\n", "token looks like a card number"},
		{"duplicate card", header + "1,1111,2027-12," + tokA + "\n1,1111,2028-01," + tokB + "\n", "line 3: reservation 1 card ending 1111 already on line 2"},
		{"bad quoting", header + "1,1111,2027-12,\"tok\n", "line 2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Read(strings.NewReader(tt.csv))
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want %q", err, tt.wantErr)
			}
			for _, secret := range []string{tokA, tokB, "4111111111111111", "4111 1111"} {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("error leaks a token or card: %v", err)
				}
			}
		})
	}
}

func TestTokenIsRedacted(t *testing.T) {
	e := Entry{ReservationID: "1", Last4: "1111", Expiry: "2027-12", Token: tokA}
	j, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	outputs := []string{
		fmt.Sprintf("%v %+v %#v %s %q %x", e, e, e, e.Token, e.Token, e.Token),
		fmt.Sprint(e.Token), fmt.Sprintln(e), string(j),
	}
	for _, out := range outputs {
		if strings.Contains(out, tokA) || strings.Contains(out, fmt.Sprintf("%x", tokA)) {
			t.Errorf("token printed: %s", out)
		}
		if !strings.Contains(out, "[redacted]") {
			t.Errorf("no redaction marker: %s", out)
		}
	}
	if e.Token.Reveal() != tokA {
		t.Error("Reveal must return the token")
	}
}

// TestJoinWithParsedSamples: acceptance check "token file joins on reservationId + last4",
// end to end with the masked sample reservations. Every other card gets a token; the rest
// must miss.
func TestJoinWithParsedSamples(t *testing.T) {
	files, err := filepath.Glob("../../../testdata/samples/reservation/*.xml")
	if err != nil || len(files) == 0 {
		t.Fatalf("no samples: %v", err)
	}
	type card struct{ resv, last4 string }
	var cards []card
	for _, path := range files {
		f, err := oxi.ParseFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, rc := range f.Reservation.ResCreditCards {
			if rc.CreditCard != nil && rc.CreditCard.Last4() != "" {
				cards = append(cards, card{f.Reservation.ReservationID, rc.CreditCard.Last4()})
			}
		}
	}
	if len(cards) < 2 {
		t.Fatalf("only %d sample cards", len(cards))
	}

	var b strings.Builder
	b.WriteString("reservationId,last4,expiry,token\n")
	for i, c := range cards {
		if i%2 == 0 {
			fmt.Fprintf(&b, "%s,%s,2027-12,tok_%d\n", c.resv, c.last4, i)
		}
	}
	path := filepath.Join(t.TempDir(), "tokens.csv")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	tf, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range cards {
		e, ok := tf.Lookup(c.resv, c.last4)
		if want := i%2 == 0; ok != want {
			t.Errorf("card %d (reservation %s, ending %s): found = %v, want %v", i, c.resv, c.last4, ok, want)
		} else if ok && e.Token.Reveal() != fmt.Sprintf("tok_%d", i) {
			t.Errorf("card %d joined to the wrong token", i)
		}
	}
}

func TestLoadMissingFile(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "nope.csv")); err == nil {
		t.Error("want error")
	}
}
