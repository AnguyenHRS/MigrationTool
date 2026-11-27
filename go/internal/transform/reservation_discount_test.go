package transform

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/oxi"
)

// discountOptions: the golden options with sendDiscounts as given, the cloud discount reasons
// HS, GHA and HOUSE, and DiscountReasonCodesMapping HOUSE <- HU, NOPE <- NP (NOPE is no cloud
// reason).
func discountOptions(t *testing.T, send bool) ReservationOptions {
	t.Helper()
	opt := goldenReservationOptions(t)
	dir := t.TempDir()
	if err := opt.Resolver.Catalogue.Write(dir); err != nil {
		t.Fatal(err)
	}
	// lists the golden catalogue does not hold are written without a source: leave them out,
	// as a snapshot taken before they existed
	written, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	for _, path := range written {
		var l struct {
			Source string `json:"source"`
		}
		readJSON(t, path, &l)
		if l.Source == "" {
			os.Remove(path)
		}
	}
	reasons := `{"items":[{"code":"HS","description":""},{"code":"GHA","description":""},{"code":"HOUSE","description":""}],"list":"discountReasons","source":"cloud"}`
	if err := os.WriteFile(filepath.Join(dir, catalogue.ListDiscountReasons+".json"), []byte(reasons), 0o644); err != nil {
		t.Fatal(err)
	}
	cat, err := catalogue.Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	opt.Resolver.Catalogue = cat
	p := withFile(t, ProfileOptions{Resolver: opt.Resolver}, mapping.DiscountReasonFile, "", `{"HOUSE": ["HU"], "NOPE": ["NP"]}`)
	opt.Resolver, opt.SendDiscounts = p.Resolver, send
	return opt
}

func discounted(typ, value, reason string) func(*oxi.Rate) {
	return func(r *oxi.Rate) { r.Discount = &oxi.Discount{Type: typ, ValueNum: value, Reason: reason} }
}

// TestDiscountSend (phase 43b): with sendDiscounts on, PERCENT goes as percent (before 43b as an
// amount: 20 % sent as 20 off), AMOUNT as amount with the rate's currency, a zero discount as
// amount 0; the reason is mapped (rate period's, else the room stay's); unmapped, not a cloud
// reason, a percent over 100 or an unknown type are errors, never an empty reason.
func TestDiscountSend(t *testing.T) {
	opt := discountOptions(t, true)
	cases := []struct {
		name       string
		set        func(*oxi.Rate)
		stayReason string
		want, err  string // want: the discount's JSON; err: a field of an error
		warn       string
	}{
		{"percent", discounted("PERCENT", "20", "HS"), "", `{"discountReason":"HS","percent":20}`, "", ""},
		{"amount", discounted("AMOUNT", "500", "GHA"), "", `{"amount":500.0,"currencyCode":"MYR","discountReason":"GHA"}`, "", ""},
		{"zero amount", discounted("AMOUNT", "0", "HS"), "", `{"amount":0.0}`, "", ""},
		{"empty discount", discounted("", "", ""), "", `{"amount":0.0}`, "", ""},
		{"no discount", nil, "", `{"amount":0.0}`, "", ""},
		{"reason mapped", discounted("PERCENT", "10", "HU"), "", `{"discountReason":"HOUSE","percent":10}`, "", ""},
		{"reason from the room stay", discounted("PERCENT", "15", ""), "GHA", `{"discountReason":"GHA","percent":15}`, "", ""},
		{"rate reason before the room stay's", discounted("PERCENT", "15", "HS"), "GHA", `{"discountReason":"HS","percent":15}`, "", ""},
		{"no reason", discounted("PERCENT", "15", ""), "", `{"percent":15}`, "", "discount without a reason"},
		{"reason unmapped", discounted("PERCENT", "20", "XX"), "", `{"percent":20}`, "Rate/Discount/mfdiscountReason", ""},
		{"room stay reason unmapped", discounted("PERCENT", "20", ""), "XX", `{"percent":20}`, "RoomStay/mfdiscountReason", ""},
		{"mapped to no cloud reason", discounted("PERCENT", "20", "NP"), "", `{"percent":20}`, "Rate/Discount/mfdiscountReason", ""},
		{"percent over 100", discounted("PERCENT", "120", "HS"), "", `{"amount":0.0}`, "Discount/valueNum", ""},
		{"unknown type", discounted("FREE", "20", "HS"), "", `{"amount":0.0}`, "Discount/@type", ""},
		{"not a number", discounted("PERCENT", "x", "HS"), "", `{"amount":0.0}`, "Discount/valueNum", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			x := segStay(segRate("2026-06-30", "9680", tc.set))
			x.RoomStays[0].DiscountReason = tc.stayReason
			b, ps := Reservation(x, opt)
			if HasErrors(ps) != (tc.err != "") || (tc.err != "" && !errorIn(ps, tc.err)) {
				t.Fatalf("errors: want %q, got %+v", tc.err, ps)
			}
			if tc.warn != "" && !hasText(ps, SeverityWarning, tc.warn) {
				t.Errorf("warning %q missing: %+v", tc.warn, ps)
			}
			if b == nil {
				return
			}
			rr := resItem(t, b).RoomStay.RoomRates
			raw, _ := json.Marshal(rr[0].Rates.Rate[0].Discount)
			if string(raw) != tc.want {
				t.Errorf("discount %s, want %s", raw, tc.want)
			}
			if rr[0].Rates.Rate[0].Base.AmountBeforeTax != 9680 {
				t.Errorf("amount changed: %+v", rr[0].Rates.Rate[0].Base)
			}
		})
	}
}

