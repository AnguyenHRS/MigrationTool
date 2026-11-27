package transform

import (
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf8"

	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/oxi"
)

// Rate plan transformer (phase 13, decisions.md 2026-10-25): one V5 rate header becomes one
// postRatePlan body (rtp.json ratePlan = ratePlanType), its detail rows one
// postRatePlanSchedules body (ratePlanScheduleDetailType). Field names were checked against
// docs/ohip-specs/property/v1/rtp.json.

// Mapping files used by the rate transformer besides the shared ones.
const (
	mapRateCategory = "RateCategoriesMapping"
	mapTrxCode      = "TransactionCodesMapping"
	mapPackage      = "PackageProductMapping"
)

// RateNotMigrated lists the V5 rate fields that are read but not sent, with the reason. They
// have no OHIP field, or their meaning in OPERA Cloud is not confirmed; a value is never
// guessed (CLAUDE.md). Validation can name them.
var RateNotMigrated = map[string]string{
	"RatePackages/RatePackage/Package":                                                                             "packages are referenced by code only, never created (decisions.md 2026-10-25)",
	"rod, rodBased, bbar, bbarBased, bbarCompare, dbaseCompare, defaultToHighestBar":                               "V5 BAR / ROD controls with no OHIP rate plan field",
	"fullDailyRateDetails, apartmentBillingCycle, repeatPostingRhythm, discountRatePercentage":                     "V5 settings with no OHIP rate plan field (repeat rhythm 1 = every night, the default)",
	"RateCategory/catDescription":                                                                                  "the category is sent by code",
	"bbarBaseAmount, bbarBaseFltPct, bbarBaseRounding, rodBaseFltPct, rodBaseRounding, dbaseFltPct, dbaseRounding": "BAR / ROD / daily base offsets with no OHIP rate plan field (decisions.md 2026-11-26)",
}

// RateOptions configure the rate transformer.
type RateOptions struct {
	Resolver Resolver
	HotelID  string
	// BusinessDate (YYYY-MM-DD): a detail ending before it is left out with a warning
	// (decisions.md 2026-10-25). "" = no check (offline).
	BusinessDate string
	// BaseRate gives the cloud code of the V5 base rate when the orchestrator knows it (the
	// base is posted in the same run). Nil, or "" from it: hard rule 4 against the catalogue.
	BaseRate func(v5 string) string
	// Package gives the cloud code of a V5 package the tool creates (phase 15: done in the job
	// store or posted in the same run). Nil, or "" from it: hard rule 4 against the catalogue.
	Package func(v5 string) string
	// PackageGroup gives the cloud code of a V5 package group of these files or done in the job
	// store (phase 40f); nil, or "", = not known as one. PackageGroupExists (online) tells
	// whether OPERA Cloud has a package group code; nil offline.
	PackageGroup       func(v5 string) string
	PackageGroupExists func(cloudCode string) bool
	// RetiredRoomTypes are V5 room types the hotel no longer uses (setting retiredRoomTypes,
	// phase 40h): left out of the rate, a detail with only these left out whole.
	RetiredRoomTypes []string
	// ChildBuckets are OPERA Cloud's child age buckets ([min,max] each) as loaded on the
	// Connection screen (settings childBuckets, CloudBuckets); nil = not loaded. V5 child bucket
	// n prices go to cloud bucket n (phase 40a).
	ChildBuckets [][]int
}

// RatePlanBody is the postRatePlan body.
type RatePlanBody struct {
	RatePlan RatePlan `json:"ratePlan"`
}

// RatePlan is ratePlanType; only the fields V5 fills. Flags present in the export are sent,
// also when false, so the cloud plan says what V5 said.
type RatePlan struct {
	BARRate            *bool               `json:"bARRate,omitempty"`
	Classifications    *RateClassification `json:"classifications,omitempty"`
	Complimentary      *bool               `json:"complimentary,omitempty"`
	Controls           *RateControls       `json:"controls,omitempty"`
	Daily              *bool               `json:"daily,omitempty"`
	DayType            *bool               `json:"dayType,omitempty"`
	DayUse             *bool               `json:"dayUse,omitempty"`
	Descriptions       *RateDescriptions   `json:"descriptions,omitempty"`
	DiscountAllowed    *bool               `json:"discountAllowed,omitempty"`
	Distribution       *RateDistribution   `json:"distribution,omitempty"`
	FloorAmount        *float64            `json:"floorAmount,omitempty"`
	HotelID            string              `json:"hotelId"`
	HouseUse           *bool               `json:"houseUse,omitempty"`
	MembershipEligible *bool               `json:"membershipEligible,omitempty"`
	Negotiated         *bool               `json:"negotiated,omitempty"`
	PrimaryDetails     RatePrimaryDetails  `json:"primaryDetails"`
	PrintRate          *bool               `json:"printRate,omitempty"`
	// SupressRate (sic, rtp.json) is how OPERA hides a confidential rate on screen; printing is
	// the separate printRate. V5 confidential maps to it (user, 2026-10-25).
	SupressRate          *bool            `json:"supressRate,omitempty"`
	RateCommission       *RateCommission  `json:"rateCommission,omitempty"`
	RatePackages         *RatePackages    `json:"ratePackages,omitempty"`
	RatePlanBasedOnRates []RateBasedOn    `json:"ratePlanBasedOnRates,omitempty"`
	RatePlanCode         string           `json:"ratePlanCode"`
	Redemption           *bool            `json:"redemption,omitempty"`
	RoomTypeList         []RateRoomType   `json:"roomTypeList,omitempty"`
	Tiered               *bool            `json:"tiered,omitempty"`
	TransactionDetails   *RateTransaction `json:"transactionDetails,omitempty"`
}

