package transform

import (
	"strconv"
	"strings"

	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/oxi"
)

// Package transformer (phase 15, decisions.md 2026-10-25): one V5 package export becomes one
// postPackage body (rtp.json packageInfo): header, posting rules and one schedule per V5
// package detail. Field names were checked against docs/ohip-specs/property/v1/rtp.json.

// PackageNotMigrated lists the V5 package fields that are read but not sent, with the reason
// (decisions.md 2026-10-25). Validation can name them.
var PackageNotMigrated = map[string]string{
	"@packageAction":          "always SYNCHRONIZE: the export event, not a package setting",
	"@addToRateMode":          "repeats addToRate and printSeperately, which are sent (cross-checked)",
	"overrideFixedRate":       "no OHIP package field",
	"containsInactiveDetails": "V5 bookkeeping of past details",
	"price, posAllowance":     "the header repeats the current detail; the details carry the prices",
}

// PackageOptions configure the package transformer.
type PackageOptions struct {
	Resolver Resolver
	HotelID  string
	// There is no business date: every V5 detail is sent with its own dates, past ones
	// included (decisions.md 2026-11-24, replacing the 2026-10-25 date rule).
	// ForecastGroups is the cloud list of package forecast groups (getHotelPackageForecastGroups).
	// Nil = not known (offline): the V5 group is sent unchanged. Known: a group missing from it
	// is an error, as there is no mapping file for it.
	ForecastGroups map[string]bool
	// PackageExists reports whether OPERA Cloud has a package code (online validate); nil =
	// not known. Package groups use it for their members (phase 39).
	PackageExists func(cloudCode string) bool
	// PackageDescription gives the description OPERA Cloud holds for a package code (online,
	// read with PackageExists); a package group member is sent with it (phase 39c). Nil = none.
	PackageDescription func(cloudCode string) string
}

// PackageBody is the postPackage body (packageInfo).
type PackageBody struct {
	PackageCode PackageInfo `json:"packageCode"`
}

// PackageInfo is packageCodeType; only the fields V5 fills.
type PackageInfo struct {
	Code       string            `json:"code"`
	Header     PackageHeader     `json:"header"`
	HotelID    string            `json:"hotelId"`
	Redemption *bool             `json:"redemption,omitempty"`
	Schedules  []PackageSchedule `json:"schedules"`
}

type PackageHeader struct {
	PostingAttributes  *PackagePostingAttributes `json:"postingAttributes,omitempty"`
	PrimaryDetails     PackagePrimaryDetails     `json:"primaryDetails"`
	TransactionDetails *PackageTransaction       `json:"transactionDetails,omitempty"`
}

type PackagePrimaryDetails struct {
	Description      string `json:"description,omitempty"`
	ForecastGroup    string `json:"forecastGroup,omitempty"`
	ShortDescription string `json:"shortDescription,omitempty"`
}

type PackageTransaction struct {
	Allowance           *bool                `json:"allowance,omitempty"`
	Currency            string               `json:"currency,omitempty"`
	PackagePostingRules *PackagePostingRules `json:"packagePostingRules,omitempty"`
}

type PackagePostingRules struct {
	AlternateCodesList []PackageTrxCode `json:"alternateCodesList,omitempty"`
	LossCode           *PackageTrxCode  `json:"lossCode,omitempty"`
	OverageCode        *PackageTrxCode  `json:"overageCode,omitempty"`
	ProfitCode         *PackageTrxCode  `json:"profitCode,omitempty"`
	TransactionCode    *PackageTrxCode  `json:"transactionCode,omitempty"`
}

// PackageTrxCode is packageTransactionCodeType; type is Inclusive or Exclusive (of tax).
type PackageTrxCode struct {
	Code string `json:"code"`
	Type string `json:"type,omitempty"`
}

