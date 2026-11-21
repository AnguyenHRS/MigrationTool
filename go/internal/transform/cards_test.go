package transform

import "testing"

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