// RateText is translationTextType2000 with the default text only.
type RateText struct {
	DefaultText string `json:"defaultText"`
}

type RatePrimaryDetails struct {
	// BaseType: an advanced dynamic base rate defined by offsets is "Differential" (rtp.json
	// baseType: "FLAT (defined by amounts) or DIFFERENTIAL (defined by offset)").
	BaseType      string    `json:"baseType,omitempty"`
	Description   *RateText `json:"description,omitempty"`
	EndSellDate   string    `json:"endSellDate,omitempty"`
	SellSequence  *float64  `json:"sellSequence,omitempty"`
	StartSellDate string    `json:"startSellDate,omitempty"`
}

type RateClassification struct {
	MarketCode   string `json:"marketCode,omitempty"`
	RateCategory string `json:"rateCategory,omitempty"`
	SourceCode   string `json:"sourceCode,omitempty"`
}

type RateTransaction struct {
	CurrencyCode           string    `json:"currencyCode,omitempty"`
	ExchangePosting        string    `json:"exchangePosting,omitempty"`
	FolioText              *RateText `json:"folioText,omitempty"`
	PackageTransactionCode string    `json:"packageTransactionCode,omitempty"`
	RateIncludesTax        *bool     `json:"rateIncludesTax,omitempty"`
	// RoomTransactionCodes is ratePlanRoomTransactionCodesType: the transaction code of each
	// room type of the rate plan (phase 40c). VPIRH's OPERA Cloud refuses a rate plan without
	// it ("Value Room Transaction Codes cannot be empty", post 20261126-213641).
	RoomTransactionCodes []RateRoomTransactionCode `json:"roomTransactionCodes,omitempty"`
	TransactionCode      string                    `json:"transactionCode,omitempty"`
}

// RateRoomTransactionCode is ratePlanRoomTransactionCodeType for one room type.
type RateRoomTransactionCode struct {
	RoomType        string `json:"roomType"`
	TransactionCode string `json:"transactionCode"`
}

type RateCommission struct {
	CommissionCode       string   `json:"commissionCode,omitempty"`
	CommissionPercentage *float64 `json:"commissionPercentage,omitempty"`
}

type RateDescriptions struct {
	LongInfo  *RateText `json:"longInfo,omitempty"`
	ShortInfo *RateText `json:"shortInfo,omitempty"`
}

type RateRoomType struct {
	Code string `json:"code"`
}

// RatePackages is ratePackagesType with package codes only (ratePackageCodeType.code).
// RatePackages is ratePackagesType: the packages and (phase 40f) the package groups a rate or
// a schedule carries. V5 lists both in one `packages` element.
type RatePackages struct {
	PackageGroups []RatePackageCode `json:"packageGroups,omitempty"`
	Packages      []RatePackageCode `json:"packages"`
}

type RatePackageCode struct {
	Code string `json:"code"`
}

type RateControls struct {
	Sell  *RateSellControls  `json:"sell,omitempty"`
	Yield *RateYieldControls `json:"yield,omitempty"`
}

type RateSellControls struct {
	MaximumLengthOfStay *int `json:"maximumLengthOfStay,omitempty"`
	MaximumOccupancy    *int `json:"maximumOccupancy,omitempty"`
	MinimumLengthOfStay *int `json:"minimumLengthOfStay,omitempty"`
	MinimumOccupancy    *int `json:"minimumOccupancy,omitempty"`
}

type RateYieldControls struct {
	Yieldable string `json:"yieldable"`
}

type RateDistribution struct {
	ChannelAllowed         *bool `json:"channelAllowed,omitempty"`
	MyFidelioUploadAllowed *bool `json:"myFidelioUploadAllowed,omitempty"`
	RateUpdate             *bool `json:"rateUpdate,omitempty"`
	RegionalAvailability   *bool `json:"regionalAvailability,omitempty"`
	RestrictionUpdate      *bool `json:"restrictionUpdate,omitempty"`
}

// RateBasedOn is ratePlanBasedOnRateType for an advanced dynamic base rate.
type RateBasedOn struct {
	AdvancedDynamicBaseRate *RateAdvancedBase `json:"advancedDynamicBaseRate,omitempty"`
	BasedOnRatePlanType     string            `json:"basedOnRatePlanType"`
}

type RateAdvancedBase struct {
	BasedOnRatePlan          string `json:"basedOnRatePlan"`
	CompareWithRateSchedules *bool  `json:"compareWithRateSchedules,omitempty"`
	Rounding                 string `json:"rounding,omitempty"`
}