type PackagePostingAttributes struct {
	AddToRate            *bool                 `json:"addToRate,omitempty"`
	Catering             *bool                 `json:"catering,omitempty"`
	ForecastNextDay      *bool                 `json:"forecastNextDay,omitempty"`
	PostNextDay          *bool                 `json:"postNextDay,omitempty"`
	PostingRhythm        *PackagePostingRhythm `json:"postingRhythm,omitempty"`
	PriceCalculationRule string                `json:"priceCalculationRule,omitempty"`
	PrintSeparateLine    *bool                 `json:"printSeparateLine,omitempty"`
	SellSeparate         *bool                 `json:"sellSeparate,omitempty"`
}

// PackagePostingRhythm is packagePostingRhythmType. The two custom schedules hold night1 to
// night14 (rtp.json); a map so the keys print sorted.
type PackagePostingRhythm struct {
	CustomNightSchedule map[string]bool `json:"customNightSchedule,omitempty"`
	CustomStaySchedule  map[string]bool `json:"customStaySchedule,omitempty"`
	Type                string          `json:"type"`
}

// PackageSchedule is configPackageScheduleType for one V5 detail: newTimeSpan is the range
// of a new schedule (rtp.json: required when creating).
type PackageSchedule struct {
	NewTimeSpan    PackageTimeSpan `json:"newTimeSpan"`
	SchedulePrices []PackagePrice  `json:"schedulePrices"`
}

type PackageTimeSpan struct {
	EndDate   string `json:"endDate"`
	StartDate string `json:"startDate"`
}

// PackagePrice is hotelPackageSchedulePriceType. Bucket names a child age group (Bucket2,
// Bucket3); the entry without one is the base price, which is Bucket1 (phase 38d).
type PackagePrice struct {
	Bucket        string   `json:"bucket,omitempty"`
	UnitAllowance *float64 `json:"unitAllowance,omitempty"`
	UnitPoints    *float64 `json:"unitPoints,omitempty"`
	UnitPrice     *float64 `json:"unitPrice,omitempty"`
}

// packageCalculationRule maps V5 calculationRule to packageCalculationRuleType; another
// letter is an error until a sample shows it (decisions.md 2026-10-25).
var packageCalculationRule = map[string]string{
	"F": "FlatRate", "P": "PerPerson", "A": "PerAdult", "C": "PerChild", "R": "PerRoom",
}

// packagePostingRhythm maps V5 postingRhythm to postingRhythmType (phase 38e, decisions.md
// 2026-11-25): the V5 XSD lists the rhythms in OPERA 5.6's order, which is the OPERA Cloud
// enum's order (D line 1 = EveryNight, V line 5 = LastNight). The user corrected two letters
// against that order: C is the schedule based on stay, P (not in the XSD, VPIRH exports it)
// the one based on night. Any other letter is an error, never a guess.
var packagePostingRhythm = map[string]string{
	"D": "EveryNight", "A": "ArrivalNight", "V": "LastNight",
	"F": "EveryNightExceptArrivalNight", "L": "EveryNightExceptLast", "M": "EveryNightExceptFirstAndLast",
	"C": "CustomStaySchedule", "P": "CustomNightSchedule",
	"EA": "FloatingAllowancePerStay", "ED": "TicketPosting",
}

// packageRhythmNoSample are V5 rhythms whose extra values (X and Y nights, the weekdays) sit
// in V5 elements no export has shown yet: an error until one does.
var packageRhythmNoSample = map[string]string{
	"I": "every X nights starting night Y",
	"W": "certain nights of the week",
}

// packageCustomNights is the length of a V5 custom posting schedule: one digit per night.
const packageCustomNights = 14