// TestDiscountOff (phase 43b, default): the V5 amount goes as it is with a zero discount; one
// warning per stay names the V5 discounts; the reason is not resolved (an unmapped one is no
// error) and a reason change does not split the entry.
func TestDiscountOff(t *testing.T) {
	opt := discountOptions(t, false)
	x := segStay(segRate("2026-06-30", "9680", discounted("PERCENT", "20", "XX")), segRate("2026-07-01", "9680", discounted("PERCENT", "20", "HS")),
		segRate("2026-07-02", "9680", discounted("AMOUNT", "500", "")))
	x.RoomStays[0].DiscountReason = "HS"
	b, ps := Reservation(x, opt)
	if HasErrors(ps) {
		t.Fatalf("%+v", ps)
	}
	n := 0
	for _, p := range ps {
		if strings.Contains(p.Problem, "sendDiscounts off") {
			n++
			if p.Severity != SeverityWarning || p.Code != "20 % (reason HS), 20 % (reason XX), 500 MYR (reason HS)" {
				t.Errorf("warning %+v", p)
			}
		}
	}
	if n != 1 {
		t.Errorf("%d discount warnings, want 1: %+v", n, ps)
	}
	rr := resItem(t, b).RoomStay.RoomRates
	if len(rr) != 1 || len(rr[0].Rates.Rate) != 3 {
		t.Fatalf("entries %+v", rr)
	}
	for _, r := range rr[0].Rates.Rate {
		if raw, _ := json.Marshal(r.Discount); string(raw) != `{"amount":0.0}` || r.Base.AmountBeforeTax != 9680 {
			t.Errorf("rate %+v discount %s", r, raw)
		}
	}
	// no discount at all: no warning
	_, ps = Reservation(segStay(segRate("2026-06-30", "100", discounted("AMOUNT", "0", "HS"))), opt)
	if hasText(ps, SeverityWarning, "sendDiscounts") {
		t.Errorf("warning without a discount: %+v", ps)
	}
}

// TestDiscountReasonSplits (phase 43b): while discounts are sent, a reason change during the stay
// starts a new roomRates entry; the same reason with another percent stays one entry.
func TestDiscountReasonSplits(t *testing.T) {
	opt := discountOptions(t, true)
	oapr, ota := resolvedCodes(t, opt, "OAPR", "OTA")
	x := segStay(segRate("2026-06-30", "100", discounted("PERCENT", "20", "HS")), segRate("2026-07-01", "100", discounted("PERCENT", "10", "HS")),
		segRate("2026-07-02", "100", discounted("PERCENT", "10", "GHA")))
	b, ps := Reservation(x, opt)
	if HasErrors(ps) {
		t.Fatalf("%+v", ps)
	}
	checkEntries(t, "reason change", resItem(t, b).RoomStay.RoomRates,
		[]wantEntry{{"2026-06-30", "2026-07-01", 2, oapr, ota, 2}, {"2026-07-02", "2026-07-02", 1, oapr, ota, 2}})
}

func hasText(ps []Problem, severity, text string) bool {
	for _, p := range ps {
		if p.Severity == severity && strings.Contains(p.Problem, text) {
			return true
		}
	}
	return false
}

// errorIn reports an error whose field contains sub.
func errorIn(ps []Problem, sub string) bool {
	for _, p := range ps {
		if p.Severity == SeverityError && strings.Contains(p.Field, sub) {
			return true
		}
	}
	return false
}