// RateSchedulesBody is the postRatePlanSchedules body.
type RateSchedulesBody struct {
	HotelID              string         `json:"hotelId"`
	RatePlanCode         string         `json:"ratePlanCode"`
	RatePlanScheduleList []RateSchedule `json:"ratePlanScheduleList"`
}

// RateSchedule is ratePlanScheduleDetailType for one V5 rate detail.
type RateSchedule struct {
	AdvancedBaseRateOffset        *RateOffset   `json:"advancedBaseRateOffset,omitempty"`
	AdvancedDailyBaseRatePlanCode string        `json:"advancedDailyBaseRatePlanCode,omitempty"`
	End                           string        `json:"end"`
	Friday                        bool          `json:"friday"`
	Monday                        bool          `json:"monday"`
	RateAmounts                   *RateAmounts  `json:"rateAmounts,omitempty"`
	RateSchedulePackages          *RatePackages `json:"rateSchedulePackages,omitempty"`
	RoomTypeList                  []string      `json:"roomTypeList,omitempty"`
	Saturday                      bool          `json:"saturday"`
	Start                         string        `json:"start"`
	Sunday                        bool          `json:"sunday"`
	Thursday                      bool          `json:"thursday"`
	Tuesday                       bool          `json:"tuesday"`
	Wednesday                     bool          `json:"wednesday"`
}

// RateAmounts is scheduleRateAmountsType: the V5 detail's prices (phase 40a; field names as
// Oracle's "Create Rate Plan Schedules" sample) and the free-children count. A rate that
// follows its advanced base carries no prices. Amounts are sent as exported, 0 included.
type RateAmounts struct {
	ExtraChildRate             *float64        `json:"extraChildRate,omitempty"`
	ExtraPersonRate            *float64        `json:"extraPersonRate,omitempty"`
	FivePersonRate             *float64        `json:"fivePersonRate,omitempty"`
	FourPersonRate             *float64        `json:"fourPersonRate,omitempty"`
	MinimumChildrenForFreeStay *int            `json:"minimumChildrenForFreeStay,omitempty"`
	OneChildRate               *float64        `json:"oneChildRate,omitempty"` // Child Own Room: one child in its own room
	OnePersonRate              *float64        `json:"onePersonRate,omitempty"`
	RateByAgeBuckets           []RateAgeBucket `json:"rateByAgeBuckets,omitempty"`
	ThreePersonRate            *float64        `json:"threePersonRate,omitempty"`
	TwoPersonRate              *float64        `json:"twoPersonRate,omitempty"`
}

// RateAgeBucket is one rateByAgeBuckets entry: a child age bucket's price, with the ages of
// the hotel's OPERA Cloud bucket (Oracle's samples always send the ages).
type RateAgeBucket struct {
	MaximumAge *int     `json:"maximumAge,omitempty"` // nil: no cloud bucket for it (phase 40i)
	MinimumAge *int     `json:"minimumAge,omitempty"`
	RateAmount *float64 `json:"rateAmount,omitempty"`
}

// RateOffset is advancedBaseRateOffsetType: the schedule's offset from its base rate (and
// from BAR when V5 applies BAR).
type RateOffset struct {
	ApplyBar            bool     `json:"applyBar"`
	BarFlatOrPercentage string   `json:"barFlatOrPercentage,omitempty"`
	BarRounding         string   `json:"barRounding,omitempty"`
	FlatOrPercentage    string   `json:"flatOrPercentage,omitempty"`
	Offset              *float64 `json:"offset,omitempty"`
}

// rateYieldable maps V5 yieldStatus to ratePlanYieldableType. Only values seen in an export
// are listed; another value is left out with a warning.
var rateYieldable = map[string]string{"FULLY": "Yieldable"}

// rateExchangePosting maps V5 exchangePostingType to exchangePostingType. P (posting date) is
// taken as CurrentDate, "the current business or posting date" in OPERA Cloud; inferred by the
// user from the option list, read back on UAT in 13c. Another letter is left out with a warning.
var rateExchangePosting = map[string]string{"P": "CurrentDate"}

// rateMaxText is the maxLength of translationTextType2000.
const rateMaxText = 2000

// RateActive: the V5 rate is ACTIVE (or has no status). rtp.json ratePlanType has no inactive
// or status field, so another status is not migrated (decisions.md 2026-10-25).
func RateActive(x *oxi.RateHeader) bool {
	s := strings.ToUpper(trim(x.Status))
	return s == "" || s == "ACTIVE"
}

// RateCode is the V5 rate code of a rate file (job store SrcID).
func RateCode(x *oxi.RateHeader) string { return trim(x.Code) }

// RateTargetCode is the cloud code a V5 rate is created under: its RatePlanMapping entry,
// else the V5 code unchanged (decisions.md 2026-10-25: the rate is being created, so the
// "same code exists in cloud" rule does not apply). A V5 code under two cloud codes is an
// error, as everywhere (hard rule 4).
func RateTargetCode(res Resolver, v5 string) (string, error) {
	v5 = trim(v5)
	if res.Seen != nil && v5 != "" {
		res.Seen(mapRatePlan, v5)
	}
	f := res.Mapping.File(mapRatePlan)
	if f == nil {
		f = &mapping.File{Name: mapRatePlan + ".json"}
	}
	// Every code "exists": no explicit entry gives the V5 code itself, never a default.
	r, err := f.Resolve(v5, func(string) bool { return true }, false)
	return r.Code, err
}