// packageRhythm builds postingRhythm; nil (with an error) when the letter is not known or its
// custom schedule is not usable.
func (b *builder) packageRhythm(x *oxi.Package) *PackagePostingRhythm {
	v := strings.ToUpper(trim(x.PostingRhythm))
	if v == "" {
		return nil
	}
	if what, ok := packageRhythmNoSample[v]; ok {
		b.ps.add(SeverityError, "@postingRhythm", v, "posting rhythm "+what+" has no V5 sample yet: its values are unknown")
		return nil
	}
	c, ok := packagePostingRhythm[v]
	if !ok {
		b.ps.add(SeverityError, "@postingRhythm", v, "posting rhythm not known")
		return nil
	}
	r := &PackagePostingRhythm{Type: c}
	sched, rhythm := trim(x.CustomSchedule), trim(x.CustomRhythm)
	switch c {
	case "CustomStaySchedule", "CustomNightSchedule":
		digits, field := sched, "PostingRhythmAttributes/customPostingSchedule"
		if digits == "" {
			digits, field = rhythm, "customPostingRhythm"
		}
		if sched != "" && rhythm != "" && sched != rhythm {
			b.ps.add(SeverityError, "customPostingRhythm", rhythm, "differs from customPostingSchedule "+sched)
			return nil
		}
		nights, msg := packageNights(digits)
		if msg != "" {
			b.ps.add(SeverityError, field, digits, msg)
			return nil
		}
		if c == "CustomStaySchedule" {
			r.CustomStaySchedule = nights
		} else {
			r.CustomNightSchedule = nights
		}
	default:
		if sched != "" || rhythm != "" {
			b.ps.add(SeverityWarning, "customPostingRhythm", sched+rhythm, "custom posting schedule ignored: posting rhythm "+v+" is not a custom schedule")
		}
	}
	return r
}

// packageNights reads a V5 custom schedule ("00010000000000": night 4) into night1..night14;
// the message is not empty when the digits are not usable.
func packageNights(digits string) (map[string]bool, string) {
	if digits == "" {
		return nil, "custom posting schedule missing"
	}
	if len(digits) != packageCustomNights || strings.Trim(digits, "01") != "" {
		return nil, "custom posting schedule must be " + strconv.Itoa(packageCustomNights) + " digits of 0 or 1"
	}
	if !strings.Contains(digits, "1") {
		return nil, "custom posting schedule posts on no night"
	}
	nights := make(map[string]bool, packageCustomNights)
	for i, d := range digits {
		nights["night"+strconv.Itoa(i+1)] = d == '1'
	}
	return nights, ""
}

// packageAddToRateMode gives the addToRate and printSeperately flags each V5 mode stands for,
// as all 44 EH samples show them.
var packageAddToRateMode = map[string][2]bool{
	"INCLUDE": {false, false}, "SEPARATE": {false, true}, "COMBINED": {true, false},
}

// Text limits of packageCodeType (rtp.json maxLength).
const (
	packageMaxDescription = 2000
	packageMaxShort       = 40
)

// PackageCode is the V5 package code of a package file (job store SrcID).
func PackageCode(x *oxi.Package) string { return trim(x.Code) }

// PackageTargetCode is the cloud code a V5 package is created under: its PackageProductMapping
// entry, else the V5 code unchanged (decisions.md 2026-10-25, the rate plan rule).
func PackageTargetCode(res Resolver, v5 string) (string, error) {
	v5 = trim(v5)
	if res.Seen != nil && v5 != "" {
		res.Seen(mapPackage, v5)
	}
	f := res.Mapping.File(mapPackage)
	if f == nil {
		f = &mapping.File{Name: mapPackage + ".json"}
	}
	r, err := f.Resolve(v5, func(string) bool { return true }, false)
	return r.Code, err
}

