package transform

import (
	"fmt"
	"slices"
	"strings"

	"oxi2ohip/internal/oxi"
)

// profileRouting resolves the V5 profile routing instructions (phase 31a) to cloud billing
// codes through RoutingCodesMapping, the mapping reservation routing uses. Each code is listed
// once. An unmapped code is an error (hard rule 1). A row with mfInactiveDate is still sent
// (user, 2026-11-21): OHIP has no inactive flag or date on a profile's billing instruction, so
// a warning names the V5 date and the code is active in OPERA Cloud. A row of another V5 resort
// than the profile's own (mfResort) is left out with a warning, as for AR numbers: the run posts
// to one hotel.
func (b *builder) profileRouting(rows []oxi.ProfRouting, resort string) []string {
	var out []string
	for i, r := range rows {
		f := fmt.Sprintf("ProfRoutingInstructions/ProfRoutingInstruction[%d]/@routingCode", i+1)
		if rr := trim(r.Resort); rr != "" && trim(resort) != "" && !strings.EqualFold(rr, trim(resort)) {
			if trim(r.RoutingCode) != "" {
				b.ps.add(SeverityWarning, f, trim(r.RoutingCode), "profile routing code of V5 resort "+rr+" not sent (the profile's resort is "+trim(resort)+")")
			}
			continue
		}
		code := b.code(mapRouting, f, r.RoutingCode, SeverityError)
		if code == "" {
			continue
		}
		if d := trim(r.InactiveDate); d != "" {
			day := d
			if len(day) > 10 {
				day = day[:10]
			}
			b.ps.add(SeverityWarning, f, trim(r.RoutingCode),
				"profile routing code inactive in V5 since "+day+": sent active (OPERA Cloud has no inactive routing code); remove it in OPERA Cloud if needed")
		}
		if !slices.Contains(out, code) {
			out = append(out, code)
		}
	}
	return out
}

// ProfileCashiering is one entry of a profile's cashiering details at a hotel: what
// getCashieringDetails returns and changeProfileCashieringDetails takes back.
type ProfileCashiering struct {
	HotelID       string
	PaymentMethod string
	TaxType       string
	Codes         []string // billing codes of the entry's routing instructions
	AutoPopulate  bool
}

// ProfileRoutingBody is the changeProfileCashieringDetails body: one list entry for the hotel
// holding every billing code, autoPopulateRouting false, hotelId. UAT HRSSG 2026-11-21: OPERA
// keeps one cashiering entry per hotel and the PUT replaces it; with one entry per code (the
// original tool's shape) only the last code stayed.
type ProfileRoutingBody struct {
	List []ProfileCashieringEntry `json:"profileCashieringDetailList"`
}

type ProfileCashieringEntry struct {
	PaymentMethod       *CodeOnly                 `json:"paymentMethod,omitempty"`
	RoutingInstructions ProfileRoutingInstruction `json:"routingInstructions"`
	TaxType             string                    `json:"taxType,omitempty"`
	HotelID             string                    `json:"hotelId"`
}

type ProfileRoutingInstruction struct {
	BillingInstructions []BillingInstruction `json:"billingInstructions"`
	AutoPopulateRouting bool                 `json:"autoPopulateRouting"`
}

// NewProfileRoutingBody builds the PUT body: the hotel's one entry with the codes it already has
// (their payment method, tax type and auto-populate flag kept: the PUT replaces the entry) and
// the codes in add after them.
func NewProfileRoutingBody(hotelID string, existing []ProfileCashiering, add []string) ProfileRoutingBody {
	entry := ProfileCashieringEntry{HotelID: hotelID, RoutingInstructions: ProfileRoutingInstruction{BillingInstructions: []BillingInstruction{}}}
	var codes []string
	for _, e := range existing {
		if e.PaymentMethod != "" && entry.PaymentMethod == nil {
			entry.PaymentMethod = &CodeOnly{Code: e.PaymentMethod}
		}
		if e.TaxType != "" && entry.TaxType == "" {
			entry.TaxType = e.TaxType
		}
		entry.RoutingInstructions.AutoPopulateRouting = entry.RoutingInstructions.AutoPopulateRouting || e.AutoPopulate
		codes = append(codes, e.Codes...)
	}
	for _, c := range append(codes, add...) {
		if !slices.Contains(entry.billingCodes(), c) {
			entry.RoutingInstructions.BillingInstructions = append(entry.RoutingInstructions.BillingInstructions, BillingInstruction{BillingCode: c})
		}
	}
	return ProfileRoutingBody{List: []ProfileCashieringEntry{entry}}
}

func (e ProfileCashieringEntry) billingCodes() []string {
	var out []string
	for _, b := range e.RoutingInstructions.BillingInstructions {
		out = append(out, b.BillingCode)
	}
	return out
}