// RatePlanCreate builds the postRatePlan body. Codes that cannot be mapped are error problems
// and are left out, never sent empty. The body is nil when the rate has no code.
func RatePlanCreate(x *oxi.RateHeader, opt RateOptions) (*RatePlanBody, []Problem) {
	b := &builder{res: opt.Resolver}
	target := b.rateTarget(x)
	if target == "" {
		return nil, b.ps
	}
	// OPERA Cloud refuses a longer code ("Rate Code length should not exceed more than 12
	// characters", OPERAWS-PAR01288, VRIRH DER3EBO25K-AI, post 20261127-110719); said before
	// posting so the hotel can map it to a shorter code (phase 40m).
	if n := utf8.RuneCountInString(target); n > rateCodeMax {
		b.ps.add(SeverityError, "rateCode", target, fmt.Sprintf("rate code %s has %d characters; OPERA Cloud allows at most %d: map it to a shorter code in RatePlanMapping", target, n, rateCodeMax))
	}
	if !RateActive(x) {
		b.ps.add(SeverityError, "@rateStatus", strings.ToUpper(trim(x.Status)), "only ACTIVE rates are migrated")
	}
	p := RatePlan{
		HotelID: opt.HotelID, RatePlanCode: target,
		PrimaryDetails: RatePrimaryDetails{
			Description:   b.rateText("displayText", x.DisplayText),
			StartSellDate: b.rateDate("startSell", x.StartSell),
			EndSellDate:   b.rateDate("endSell", x.EndSell),
			SellSequence:  b.amount("@sellSequence", x.SellSeq),
		},
		PrintRate: flag(x.PrintRate), SupressRate: flag(x.Confidential),
		DiscountAllowed: flag(x.Discount), Negotiated: flag(x.Negotiated),
		DayUse: flag(x.DayUse), DayType: flag(x.DayType), Complimentary: flag(x.Complimentary),
		HouseUse: flag(x.HouseUse), Tiered: flag(x.Tiered), Daily: flag(x.DailyRate),
		Redemption: flag(x.Redemption), MembershipEligible: flag(x.Membership),
		FloorAmount: b.amount("rateFloor", x.RateFloor),
	}
	// The sell dates are sent as the export has them (user, 2026-11-26, phase 40j; replaces the
	// 2026-10-25 move of a past start to the business date, which made OPERA refuse a rate whose
	// sale had ended: "End Date cannot be earlier than Begin Date").
	if base := trim(x.BaseRateCode); base != "" {
		b.ps.add(SeverityWarning, "baseRateCode", base, "rate is based on V5 rate "+base+
			"; posted with its own exported amounts, the link to its base rate is not migrated (phase 40d)")
	}
	if c := (RateClassification{
		RateCategory: b.code(mapRateCategory, "RateCategory/category", x.Category, SeverityError),
		MarketCode:   b.code(mapMarket, "marketCode", x.MarketCode, SeverityError),
		SourceCode:   b.code(mapSource, "sourceCode", x.SourceCode, SeverityError),
	}); c != (RateClassification{}) {
		p.Classifications = &c
	}
	t := RateTransaction{
		FolioText:              b.rateText("folioText", x.FolioText),
		TransactionCode:        b.code(mapTrxCode, "departmentCode", x.TransactionCode, SeverityError),
		PackageTransactionCode: b.code(mapTrxCode, "packageTxnCode", x.PackageTxnCode, SeverityError),
		CurrencyCode:           trim(x.CurrencyCode),
		ExchangePosting:        b.exchangePosting(x.ExchangePosting),
		RateIncludesTax:        flag(x.TaxIncluded),
	}
	if code, pct := b.code(mapCommission, "commissionCode", x.CommissionCode, SeverityError), b.amount("commission", x.Commission); code != "" || pct != nil {
		p.RateCommission = &RateCommission{CommissionCode: code, CommissionPercentage: pct}
	}
	if d := (RateDescriptions{ShortInfo: b.rateText("shortInfo", x.ShortInfo), LongInfo: b.rateText("longInfo", x.LongInfo)}); d != (RateDescriptions{}) {
		p.Descriptions = &d
	}
	headerRooms := x.RoomTypes
	if len(headerRooms) == 0 {
		// A V5 header may list no room types (VPIRH BAR-AI/BB/FB/HB/RO) while OPERA Cloud needs
		// them: the room types of the details are the rate's (phase 40j).
		headerRooms = detailRoomTypes(x)
		if len(headerRooms) > 0 {
			b.ps.add(SeverityWarning, "roomTypeList", "", "the rate header lists no room types: sent with the room types of its details")
		}
	}
	live, retired := b.retiredSplit("roomTypeList", headerRooms, opt.RetiredRoomTypes)
	if len(retired) > 0 {
		b.ps.add(SeverityWarning, "roomTypeList", strings.Join(retired, ","),
			"retired room types "+strings.Join(retired, ", ")+" are not migrated (setting retiredRoomTypes); details with only these are left out")
	}
	rooms := b.rateCodes(mapRoomType, "roomTypeList", live)
	for _, rt := range rooms {
		p.RoomTypeList = append(p.RoomTypeList, RateRoomType{Code: rt})
	}
	t.RoomTransactionCodes = b.roomTransactionCodes(x, rooms, t.TransactionCode, opt)
	if !reflect.ValueOf(t).IsZero() {
		p.TransactionDetails = &t
	}
	p.RatePackages = b.ratePackages("packages", x.Packages, opt)
	p.Controls = b.rateControls(x)
	p.Distribution = rateDistribution(x)
	if base := b.rateBase(x, opt); base != "" {
		p.PrimaryDetails.BaseType = "Differential"
		p.RatePlanBasedOnRates = []RateBasedOn{{
			BasedOnRatePlanType: "AdvancedDynamicBaseRate",
			AdvancedDynamicBaseRate: &RateAdvancedBase{
				BasedOnRatePlan: base, Rounding: b.rounding("advBaseRounding", x.AdvBaseRounding),
				CompareWithRateSchedules: flag(x.AdvBaseCompare),
			},
		}}
	}
	return &RatePlanBody{RatePlan: p}, b.ps
}

