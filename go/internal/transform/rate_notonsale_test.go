package transform

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/oxi"
)

// Phase 61a (R-20, decisions.md 2026-12-22): OPERA Cloud leaves a rate that is not on sale on the
// business date out of its rate list, but takes a reservation on it.

// offSaleResolver is the test catalogue with two rates that are not on sale, ZZPROMO (ended) and
// ZZOPEN (no dates known), and a RatePlanMapping of its own.
func offSaleResolver(t *testing.T, res Resolver, defaultValue, collection string) Resolver {
	t.Helper()
	cat, err := catalogue.Read(filepath.Join(testdataDir, "catalogue"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := cat.Write(dir); err != nil {
		t.Fatal(err)
	}
	list := `{"items":[{"code":"ZZOPEN","description":""},{"code":"ZZPROMO","description":"Old promotion","sellEnd":"2025-03-31","sellStart":"2025-03-01"}],"list":"ratePlansNotOnSale","source":"cloud"}`
	if err := os.WriteFile(filepath.Join(dir, "ratePlansNotOnSale.json"), []byte(list), 0o644); err != nil {
		t.Fatal(err)
	}
	if cat, err = catalogue.Read(dir); err != nil {
		t.Fatal(err)
	}
	opt := withFile(t, ProfileOptions{Resolver: res}, "RatePlanMapping", defaultValue, collection)
	opt.Resolver.Catalogue = cat
	return opt.Resolver
}

const promoPeriod = "(sell period 2025-03-01 to 2025-03-31)"

func TestResolveReservationRate(t *testing.T) {
	base := goldenOptions(t).Resolver
	onSale := firstRate(t, base)
	collection := `{"` + onSale + `": ["V5SALE"], "ZZPROMO": ["V5PROMO"], "GONE": ["V5GONE"]}`
	for _, tt := range []struct {
		name, v5, def string
		code          string // "" = refused
		rule          mapping.Rule
		off           bool
		strictErr     error  // Resolve, for every other record; nil = accepted
		strictCode    string // when Resolve accepts it
	}{
		{name: "on sale, same code", v5: onSale, code: onSale, rule: mapping.RuleSameCode, strictCode: onSale},
		{name: "on sale, mapped", v5: "V5SALE", code: onSale, rule: mapping.RuleExplicit, strictCode: onSale},
		{name: "not on sale, same code", v5: "ZZPROMO", code: "ZZPROMO", rule: mapping.RuleSameCode, off: true, strictErr: mapping.ErrNotOnSale},
		{name: "not on sale, mapped", v5: "V5PROMO", code: "ZZPROMO", rule: mapping.RuleExplicit, off: true, strictErr: mapping.ErrNotOnSale},
		{name: "own rate before the default", v5: "ZZPROMO", def: onSale, code: "ZZPROMO", rule: mapping.RuleSameCode, off: true, strictCode: onSale},
		{name: "no such rate: the default", v5: "NOSUCH", def: onSale, code: onSale, rule: mapping.RuleDefault, strictCode: onSale},
		{name: "default not on sale", v5: "NOSUCH", def: "ZZPROMO", code: "ZZPROMO", rule: mapping.RuleDefault, off: true, strictErr: mapping.ErrNotOnSale},
		{name: "no such rate", v5: "NOSUCH", strictErr: mapping.ErrUnmapped},
		{name: "mapped to no such rate", v5: "V5GONE", strictErr: mapping.ErrUnmapped},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := offSaleResolver(t, base, tt.def, collection)
			r.UseDefault = tt.def != ""
			res, off, err := r.ResolveReservationRate(tt.v5)
			if res.Code != tt.code || res.Rule != tt.rule || (off != nil) != tt.off || (err == nil) != (tt.code != "") {
				t.Errorf("reservation: %+v off %v err %v", res, off, err)
			}
			if err != nil && (!errors.Is(err, mapping.ErrUnmapped) || errors.Is(err, mapping.ErrNotOnSale)) {
				t.Errorf("reservation error %v, want an unknown rate", err)
			}
			code, err := r.Code("RatePlanMapping", tt.v5)
			if code != tt.strictCode || !errors.Is(err, tt.strictErr) {
				t.Errorf("other records: %q, %v; want %q, %v", code, err, tt.strictCode, tt.strictErr)
			}
			if tt.strictErr == mapping.ErrNotOnSale && (!errors.Is(err, mapping.ErrUnmapped) || !strings.Contains(err.Error(), promoPeriod)) {
				t.Errorf("not on sale: %v", err)
			}
		})
	}
}

// firstRate is a rate of the test catalogue.
func firstRate(t *testing.T, r Resolver) string {
	t.Helper()
	items := r.Catalogue.Items("RatePlanMapping")
	if len(items) == 0 {
		t.Fatal("the test catalogue has no rate")
	}
	return items[0].Code
}

// The app sends the user to the Mapping step on this text (frontend checkModel.ts, mapProblem and
// cloudList). A rate not on sale is no mapping problem.
var mappingProblemText = regexp.MustCompile(`V5 code "[^"]*".*(no mapping|several cloud codes)|cloud code not in the cloud list|defaultValue not in the cloud list|mapping file`)