// Package builds the postPackage body. Codes that cannot be mapped are error problems and are
// left out, never sent empty. The body is nil when the package has no code or no valid detail.
func Package(x *oxi.Package, opt PackageOptions) (*PackageBody, []Problem) {
	b := &builder{res: opt.Resolver}
	v5 := PackageCode(x)
	if v5 == "" {
		b.ps.add(SeverityError, "packageCode", "", "package has no code")
		return nil, b.ps
	}
	target, err := PackageTargetCode(b.res, v5)
	if err != nil {
		b.ps.add(SeverityError, "packageCode", v5, err.Error())
		return nil, b.ps
	}
	if e := strings.ToUpper(trim(x.Element)); e != "" && e != "ELEMENT" {
		b.ps.add(SeverityError, "@packageElement", e, "only package elements are migrated, not package groups")
	}
	if yes(x.HasInventoryItems) {
		b.ps.add(SeverityError, "hasInvItems", "", "package has inventory items, which the export does not hold")
	}
	p := PackageInfo{
		Code: target, HotelID: opt.HotelID, Redemption: flag(x.Redemption),
		Header: PackageHeader{
			PrimaryDetails: PackagePrimaryDetails{
				Description:      b.packageText("packageDescription", x.Description, packageMaxDescription),
				ShortDescription: b.packageText("shortDescription", x.ShortDescription, packageMaxShort),
				ForecastGroup:    b.forecastGroup(x.ForecastGroup, opt.ForecastGroups),
			},
			TransactionDetails: b.packageTransaction(x),
			PostingAttributes:  b.packagePosting(x),
		},
	}
	p.Schedules = b.packageSchedules(x)
	if x.FromInactive && len(p.Schedules) > 0 {
		b.ps.add(SeverityWarning, "InactivePackageDetails", v5,
			"package has no active price rows (PackageDetails); created from its inactive price rows")
	}
	if len(p.Schedules) == 0 {
		if !HasErrors(b.ps) {
			b.ps.add(SeverityWarning, "PackageDetails", v5, "no package detail left to migrate; package not migrated")
		}
		return nil, b.ps
	}
	return &PackageBody{PackageCode: p}, b.ps
}

func (b *builder) packageText(field, v string, max int) string {
	if v = trim(v); v == "" {
		return ""
	}
	if len([]rune(v)) > max {
		b.ps.add(SeverityError, field, "", "text longer than "+strconv.Itoa(max)+" characters")
		return ""
	}
	return v
}

// forecastGroup: no mapping file, so the V5 group must exist in the cloud as it is.
func (b *builder) forecastGroup(v string, cloud map[string]bool) string {
	if v = trim(v); v == "" {
		return ""
	}
	if cloud != nil && !cloud[v] {
		b.ps.add(SeverityError, "forecastGroup", v, "package forecast group not in the cloud (getHotelPackageForecastGroups)")
		return ""
	}
	return v
}

func (b *builder) packageTransaction(x *oxi.Package) *PackageTransaction {
	t := PackageTransaction{Allowance: flag(x.IsAllowance), Currency: trim(x.CurrencyCode)}
	r := PackagePostingRules{
		TransactionCode: b.packageTrx("departmentCode", x.TransactionCode, x.TaxIncluded),
		OverageCode:     b.packageTrx("overageDepartmentCode", x.OverageCode, x.OverageTaxIncluded),
		ProfitCode:      b.packageTrx("profitDepartmentCode", x.ProfitCode, ""),
		LossCode:        b.packageTrx("lossDepartmentCode", x.LossCode, ""),
	}
	if trim(x.TransactionCode) == "" {
		b.ps.add(SeverityError, "departmentCode", "", "package has no transaction code")
	}
	seen := map[string]bool{}
	for i, v := range x.AlternateCodes {
		if c := b.packageTrx("alternateDepartmentCodes["+strconv.Itoa(i+1)+"]", v, ""); c != nil && !seen[c.Code] {
			seen[c.Code] = true
			r.AlternateCodesList = append(r.AlternateCodesList, *c)
		}
	}
	if r.TransactionCode != nil || r.OverageCode != nil || r.ProfitCode != nil || r.LossCode != nil || len(r.AlternateCodesList) > 0 {
		t.PackagePostingRules = &r
	}
	if t.Allowance == nil && t.Currency == "" && t.PackagePostingRules == nil {
		return nil
	}
	return &t
}