// RateSchedules builds the postRatePlanSchedules body: one schedule per V5 detail, in export
// order. A detail ending before opt.BusinessDate is left out with a warning. The body is nil
// when the rate has no code or no detail is left.
func RateSchedules(x *oxi.RateHeader, opt RateOptions) (*RateSchedulesBody, []Problem) {
	b := &builder{res: opt.Resolver}
	target := b.rateTarget(x)
	if target == "" {
		return nil, b.ps
	}
	base := b.rateBase(x, opt)
	body := &RateSchedulesBody{HotelID: opt.HotelID, RatePlanCode: target}
	var fields []string // each schedule's detail, for the overlap problems (phase 40m)
	for i, d := range x.Details {
		field := "RateDetails/RateDetail[" + strconv.Itoa(i+1) + "]"
		if rc := trim(d.RateCode); rc != "" && rc != RateCode(x) {
			b.ps.add(SeverityError, field+"/rateCode", rc, "detail belongs to another rate code")
			continue
		}
		live, retired := b.retiredSplit(field+"/roomTypeList", d.RoomTypes, opt.RetiredRoomTypes)
		if len(retired) > 0 && len(live) == 0 {
			// Never sent without room types: a schedule without any holds every room type.
			b.ps.add(SeverityWarning, field+"/roomTypeList", strings.Join(retired, ","), "detail "+trim(d.Start)+" to "+trim(d.End)+
				" is only for retired room types "+strings.Join(retired, ", ")+": not migrated (setting retiredRoomTypes)")
			continue
		}
		s := RateSchedule{
			Start: b.rateDate(field+"/startDate", d.Start), End: b.rateDate(field+"/endDate", d.End),
			Monday: yes(d.Monday), Tuesday: yes(d.Tuesday), Wednesday: yes(d.Wednesday), Thursday: yes(d.Thursday),
			Friday: yes(d.Friday), Saturday: yes(d.Saturday), Sunday: yes(d.Sunday),
			RoomTypeList:         b.rateCodes(mapRoomType, field+"/roomTypeList", live),
			RateSchedulePackages: b.ratePackages(field+"/packages", d.Packages, opt),
		}
		s.RateAmounts = b.rateAmounts(field, d, opt.ChildBuckets)
		if s.Start == "" || s.End == "" {
			continue // the date problem is reported
		}
		if opt.BusinessDate != "" && s.End < opt.BusinessDate {
			b.ps.add(SeverityWarning, field+"/endDate", "", "schedule ends before the business date "+opt.BusinessDate+"; not migrated")
			continue
		}
		// A schedule that started in the past begins at the business date: the nights before
		// it cannot be sold any more (user, 2026-10-25).
		if opt.BusinessDate != "" && s.Start < opt.BusinessDate {
			b.ps.add(SeverityWarning, field+"/startDate", s.Start, "schedule starts before the business date; posted from "+opt.BusinessDate)
			s.Start = opt.BusinessDate
		}
		if base != "" {
			s.AdvancedDailyBaseRatePlanCode = base
			s.AdvancedBaseRateOffset = b.rateOffset(field, d)
		}
		body.RatePlanScheduleList = append(body.RatePlanScheduleList, s)
		fields = append(fields, field)
	}
	body.RatePlanScheduleList = b.resolveOverlaps(body.RatePlanScheduleList, fields)
	if len(body.RatePlanScheduleList) == 0 {
		return nil, b.ps
	}
	return body, b.ps
}

