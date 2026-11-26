package transform

import "testing"

// TestReservationCardBrand: decisions.md 2026-11-25. cardType is the card brand, never the
// hotel's payment method (PLVA: OPERAWS-GEN01242): the number's first digits, else the V5 card
// type or the payment method when it is a brand; none of them is an error (hard rule 1).
func TestReservationCardBrand(t *testing.T) {
	yes := func(string, string) bool { return true }
	no := func(string, string) bool { return false }
	visa := func(string, string) string { return "VA" }
	// The shared mapping sends V5 method DC as cloud CA: a method code that is no brand, as
	// PLVA is at PDXSIN.
	for _, tc := range []struct {
		name     string
		code     string // V5 creditCardCode
		v5Method string // V5 mfPaymentMethod
		method   string // its cloud payment method
		brand    func(string, string) string
		asIs     func(string, string) bool
		hotel    map[string]string // setting cardBrands (phase 39a)
		wantType string            // "": an error, no card
	}{
		{"brand from the number", "VAW", "DC", "CA", visa, no, nil, "VA"},
		{"V5 type is a brand", "MC", "DC", "CA", nil, yes, nil, "MC"},
		{"Eurocard", "EC", "DC", "CA", nil, yes, nil, "MC"},
		{"method is a brand", "VAW", "VA", "VA", nil, yes, nil, "VA"},
		{"no brand anywhere", "VAW", "DC", "CA", nil, yes, nil, ""},
		// Phase 39a: a masked value with the hotel's own type, brand from cardBrands.
		{"hotel type in cardBrands", "VAW", "DC", "CA", nil, yes, map[string]string{"VAW": "VA"}, "VA"},
		{"cardBrands key in lower case", "mcw", "DC", "CA", nil, yes, map[string]string{"MCW": "MC"}, "MC"},
		{"cardBrands key with spaces", "AXW", "DC", "CA", nil, yes, map[string]string{" axw ": "AX"}, "AX"},
		{"number wins over cardBrands", "VAW", "DC", "CA", func(string, string) string { return "MC" }, no, map[string]string{"VAW": "VA"}, "MC"},
		{"brand code not overridden", "MC", "DC", "CA", nil, yes, map[string]string{"MC": "VA"}, "MC"},
		{"hotel type not in cardBrands", "VAE", "DC", "CA", nil, yes, map[string]string{"VAW": "VA"}, ""},
		{"cardBrands before the method", "MCW", "VA", "VA", nil, yes, map[string]string{"MCW": "MC"}, "MC"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opt := goldenReservationOptions(t)
			opt.HasToken, opt.HasCardNumber, opt.CardAsIs, opt.CardBrand = no, yes, tc.asIs, tc.brand
			opt.CardBrands = tc.hotel
			opt.DefaultPaymentMethod = "CA"
			x := minimalReservation()
			x.ResCreditCards[0].CreditCard.Code = tc.code
			x.RoomStays[0].PaymentInstructions[0].PaymentMethod = tc.v5Method
			b, ps := Reservation(x, opt)
			if tc.wantType == "" {
				if !HasErrors(ps) || !hasProblemText(ps, "card brand unknown") || !hasProblemText(ps, "cardBrands") {
					t.Fatalf("want a card brand error: %+v", ps)
				}
				return
			}
			if HasErrors(ps) {
				t.Fatalf("errors: %+v", ps)
			}
			pm := resItem(t, b).ReservationPaymentMethods[0]
			if pm.PaymentMethod != tc.method || pm.PaymentCard == nil || pm.PaymentCard.CardType != tc.wantType {
				t.Errorf("method %q card %+v, want cardType %q", pm.PaymentMethod, pm.PaymentCard, tc.wantType)
			}
		})
	}
}

