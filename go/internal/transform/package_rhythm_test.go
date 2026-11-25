package transform

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestPackagePostingRhythms (phase 38e): every V5 rhythm letter of the XSD by its line, C and
// P as the user corrected them; I and W (values unknown), N, OTHER and others are errors.
func TestPackagePostingRhythms(t *testing.T) {
	opt := packageGoldenOptions(t)
	for v5, want := range map[string]string{
		"D": "EveryNight", "A": "ArrivalNight", "V": "LastNight",
		"F": "EveryNightExceptArrivalNight", "L": "EveryNightExceptLast", "M": "EveryNightExceptFirstAndLast",
		"C": "CustomStaySchedule", "P": "CustomNightSchedule",
		"EA": "FloatingAllowancePerStay", "ED": "TicketPosting", "v": "LastNight",
	} {
		x := testPackage()
		x.PostingRhythm = v5
		if v5 == "C" || v5 == "P" {
			x.CustomRhythm = "00000010000000"
		}
		b, ps := Package(x, opt)
		if HasErrors(ps) || b == nil {
			t.Fatalf("%s: %+v", v5, ps)
		}
		if got := b.PackageCode.Header.PostingAttributes.PostingRhythm; got == nil || got.Type != want {
			t.Errorf("%s: got %+v, want %s", v5, got, want)
		}
	}
	for _, v5 := range []string{"I", "W", "N", "OTHER", "Z"} {
		x := testPackage()
		x.PostingRhythm = v5
		b, ps := Package(x, opt)
		if !hasProblem(ps, SeverityError, "@postingRhythm") {
			t.Errorf("%s: problems %+v", v5, ps)
		}
		if b != nil && b.PackageCode.Header.PostingAttributes != nil && b.PackageCode.Header.PostingAttributes.PostingRhythm != nil {
			t.Errorf("%s: rhythm sent", v5)
		}
	}
}

// TestPackageCustomSchedule (phase 38e): the 14 V5 digits become night1..night14 of the
// schedule the letter names (VPIRH LEPAIAD: C, night 7; TAAAT4USD: P, night 4).
func TestPackageCustomSchedule(t *testing.T) {
	opt := packageGoldenOptions(t)
	x := testPackage()
	x.PostingRhythm, x.CustomRhythm, x.CustomSchedule = "C", "00000010000000", "00000010000000"
	b, ps := Package(x, opt)
	if len(ps) != 0 {
		t.Fatalf("problems %+v", ps)
	}
	raw, _ := json.Marshal(b.PackageCode.Header.PostingAttributes.PostingRhythm)
	want := `{"customStaySchedule":{"night1":false,"night10":false,"night11":false,"night12":false,"night13":false,"night14":false,` +
		`"night2":false,"night3":false,"night4":false,"night5":false,"night6":false,"night7":true,"night8":false,"night9":false},"type":"CustomStaySchedule"}`
	if string(raw) != want {
		t.Errorf("C body\n got %s\nwant %s", raw, want)
	}

	x = testPackage()
	x.PostingRhythm, x.CustomRhythm = "P", "00010000000000"
	b, ps = Package(x, opt)
	if HasErrors(ps) || b == nil {
		t.Fatalf("P: %+v", ps)
	}
	r := b.PackageCode.Header.PostingAttributes.PostingRhythm
	if r.CustomStaySchedule != nil || len(r.CustomNightSchedule) != 14 || !r.CustomNightSchedule["night4"] || r.CustomNightSchedule["night7"] {
		t.Errorf("P: %+v", r)
	}

	for name, tc := range map[string]struct{ rhythm, sched, field string }{
		"missing":   {"", "", "customPostingRhythm"},
		"short":     {"0001", "", "customPostingRhythm"},
		"not 0/1":   {"0002000000000A", "", "customPostingRhythm"},
		"no night":  {"00000000000000", "", "customPostingRhythm"},
		"differ":    {"00010000000000", "00000010000000", "customPostingRhythm"},
		"bad sched": {"", "1111", "PostingRhythmAttributes/customPostingSchedule"},
	} {
		x := testPackage()
		x.PostingRhythm, x.CustomRhythm, x.CustomSchedule = "P", tc.rhythm, tc.sched
		b, ps := Package(x, opt)
		if !hasProblem(ps, SeverityError, tc.field) {
			t.Errorf("%s: problems %+v", name, ps)
		}
		if b != nil && b.PackageCode.Header.PostingAttributes != nil && b.PackageCode.Header.PostingAttributes.PostingRhythm != nil {
			t.Errorf("%s: rhythm sent", name)
		}
	}

	// A schedule beside a rhythm that is not custom is ignored, with a warning.
	x = testPackage()
	x.PostingRhythm, x.CustomRhythm = "V", "00010000000000"
	b, ps = Package(x, opt)
	if HasErrors(ps) || b == nil {
		t.Fatalf("V: %+v", ps)
	}
	if r := b.PackageCode.Header.PostingAttributes.PostingRhythm; !hasProblem(ps, SeverityWarning, "customPostingRhythm") ||
		r.Type != "LastNight" || r.CustomNightSchedule != nil || r.CustomStaySchedule != nil {
		t.Errorf("V with schedule: %+v %+v", r, ps)
	}
}

// TestCheckPackageUpdateRhythm (phase 38e): the read-back compares the rhythm and each night.
func TestCheckPackageUpdateRhythm(t *testing.T) {
	x := testPackage()
	x.PostingRhythm, x.CustomRhythm = "C", "00000010000000"
	b, ps := Package(x, packageGoldenOptions(t))
	if HasErrors(ps) || b == nil {
		t.Fatal(ps)
	}
	put := PackageUpdate(b)
	good := CloudPackageCode{Rhythm: "CustomStaySchedule", Nights: map[string]bool{"night7": true}}
	for _, s := range put.PackageCode.Schedules {
		good.Schedules = append(good.Schedules, CloudPackageCodeSchedule{Start: s.NewTimeSpan.StartDate, End: s.NewTimeSpan.EndDate, Price: s.SchedulePrices[0].UnitPrice})
	}
	good.Description = put.PackageCode.Header.PrimaryDetails.Description
	if t := put.PackageCode.Header.TransactionDetails; t != nil && t.PackagePostingRules != nil && t.PackagePostingRules.TransactionCode != nil {
		good.TransactionCode = t.PackagePostingRules.TransactionCode.Code
	}
	good.CalculationRule = put.PackageCode.Header.PostingAttributes.PriceCalculationRule
	if diff := CheckPackageUpdate(put, good); len(diff) != 0 {
		t.Errorf("good read-back: %v", diff)
	}
	bad := good
	bad.Rhythm, bad.Nights = "EveryNight", nil
	diff := strings.Join(CheckPackageUpdate(put, bad), ";")
	if diff != "postingRhythm EveryNight, sent CustomStaySchedule;postingRhythm night7 false, sent true" {
		t.Errorf("diff %q", diff)
	}
}