// rateAmounts builds a schedule's rateAmounts from a V5 detail (phases 40a, 40e; decisions.md
// 2026-11-26); nil when the detail has none. V5 fields with no OPERA Cloud field are left out
// when 0 and an error otherwise, so no price is dropped without a word.
//
// Child prices (Rate API document, "Child Rates"): a hotel uses either extraChildRate (no age
// buckets) or rateByAgeBuckets, never both, and OPERA drops extraChildRate on a bucket hotel
// without an error (UAT HRSSG, phase 40b). So on a hotel with buckets V5 `child` becomes the
// price of each cloud bucket the detail gives no bucket price for (user, 2026-11-26).
func (b *builder) rateAmounts(field string, d oxi.RateDetail, buckets [][]int) *RateAmounts {
	a := RateAmounts{
		OnePersonRate:              b.amount(field+"/rate1", d.Rate1),
		TwoPersonRate:              b.amount(field+"/rate2", d.Rate2),
		ThreePersonRate:            b.amount(field+"/rate3", d.Rate3),
		FourPersonRate:             b.amount(field+"/rate4", d.Rate4),
		FivePersonRate:             b.amount(field+"/rate5", d.Rate5),
		ExtraPersonRate:            b.amount(field+"/extraBed", d.ExtraBed),
		OneChildRate:               b.amount(field+"/child1RateOwnRoom", d.Child1OwnRoom), // child in its own room
		MinimumChildrenForFreeStay: b.optCount(field+"/freeChildren", d.FreeChildren),
	}
	child := b.amount(field+"/child", d.Child)
	for _, n := range []struct{ name, v string }{
		{"childExcThreshold1", d.ChildExc1}, {"childExcThreshold2", d.ChildExc2}, {"childExcThreshold3", d.ChildExc3},
	} {
		if v := b.amount(field+"/"+n.name, n.v); v != nil && *v != 0 {
			b.ps.add(SeverityError, field+"/"+n.name, n.v, n.name+" has no OPERA Cloud field and is not migrated")
		}
	}
	// V5 child bucket 1-3 prices in the parents' room. Each is sent as rateByAgeBuckets entry n,
	// with the ages of the hotel's cloud bucket n when OPERA Cloud has it, without ages when it
	// does not: not checked against the cloud's buckets (user, 2026-11-26, phase 40i).
	var prices [3]*float64
	for i, v := range []string{d.Child1ParentRoom, d.Child2ParentRoom, d.Child3ParentRoom} {
		prices[i] = b.amount(field+"/child"+strconv.Itoa(i+1)+"RateParentRoom", v)
	}
	if len(buckets) == 0 {
		// No age buckets in the cloud (or not loaded): the child shares the parents' room at
		// extraChildRate.
		a.ExtraChildRate = child
	}
	for i := 0; i < max(len(buckets), len(prices)); i++ {
		var price *float64
		if i < len(prices) {
			price = prices[i]
		}
		if price == nil && i < len(buckets) {
			price = child // V5 `child` fills a cloud bucket the detail gives no price for
		}
		if price == nil {
			continue
		}
		e := RateAgeBucket{RateAmount: price}
		if i < len(buckets) {
			lo, hi := buckets[i][0], buckets[i][1]
			e.MinimumAge, e.MaximumAge = &lo, &hi
		}
		a.RateByAgeBuckets = append(a.RateByAgeBuckets, e)
	}
	if reflect.ValueOf(a).IsZero() {
		return nil
	}
	return &a
}

func (b *builder) rateTarget(x *oxi.RateHeader) string {
	v5 := RateCode(x)
	if v5 == "" {
		b.ps.add(SeverityError, "rateCode", "", "rate has no code")
		return ""
	}
	code, err := RateTargetCode(b.res, v5)
	if err != nil {
		b.ps.add(SeverityError, "rateCode", v5, err.Error())
		return ""
	}
	return code
}

// rateBase resolves the advanced base rate (advBaseRateCode): the orchestrator's code when it
// has one, else hard rule 4.
func (b *builder) rateBase(x *oxi.RateHeader, opt RateOptions) string {
	v5 := trim(x.AdvBaseRateCode)
	if v5 == "" {
		return ""
	}
	if opt.BaseRate != nil {
		if c := opt.BaseRate(v5); c != "" {
			return c
		}
	}
	return b.code(mapRatePlan, "advBaseRateCode", v5, SeverityError)
}

func (b *builder) rateOffset(field string, d oxi.RateDetail) *RateOffset {
	o := &RateOffset{
		Offset:           b.amount(field+"/advBaseAmount", d.AdvBaseAmount),
		FlatOrPercentage: b.fltPct(field+"/advBaseFltPct", d.AdvBaseFltPct),
		ApplyBar:         yes(d.BAR),
	}
	// The BAR fields only mean something when the schedule follows BAR.
	if o.ApplyBar {
		o.BarFlatOrPercentage = b.fltPct(field+"/barFltPct", d.BARFltPct)
		o.BarRounding = b.rounding(field+"/barRounding", d.BARRounding)
	}
	return o
}

func (b *builder) exchangePosting(v string) string {
	if v = strings.ToUpper(trim(v)); v == "" {
		return ""
	}
	if c, ok := rateExchangePosting[v]; ok {
		return c
	}
	b.ps.add(SeverityWarning, "exchangePostingType", v, "exchange posting type not known; left out")
	return ""
}