// TestReservationCardOrder: decisions.md 2026-10-31. A card goes as its token, else as the
// export's card number (placeholder only, in the hotel's working shape), else it is left out
// and defaultPaymentMethod takes the place of the card method (OPERA Cloud refuses to check a
// guest in on a card method without a card).
func TestReservationCardOrder(t *testing.T) {
	yes := func(string, string) bool { return true }
	no := func(string, string) bool { return false }
	for _, tc := range []struct {
		name               string
		code               string // V5 creditCardCode
		hasToken, hasNum   func(string, string) bool
		asIs               func(string, string) bool
		defaultPM          string
		wantMethod         string
		wantNumber, wantOr string
		wantType, warning  string
	}{
		{"token", "MC", yes, yes, nil, "CA", "MC", "{{token:100:2087}}", "Token", "", ""},
		{"card number", "MC", no, yes, no, "CA", "MC", "{{card:100:2087}}", "Token", "MC", "card number from the export is sent"},
		// decisions.md 2026-11-21: a masked or partial value goes as is, same shape.
		{"masked value", "MC", no, yes, yes, "CA", "MC", "{{card:100:2087}}", "Token", "MC", "masked card value from the export is sent as is"},
		{"setting off", "MC", no, nil, nil, "CA", "CA", "", "", "", "defaultPaymentMethod CA is sent in place of MC"},
		{"no number", "MC", no, no, nil, "CA", "CA", "", "", "", "defaultPaymentMethod CA is sent in place of MC"},
		{"no default", "MC", no, no, nil, "", "MC", "", "", "", "set defaultPaymentMethod"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opt := goldenReservationOptions(t)
			opt.HasToken, opt.HasCardNumber, opt.DefaultPaymentMethod = tc.hasToken, tc.hasNum, tc.defaultPM
			opt.CardAsIs = tc.asIs
			x := minimalReservation()
			x.ResCreditCards[0].CreditCard.Code = tc.code
			b, ps := Reservation(x, opt)
			if HasErrors(ps) {
				t.Fatalf("errors: %+v", ps)
			}
			pm := resItem(t, b).ReservationPaymentMethods[0]
			if pm.PaymentMethod != tc.wantMethod {
				t.Errorf("method %q, want %q", pm.PaymentMethod, tc.wantMethod)
			}
			c := pm.PaymentCard
			switch {
			case tc.wantNumber == "" && c != nil:
				t.Errorf("card kept: %+v", c)
			case tc.wantNumber != "" && (c == nil || c.CardNumber != tc.wantNumber || c.CardOrToken != tc.wantOr || c.CardType != tc.wantType || c.ExpirationDate != "2026-08-31"):
				t.Errorf("card %+v", c)
			case tc.wantType != "" && (c.CardNumberMasked != "XXXXXXXXXXXX2087" || c.CardNumberLast4Digits != ""):
				t.Errorf("card-number card %+v", c)
			case tc.wantType == "" && c != nil && c.CardNumberLast4Digits != "2087":
				t.Errorf("card %+v", c)
			}
			if tc.warning != "" && !hasProblemText(ps, tc.warning) {
				t.Errorf("no warning %q: %+v", tc.warning, ps)
			}
		})
	}
}

// TestReservationOverwriteCardType (phase 39d): with the setting, every card sent from the export
// goes with that cardType, the brand lookup skipped (a known brand too, an unknown one no error),
// on every folio window, with a warning; without it, the brand as before.
func TestReservationOverwriteCardType(t *testing.T) {
	yes := func(string, string) bool { return true }
	no := func(string, string) bool { return false }
	for _, tc := range []struct {
		name, code, overwrite, want string
		brand                       func(string, string) string
	}{
		{"known brand overwritten", "MC", "ZZ", "ZZ", func(string, string) string { return "MC" }},
		{"unknown brand, no error", "VAW", "ZZ", "ZZ", nil},
		{"off: the brand", "MC", "", "MC", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opt := goldenReservationOptions(t)
			opt.HasToken, opt.HasCardNumber, opt.CardAsIs, opt.CardBrand = no, yes, yes, tc.brand
			opt.DefaultPaymentMethod = "CA"
			opt.OverwriteCardType = tc.overwrite
			x := minimalReservation()
			x.ResCreditCards[0].CreditCard.Code = tc.code
			x.RoomStays[0].PaymentInstructions[0].PaymentMethod = "DC"
			b, ps := Reservation(x, opt)
			if HasErrors(ps) {
				t.Fatalf("errors: %+v", ps)
			}
			pm := resItem(t, b).ReservationPaymentMethods[0]
			if pm.PaymentCard == nil || pm.PaymentCard.CardType != tc.want {
				t.Errorf("card %+v, want cardType %q", pm.PaymentCard, tc.want)
			}
			if got := hasProblemText(ps, "setting overwriteCardType"); got != (tc.overwrite != "") {
				t.Errorf("warning %v: %+v", got, ps)
			}
		})
	}
}
