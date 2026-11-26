package cli

import (
	"fmt"
	"io"
	"strings"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/orchestrator"
	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/transform"
)

// withCardNumbers reads the export's full card numbers when the setting postCardNumbers is
// on (decisions.md 2026-10-31) and lets the transformer send a card without a token as the
// {{card:...}} placeholder. The vault stays in memory; nil when the setting is off.
// A file whose numbers cannot be read does not stop the run: the full parse reports it as a
// file error, so it goes to Failed with nothing posted, and the other files go on.
func withCardNumbers(opt *transform.ReservationOptions, files []string, s config.Settings, stderr io.Writer) *oxi.CardVault {
	if !s.PostCardNumbers {
		return nil
	}
	v, skipped := oxi.ReadCardNumbers(files)
	for _, f := range skipped {
		fmt.Fprintf(stderr, "warning: card numbers of %s not read: the file cannot be read as XML (reported with the file's other problems)\n", f)
	}
	opt.HasCardNumber = v.Has
	opt.CardAsIs = v.AsIs
	opt.CardBrand = v.Brand
	if opt.HasToken == nil {
		// No token file: the card number comes next in the order, not the token placeholder.
		opt.HasToken = func(string, string) bool { return false }
	}
	return v
}

// liveCardNumbers fills the {{card:...}} placeholders of a live post: on a production host the
// export's number, on UAT always the industry test number of the card type, so no real guest
// card reaches a test system. A masked or partial value is no guest card: it goes as is on
// every host (decisions.md 2026-11-21). brands is the setting cardBrands (phase 39a): the
// brand of a hotel's own V5 type, used on UAT when the number has no known brand.
func liveCardNumbers(v *oxi.CardVault, uat bool, brands map[string]string) orchestrator.TokenFunc {
	if v == nil {
		return nil
	}
	return func(rid, last4 string) (string, bool) {
		number, cardType, asIs, ok := v.Number(rid, last4)
		if !ok {
			return "", false
		}
		if uat && !asIs {
			// The brand of the number first, as cardType (decisions.md 2026-11-25): a hotel's
			// own V5 type (VAW, MCW) has a test number too.
			brand := oxi.CardBrand(number)
			if brand == "" {
				brand = oxi.BrandOf(cardType, brands)
			}
			return testCardNumber(brand)
		}
		return number, true
	}
}

// testCardNumber is the industry test number of a card brand or V5 card type (Visa,
// Mastercard and Eurocard, Amex, JCB, UnionPay, Diners, Discover); false for any other type.
func testCardNumber(v5Type string) (string, bool) {
	n, ok := map[string]string{
		"VA": "4111111111111111",
		"MC": "5555555555554444",
		"EC": "5555555555554444",
		"AX": "378282246310005",
		"JC": "3530111333300000",
		"UP": "6200000000000005",
		"CU": "6200000000000005",
		"DC": "30569309025904",
		"DS": "6011111111111117",
	}[strings.ToUpper(strings.TrimSpace(v5Type))]
	return n, ok
}