// fltPct maps V5 FLT / PCT to the F / P of advancedBaseRateOffsetType.
func (b *builder) fltPct(field, v string) string {
	switch v = strings.ToUpper(trim(v)); v {
	case "":
		return ""
	case "FLT":
		return "F"
	case "PCT":
		return "P"
	}
	b.ps.add(SeverityError, field, v, "not FLT or PCT")
	return ""
}

// rounding checks a V5 rounding style; OHIP takes the same letters (U, D, N, C, F).
func (b *builder) rounding(field, v string) string {
	switch v = strings.ToUpper(trim(v)); v {
	case "", "U", "D", "N", "C", "F":
		return v
	}
	b.ps.add(SeverityError, field, v, "rounding not U, D, N, C or F")
	return ""
}

func (b *builder) rateControls(x *oxi.RateHeader) *RateControls {
	var c RateControls
	if sell := (RateSellControls{
		MinimumLengthOfStay: b.optCount("minLos", x.MinLOS), MaximumLengthOfStay: b.optCount("maxLos", x.MaxLOS),
		MinimumOccupancy: b.optCount("minOccupancy", x.MinOccupancy), MaximumOccupancy: b.optCount("maxOccupancy", x.MaxOccupancy),
	}); sell != (RateSellControls{}) {
		c.Sell = &sell
	}
	if y := strings.ToUpper(trim(x.YieldStatus)); y != "" {
		if v, ok := rateYieldable[y]; ok {
			c.Yield = &RateYieldControls{Yieldable: v}
		} else {
			b.ps.add(SeverityWarning, "@yieldStatus", y, "yield status not known; left out")
		}
	}
	if c.Sell == nil && c.Yield == nil {
		return nil
	}
	return &c
}

func rateDistribution(x *oxi.RateHeader) *RateDistribution {
	d := RateDistribution{
		ChannelAllowed: flag(x.GDSAllowed), RateUpdate: flag(x.ChannelRateUpdate),
		RestrictionUpdate: flag(x.ChannelRestriction), RegionalAvailability: flag(x.RegionalAvail),
		MyFidelioUploadAllowed: flag(x.MFNUpload),
	}
	if d == (RateDistribution{}) {
		return nil
	}
	return &d
}

