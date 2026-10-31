package cli

import (
	"strings"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/orchestrator"
	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/transform"
)

// withCardNumbers reads the export's full card numbers when the setting postCardNumbers is
// on (decisions.md 2026-10-31) and lets the transformer send a card without a token as the
// {{card:...}} placeholder. The vault stays in memory; nil when the setting is off.
func withCardNumbers(opt *transform.ReservationOptions, files []string, s config.Settings) (*oxi.CardVault, error) {
	if !s.PostCardNumbers {
		return nil, nil
	}
	v, err := oxi.ReadCardNumbers(files)
	if err != nil {
		return nil, err
	}
	opt.HasCardNumber = v.Has
	if opt.HasToken == nil {
		// No token file: the card number comes next in the order, not the token placeholder.
		opt.HasToken = func(string, string) bool { return false }
	}
	return v, nil
}

// liveCardNumbers fills the {{card:...}} placeholders of a live post: on a production host the
// export's number, on UAT always the industry test number of the card type, so no real guest
// card reaches a test system.
func liveCardNumbers(v *oxi.CardVault, uat bool) orchestrator.TokenFunc {
	if v == nil {
		return nil
	}
	return func(rid, last4 string) (string, bool) {
		number, cardType, ok := v.Number(rid, last4)
		if !ok {
			return "", false
		}
		if uat {
			return testCardNumber(cardType)
		}
		return number, true
	}
}

// testCardNumber is the industry test number of a V5 card type (Visa, Mastercard and
// Eurocard, Amex, JCB, UnionPay, Diners, Discover); false for any other type.
func testCardNumber(v5Type string) (string, bool) {
	n, ok := map[string]string{
		"VA": "4111111111111111",
		"MC": "5555555555554444",
		"EC": "5555555555554444",
		"AX": "378282246310005",
		"JC": "3530111333300000",
		"UP": "6200000000000005",
		"DC": "30569309025904",
		"DS": "6011111111111117",
	}[strings.ToUpper(strings.TrimSpace(v5Type))]
	return n, ok
}