// packageTrx resolves a V5 department code through TransactionCodesMapping; tax is the V5
// tax-included flag (1 = Inclusive), "" when V5 has none for this code.
func (b *builder) packageTrx(field, v5, tax string) *PackageTrxCode {
	c := b.code(mapTrxCode, field, v5, SeverityError)
	if c == "" {
		return nil
	}
	t := &PackageTrxCode{Code: c}
	if trim(tax) != "" {
		t.Type = "Exclusive"
		if yes(tax) {
			t.Type = "Inclusive"
		}
	}
	return t
}

func (b *builder) packagePosting(x *oxi.Package) *PackagePostingAttributes {
	a := PackagePostingAttributes{
		AddToRate: flag(x.AddToRate), PrintSeparateLine: flag(x.PrintSeparately),
		SellSeparate: flag(x.SellSeparate), PostNextDay: flag(x.PostNextDay),
		ForecastNextDay: flag(x.ForecastNextDay), Catering: flag(x.Catering),
	}
	if v := strings.ToUpper(trim(x.CalculationRule)); v != "" {
		if c, ok := packageCalculationRule[v]; ok {
			a.PriceCalculationRule = c
		} else {
			b.ps.add(SeverityError, "@calculationRule", v, "calculation rule not known")
		}
	}
	a.PostingRhythm = b.packageRhythm(x)
	// addToRateMode is not sent; it must agree with the two flags that are.
	if m := strings.ToUpper(trim(x.AddToRateMode)); m != "" {
		want, ok := packageAddToRateMode[m]
		switch {
		case !ok:
			b.ps.add(SeverityWarning, "@addToRateMode", m, "add-to-rate mode not known; addToRate and printSeperately are sent as they are")
		case want[0] != yes(x.AddToRate) || want[1] != yes(x.PrintSeparately):
			b.ps.add(SeverityWarning, "@addToRateMode", m, "does not agree with addToRate and printSeperately, which are sent as they are")
		}
	}
	if a == (PackagePostingAttributes{}) {
		return nil
	}
	return &a
}

// packageSchedules builds one schedule per V5 detail, in export order, with the V5 dates:
// past details are kept so the cloud holds the package's price history (decisions.md 2026-11-24).
func (b *builder) packageSchedules(x *oxi.Package) []PackageSchedule {
	var out []PackageSchedule
	for i, d := range x.Details {
		field := "PackageDetails/PackageDetail[" + strconv.Itoa(i+1) + "]"
		start := b.stayDate(field+"/startDate", d.Start, true)
		end := b.stayDate(field+"/endDate", d.End, true)
		price := PackagePrice{
			UnitPrice:     b.amount(field+"/price", d.Price),
			UnitAllowance: b.amount(field+"/posAllowance", d.Allowance),
			UnitPoints:    b.amount(field+"/points", d.Points),
		}
		if start == "" || end == "" {
			continue // the date problem is reported
		}
		if end < start {
			b.ps.add(SeverityError, field+"/endDate", end, "detail ends before it starts")
			continue
		}
		if price.UnitPrice == nil {
			b.ps.add(SeverityError, field+"/price", "", "detail has no price")
			continue
		}
		prices := []PackagePrice{price}
		// Child age groups 2 and 3 (phase 38d, user 2026-11-24): one more entry each, only
		// when the export has the price; the base entry above is the first group.
		for _, bp := range []struct{ bucket, field, v string }{
			{"Bucket2", "bucket2Price", d.Bucket2Price}, {"Bucket3", "bucket3Price", d.Bucket3Price},
		} {
			if p := b.amount(field+"/"+bp.field, bp.v); p != nil {
				prices = append(prices, PackagePrice{Bucket: bp.bucket, UnitPrice: p})
			}
		}
		out = append(out, PackageSchedule{
			NewTimeSpan:    PackageTimeSpan{StartDate: start, EndDate: end},
			SchedulePrices: prices,
		})
	}
	return out
}