// rateCodes resolves a list of codes, keeping V5 order and dropping repeats.
func (b *builder) rateCodes(file, field string, v5 []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, v := range v5 {
		if c := b.code(file, field, v, SeverityError); c != "" && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

// detailRoomTypes lists the room types of a rate's details, each once, in first-seen order.
func detailRoomTypes(x *oxi.RateHeader) []string {
	var out []string
	seen := map[string]bool{}
	for _, d := range x.Details {
		for _, rt := range d.RoomTypes {
			if rt = trim(rt); rt != "" && !seen[strings.ToUpper(rt)] {
				seen[strings.ToUpper(rt)] = true
				out = append(out, rt)
			}
		}
	}
	return out
}

// roomTransactionCodes gives each room type of the rate plan (cloud codes, as sent in
// roomTypeList) its transaction code (phase 40c, user 2026-11-26): the V5 RateTransactionCode of
// that room type (entityType ROOM_TYPE, both codes mapped as usual), else the header's
// transaction code, so the list is complete and never empty. Retired room types are left out;
// a V5 code for a room class is an error until an export shows one.
func (b *builder) roomTransactionCodes(x *oxi.RateHeader, rooms []string, header string, opt RateOptions) []RateRoomTransactionCode {
	if len(rooms) == 0 {
		return nil
	}
	byRoom := map[string]string{}
	for i, c := range x.TransactionCodes {
		field := "RateTransactionCodes/RateTransactionCode[" + strconv.Itoa(i+1) + "]"
		switch strings.ToUpper(trim(c.EntityType)) {
		case "ROOM_TYPE":
		case "":
			continue
		default:
			b.ps.add(SeverityError, field+"/entityType", trim(c.EntityType), "transaction codes by "+trim(c.EntityType)+" are not migrated: only ROOM_TYPE")
			continue
		}
		live, _ := b.retiredSplit(field+"/entityValue", []string{c.EntityValue}, opt.RetiredRoomTypes)
		if len(live) == 0 {
			continue // a retired room type: not in the rate
		}
		rt := b.code(mapRoomType, field+"/entityValue", live[0], SeverityError)
		tc := b.code(mapTrxCode, field+"/@transactionCode", c.TransactionCode, SeverityError)
		if rt == "" || tc == "" {
			continue // the problem is reported
		}
		if prev, ok := byRoom[rt]; ok && prev != tc {
			b.ps.add(SeverityError, field, trim(c.EntityValue), "room type "+rt+" has two transaction codes ("+prev+", "+tc+")")
			continue
		}
		byRoom[rt] = tc
	}
	var out []RateRoomTransactionCode
	for _, rt := range rooms {
		tc := byRoom[rt]
		if tc == "" {
			tc = header // no V5 code for this room type: the rate's own transaction code
		}
		if tc != "" {
			out = append(out, RateRoomTransactionCode{RoomType: rt, TransactionCode: tc})
		}
	}
	return out
}

// retiredSplit separates the V5 room types the hotel no longer uses (setting retiredRoomTypes,
// phase 40h) from the live ones. A retired code that OPERA Cloud has, or that the mapping maps,
// is an error: a typo in the setting must not drop a room type that is sold.
func (b *builder) retiredSplit(field string, v5 []string, retired []string) (live, gone []string) {
	if len(retired) == 0 {
		return v5, nil
	}
	isRetired := map[string]bool{}
	for _, r := range retired {
		isRetired[strings.ToUpper(trim(r))] = true
	}
	for _, v := range v5 {
		if !isRetired[strings.ToUpper(trim(v))] {
			live = append(live, v)
			continue
		}
		quiet := b.res
		quiet.Seen = nil // a retired code is not offered for mapping
		if c, err := quiet.Code(mapRoomType, trim(v)); err == nil {
			b.ps.add(SeverityError, field, trim(v), "room type "+trim(v)+" is in setting retiredRoomTypes but resolves to "+c+
				" in OPERA Cloud: remove it from the setting or from the mapping")
			continue
		}
		gone = append(gone, trim(v))
	}
	return live, gone
}

// ratePackages resolves the codes of a V5 `packages` list. V5 lists packages and package
// groups together (VPIRH: AI-BPV-OTA is a group in 30 rates), so a code is a package first (one
// the tool makes, else hard rule 4 on PackageProductMapping) and, when it is none, a package
// group (phase 40f, user 2026-11-26; rateGroup). Neither: the package error, saying no group
// was found either.
func (b *builder) ratePackages(field string, v5 []string, opt RateOptions) *RatePackages {
	p := &RatePackages{}
	seen := map[string]bool{}
	add := func(list *[]RatePackageCode, c string) {
		if c != "" && !seen[c] {
			seen[c] = true
			*list = append(*list, RatePackageCode{Code: c})
		}
	}
	quiet := b.res
	quiet.Seen = nil // tried quietly: Map codes lists the code under the file that resolves it
	for _, v := range v5 {
		v = trim(v)
		if v == "" {
			continue
		}
		if opt.Package != nil {
			if c := opt.Package(v); c != "" {
				add(&p.Packages, c)
				continue
			}
		}
		c, err := quiet.Code(mapPackage, v)
		if err == nil {
			b.seen(mapPackage, v)
			add(&p.Packages, c)
			continue
		}
		if errors.Is(err, mapping.ErrUnmapped) && mapping.IsExcluded(mapPackage, v) {
			continue // excluded on purpose (phase 29f): nothing sent, nothing reported
		}
		if g := b.rateGroup(v, opt); g != "" {
			add(&p.PackageGroups, g)
			continue
		}
		b.seen(mapPackage, v)
		b.ps.add(SeverityError, field, v, err.Error()+"; not a package group either (not in these files, the job store, "+
			mapPackageGroup+" or OPERA Cloud)")
	}
	if len(p.Packages) == 0 && len(p.PackageGroups) == 0 {
		return nil
	}
	if p.Packages == nil {
		p.Packages = []RatePackageCode{} // groups only: [] as Oracle's samples send, never null
	}
	return p
}

// rateGroup is the cloud code of the package group a V5 rate package code names, "" when it
// names none: a group of these files or done in the job store (opt.PackageGroup), an explicit
// PackageGroupsMapping entry, or (online, opt.PackageGroupExists) a group OPERA Cloud has.
func (b *builder) rateGroup(v5 string, opt RateOptions) string {
	if opt.PackageGroup != nil {
		if g := opt.PackageGroup(v5); g != "" {
			b.seen(mapPackageGroup, v5)
			return g
		}
	}
	if g, ok := PackageGroupMapped(b.res, v5); ok {
		b.seen(mapPackageGroup, v5)
		return g
	}
	if opt.PackageGroupExists != nil {
		if g, err := PackageGroupTargetCode(b.res, v5); err == nil && opt.PackageGroupExists(g) {
			return g // PackageGroupTargetCode told Seen
		}
	}
	return ""
}

// seen tells the resolver's Seen (Map codes) that a V5 code was looked up in a mapping file.
func (b *builder) seen(file, v5 string) {
	if b.res.Seen != nil {
		b.res.Seen(file, v5)
	}
}

func (b *builder) rateText(field, v string) *RateText {
	if v = trim(v); v == "" {
		return nil
	}
	if n := len([]rune(v)); n > rateMaxText {
		b.ps.add(SeverityError, field, "", "text longer than "+strconv.Itoa(rateMaxText)+" characters")
		return nil
	}
	return &RateText{DefaultText: v}
}

// rateDate checks a V5 date (YYYY-MM-DD); empty is left out.
func (b *builder) rateDate(field, v string) string {
	if trim(v) == "" {
		return ""
	}
	return b.stayDate(field, v, false)
}

// flag reads a V5 flag (1/0, Y/N, YES/NO); absent stays nil so nothing is sent.
func flag(v string) *bool {
	if trim(v) == "" {
		return nil
	}
	return ptr(yes(v))
}
