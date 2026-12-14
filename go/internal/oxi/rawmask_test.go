package oxi

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// Every sample masked raw and then parsed gives exactly what the parser gives on the original:
// the raw masker hides nothing the parser keeps and keeps nothing the parser hides.
func TestMaskXMLParsesLikeOriginal(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(samplesDir, "*", "*.xml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no samples: %v", err)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		want, err := ParseBytes(raw)
		if err != nil {
			continue // samples the parser refuses on purpose are tested elsewhere
		}
		got, err := ParseBytes(MaskXML(raw))
		if err != nil {
			t.Errorf("%s: masked copy no longer parses: %v", f, err)
			continue
		}
		if !reflect.DeepEqual(want, got) {
			t.Errorf("%s: masked copy parses differently", f)
		}
	}
}

// Industry test numbers only (hard rule 2).
func TestMaskXMLHidesCards(t *testing.T) {
	doc := `<?xml version="1.0" encoding="UTF-8"?><?Label HRSSG|RESERVATION|4111111111111111|SUCCESS?>` +
		`<Reservation xmlns="reservation.fidelio.5.0" note="card 5555 5555 5555 4444">` +
		`<reservationID>4012888888881881</reservationID>` +
		`<ResCreditCards><ResCreditCard><creditCardNumber> 4111-1111-1111-1111 </creditCardNumber></ResCreditCard></ResCreditCards>` +
		`<ResComments><ResComment><comment>pay with 378282246310005 please</comment></ResComment></ResComments>` +
		`<x><![CDATA[6011111111111117]]></x>` +
		`</Reservation>`
	got := string(MaskXML([]byte(doc)))
	for _, pan := range []string{"4111-1111-1111-1111", "5555 5555 5555 4444", "378282246310005", "6011111111111117"} {
		if strings.Contains(got, pan) {
			t.Errorf("card %s left in clear: %s", pan, got)
		}
	}
	for _, keep := range []string{
		"<reservationID>4012888888881881</reservationID>", // an ID, kept as the parser keeps it
		"<creditCardNumber> XXXXXXXXXXXX1111 </creditCardNumber>",
		"XXXXXXXXXXX0005", "XXXXXXXXXXXX1117", "XXXX XXXX XXXX 4444",
		"<?Label HRSSG|RESERVATION|4111111111111111|SUCCESS?>",
	} {
		if !strings.Contains(got, keep) {
			t.Errorf("want %q in %s", keep, got)
		}
	}
	if regexp.MustCompile(`creditCardNumber>[^<]*\d{5}`).MatchString(got) {
		t.Errorf("card element keeps more than 4 digits: %s", got)
	}
}

func TestMaskTagNames(t *testing.T) {
	cards, ids := maskTagNames()
	if !cards["creditCardNumber"] {
		t.Error("creditCardNumber must be a card element")
	}
	if !ids["reservationID"] {
		t.Error("reservationID must be an ID element")
	}
}