func TestReservationRateNotOnSale(t *testing.T) {
	opt := goldenReservationOptions(t)
	opt.Resolver = offSaleResolver(t, opt.Resolver, "", `{}`)
	x := minimalReservation()
	x.RoomStays[0].RatePlans[0].RatePlanCode = "ZZPROMO"
	b, ps := Reservation(x, opt)
	if len(ps) != 1 || ps[0].Severity != SeverityWarning || ps[0].Code != "ZZPROMO" || ps[0].Field != "RatePlan/ratePlanCode" ||
		ps[0].Problem != `rate "ZZPROMO": the rate exists in OPERA Cloud but is not on sale `+promoPeriod+`; the reservation is posted with it` {
		t.Fatalf("problems %+v", ps)
	}
	rr := resItem(t, b).RoomStay.RoomRates[0]
	if rr.RatePlanCode != "ZZPROMO" || !rr.FixedRate || rr.Rates.Rate[0].Base.AmountBeforeTax != 382.5 {
		t.Errorf("room rate %+v", rr)
	}

	// two rate plans on the same rate, one per night: two room rates, one warning
	two := x.RoomStays[0].RatePlans[0]
	first := two
	first.TimeSpan = &oxi.TimeSpan{StartTime: "2026-06-30T00:00:00.000", NumberOfTimeUnits: "1"}
	first.Rates = []oxi.Rate{two.Rates[0]}
	first.Rates[0].TimeSpan = first.TimeSpan
	two.TimeSpan = &oxi.TimeSpan{StartTime: "2026-07-01T00:00:00.000", NumberOfTimeUnits: "1"}
	two.Rates = []oxi.Rate{two.Rates[0]}
	two.Rates[0].TimeSpan = two.TimeSpan
	x.RoomStays[0].RatePlans = []oxi.RatePlan{first, two}
	b, ps = Reservation(x, opt)
	if HasErrors(ps) || countProblem(ps, "is not on sale") != 1 || len(resItem(t, b).RoomStay.RoomRates) != 2 {
		t.Errorf("two rate plans: %+v", ps)
	}

	// no dates known: no brackets
	x = minimalReservation()
	x.RoomStays[0].RatePlans[0].RatePlanCode = "ZZOPEN"
	if _, ps := Reservation(x, opt); HasErrors(ps) || !dayUseProblem(ps, SeverityWarning, "is not on sale; the reservation") {
		t.Errorf("no sell dates: %+v", ps)
	}
	// a rate that does not exist stays an error, and nothing is sent for it
	x.RoomStays[0].RatePlans[0].RatePlanCode = "NOSUCH"
	if _, ps := Reservation(x, opt); !dayUseProblem(ps, SeverityError, "no mapping and not in the cloud catalogue") {
		t.Errorf("unknown rate: %+v", ps)
	}
}

func countProblem(ps []Problem, sub string) int {
	n := 0
	for _, p := range ps {
		if strings.Contains(p.Problem, sub) {
			n++
		}
	}
	return n
}

// TestOtherRecordsRateNotOnSale: blocks, stays, closings, base rates and negotiated rates do not
// take the rate (not proven on UAT), and the message says why.
func TestOtherRecordsRateNotOnSale(t *testing.T) {
	check := func(name, severity string, ps []Problem) {
		t.Helper()
		found := false
		for _, p := range ps {
			if strings.Contains(p.Problem, "is not on sale "+promoPeriod) {
				found = found || p.Severity == severity
				if mappingProblemText.MatchString(p.Problem) {
					t.Errorf("%s: reads as a mapping problem: %s", name, p.Problem)
				}
			}
		}
		if !found {
			t.Errorf("%s: no %s about the rate: %+v", name, severity, ps)
		}
	}

	bopt := dayUseBlockOptions(t)
	bopt.Resolver = offSaleResolver(t, bopt.Resolver, "", `{}`)
	block := *dayUseBlock(t, "block-nights.xml")
	block.RateCodes = nil
	block.RatePlanCodes = "ZZPROMO"
	_, ps := Block(&block, bopt)
	check("block", SeverityError, ps)

	stay := minimalStay()
	stay.RateCode = "ZZPROMO"
	_, ps = Stay(stay, StayOptions{Resolver: offSaleResolver(t, stayResolver(t), "", `{"BAR": ["CR5AB"]}`), HotelID: "AJM"})
	check("stay", SeverityError, ps)

	ropt := restrictionOptions(t)
	ropt.Resolver = offSaleResolver(t, ropt.Resolver, "", `{}`)
	res, ps := Restrictions([]oxi.RavrFile{ravr(1, "CLOSED", "2027-01-01", 1, "", "ZZPROMO")}, ropt)
	check("closing", SeverityError, ps)
	if len(res.Restrictions) > 0 {
		t.Errorf("closing posted without its rate: %+v", res.Restrictions)
	}

	b := &builder{res: ropt.Resolver}
	if c := b.rateBase(&oxi.RateHeader{AdvBaseRateCode: "ZZPROMO"}, RateOptions{Resolver: ropt.Resolver}); c != "" {
		t.Errorf("base rate %q", c)
	}
	check("base rate", SeverityError, b.ps)

	popt := goldenOptions(t)
	popt.Resolver = ropt.Resolver
	p := guest()
	p.NegotiatedRates = []oxi.NegotiatedRate{{Resort: "OGP", RateCode: "ZZPROMO", BeginDate: "2025-01-01", EndDate: "2027-12-31"}}
	links, ps := NegotiatedRates(p, popt, nil)
	check("negotiated rate", SeverityWarning, ps)
	if len(links) != 0 {
		t.Errorf("negotiated rate linked: %+v", links)
	}
}

// TestReservationRateOldSnapshot: a saved list from before phase 61a behaves as before.
func TestReservationRateOldSnapshot(t *testing.T) {
	opt := goldenReservationOptions(t)
	x := minimalReservation()
	x.RoomStays[0].RatePlans[0].RatePlanCode = "ZZPROMO"
	if _, ps := Reservation(x, opt); !dayUseProblem(ps, SeverityError, "no mapping and not in the cloud catalogue") {
		t.Errorf("problems %+v", ps)
	}
}
