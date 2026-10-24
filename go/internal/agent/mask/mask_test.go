package mask

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestXMLSamples: on every OXI sample, no personal element keeps its text, while codes and IDs
// stay as they were.
func TestXMLSamples(t *testing.T) {
	files, _ := filepath.Glob("../../../../testdata/samples/*/*.xml")
	if len(files) < 10 {
		t.Fatalf("only %d samples", len(files))
	}
	isPersonal := map[string]bool{}
	for _, n := range personal {
		isPersonal[n] = true
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		out := XML(string(raw))
		d := xml.NewDecoder(strings.NewReader(out))
		var stack []string
		for {
			tok, err := d.Token()
			if err != nil {
				break
			}
			switch v := tok.(type) {
			case xml.StartElement:
				stack = append(stack, v.Name.Local)
			case xml.EndElement:
				stack = stack[:len(stack)-1]
			case xml.CharData:
				if len(stack) > 0 && isPersonal[stack[len(stack)-1]] {
					if s := strings.TrimSpace(string(v)); s != "" && s != Masked {
						t.Fatalf("%s: <%s> kept %q", filepath.Base(f), stack[len(stack)-1], s)
					}
				}
			}
		}
		for _, keep := range []string{"<reservationID>", "<mfResortProfileID>", "<roomInventoryCode>"} {
			if strings.Contains(string(raw), keep) && !strings.Contains(out, keep) {
				t.Errorf("%s: %s lost", filepath.Base(f), keep)
			}
		}
	}
}

// TestCards: a card number in any element or attribute keeps its last four digits; a long
// number that is not a card (an ID) stays.
func TestCards(t *testing.T) {
	in := `<CreditCard><creditCardNumber>4111 1111 1111 1111</creditCardNumber><x ref="5500-0000-0000-0004"/><reservationID>1234567890123</reservationID></CreditCard>`
	out := XML(in)
	if strings.Contains(out, "4111 1111") || strings.Contains(out, "5500-0000") || !strings.Contains(out, "****1111") || !strings.Contains(out, "****0004") {
		t.Errorf("cards not masked: %s", out)
	}
	if !strings.Contains(out, "1234567890123") {
		t.Errorf("an ID that is not a card number was masked: %s", out)
	}
}

// TestText: e-mails and card numbers in free text are masked, IDs stay.
func TestText(t *testing.T) {
	out := Text(`profile 1652218: not an e-mail address: jane.doe@example.com; card 4111111111111111`)
	if strings.Contains(out, "jane.doe") || strings.Contains(out, "4111111111111111") || !strings.Contains(out, "1652218") {
		t.Errorf("%s", out)
	}
}
