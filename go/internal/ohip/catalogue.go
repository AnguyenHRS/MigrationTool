package ohip

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"oxi2ohip/internal/ohip/gen/blkcfg"
	"oxi2ohip/internal/ohip/gen/crmcfg"
	"oxi2ohip/internal/ohip/gen/fofcfg"
	"oxi2ohip/internal/ohip/gen/lov"
	"oxi2ohip/internal/ohip/gen/rsvcfg"
	"oxi2ohip/internal/ohip/gen/rtp"
)

// Reference lists (docs/ohip-operations.md, "Reference data"). Every call here is a GET.
// Note types: the department must be upper case (RESERVATION); UAT answers "Reservation",
// as the original tool sent it, with an empty list (checked on UAT 2026-10-08).
// Only active codes are returned: the generated defaults leave includeInactive unset, and
// a mapping to an inactive code would be rejected when posting anyway.

// ListItem is one code of a cloud reference list. Group is set for preferences only (the
// catalogue sets membership levels' types itself).
type ListItem struct {
	Code        string
	Description string
	Group       string
	// Next is set for block statuses only: the statuses OPERA Cloud's flow allows after this
	// one (nextConfiguredStatusList), in the hotel's order. Nil = the answer holds no flow.
	Next []string
	// Global is set for preferences only: the template preference's Global flag (available at
	// all properties). Nil = the template list does not hold the code.
	Global *bool
	// SellStart and SellEnd are set for GetRatePlans only: the rate's sell period (yyyy-mm-dd).
	SellStart, SellEnd string
}

// packagesLimit is the page size for getPackages, which has no paging parameter. A full
// page is treated as an error so a list is never cut short silently.
const packagesLimit = 5000

// ratePlanPageSize is the page size for getRatePlans.
const ratePlanPageSize = 100

// policyPageSize is the page size for the paged deposit and cancellation policy lists.
const policyPageSize = 200

// GetListOfValues returns a generic list by name (MarketCodes, SourceCodes, ...).
func (c *Client) GetListOfValues(ctx context.Context, name string) ([]ListItem, error) {
	var body lov.ListOfValues
	if err := decode("getListOfValues "+name, &body)(c.lov.GetListOfValues(ctx, lov.GetListOfValuesParamsName(name), nil)); err != nil {
		return nil, err
	}
	return lovItems(body), nil
}

// GetListOfValuesFor returns a generic list filtered by one parameter (getListOfValues with
// parameterName / parameterValue), e.g. the membership levels of one membership type.
func (c *Client) GetListOfValuesFor(ctx context.Context, name, param, value string) ([]ListItem, error) {
	var body lov.ListOfValues
	names, values := []string{param}, []string{value}
	params := &lov.GetListOfValuesParams{ParameterName: &names, ParameterValue: &values}
	if err := decode("getListOfValues "+name, &body)(c.lov.GetListOfValues(ctx, lov.GetListOfValuesParamsName(name), params)); err != nil {
		return nil, err
	}
	return lovItems(body), nil
}

// GetHotelLOV returns one of the hotel-level lists by its operation ID.
func (c *Client) GetHotelLOV(ctx context.Context, operationID string) ([]ListItem, error) {
	h := c.cfg.HotelID
	l := c.lov
	var call func() error
	var body lov.ListOfValues
	d := decode(operationID, &body)
	switch operationID {
	case "getCommissionCodeLOV":
		call = func() error { return d(l.GetCommissionCodeLOV(ctx, h, nil)) }
	case "getBankAccountsLOV":
		call = func() error { return d(l.GetBankAccountsLOV(ctx, h, nil)) }
	case "getInvItemsClassesLOV":
		call = func() error { return d(l.GetInvItemsClassesLOV(ctx, h, nil)) }
	case "getItemCodesLOV":
		call = func() error { return d(l.GetItemCodesLOV(ctx, h, nil)) }
	case "getPaymentMethodsLOV":
		call = func() error { return d(l.GetPaymentMethodsLOV(ctx, h, nil)) }
	case "getPaymentTypesLOV":
		call = func() error { return d(l.GetPaymentTypesLOV(ctx, h, nil)) }
	case "getRateCategoriesLOV":
		call = func() error { return d(l.GetRateCategoriesLOV(ctx, h, nil)) }
	case "getRatePlansLOV":
		call = func() error { return d(l.GetRatePlansLOV(ctx, h, nil)) }
	case "getReservationStatusesHotelLOV":
		call = func() error { return d(l.GetReservationStatusesHotelLOV(ctx, h, nil)) }
	case "getResortRateClassesLOV":
		call = func() error { return d(l.GetResortRateClassesLOV(ctx, h, nil)) }
	case "getRoomTypesLOV":
		call = func() error { return d(l.GetRoomTypesLOV(ctx, h, nil)) }
	case "getRoomsLOV":
		call = func() error { return d(l.GetRoomsLOV(ctx, h, nil)) }
	case "getTransactionCodesLOV":
		call = func() error { return d(l.GetTransactionCodesLOV(ctx, h, nil)) }
	case "getTransportTypesHotelLOV":
		call = func() error { return d(l.GetTransportTypesHotelLOV(ctx, h, nil)) }
	case "getSourceGroupsLOV":
		// The path segment must be N; the original tool sent False and got a 400 every run.
		call = func() error { return d(l.GetSourceGroupsLOV(ctx, h, lov.N, nil)) }
	default:
		return nil, fmt.Errorf("unknown hotel list operation %q", operationID)
	}
	if err := call(); err != nil {
		return nil, err
	}
	return lovItems(body), nil
}

// GetNoteTypes returns the note (comment) types of a department, e.g. Reservation, Profile.
func (c *Client) GetNoteTypes(ctx context.Context, department string) ([]ListItem, error) {
	var body lov.ListOfValues
	if err := decode("getNoteTypesLOV "+department, &body)(c.lov.GetNoteTypesLOV(ctx, department, nil)); err != nil {
		return nil, err
	}
	return lovItems(body), nil
}

func lovItems(body lov.ListOfValues) []ListItem {
	var out []ListItem
	if body.ListOfValues == nil || body.ListOfValues.Items == nil {
		return out
	}
	for _, it := range *body.ListOfValues.Items {
		if it.Active != nil && !*it.Active {
			continue
		}
		out = appendItem(out, it.Code, it.Description, "")
	}
	return out
}

// GetPreferences returns every preference code with its group (crmcfg getPreferences) and
// the Global flag of its template preference (getTemplatePreferences): the hotel list has no
// such flag, and a profile preference posted with another global than the code's is not
// shown in OPERA Cloud.
func (c *Client) GetPreferences(ctx context.Context) ([]ListItem, error) {
	var body crmcfg.HotelPreferences
	if err := decode("getPreferences", &body)(c.crmcfg.GetPreferences(ctx, c.cfg.HotelID, nil)); err != nil {
		return nil, err
	}
	global, err := c.templateGlobals(ctx)
	if err != nil {
		return nil, err
	}
	var out []ListItem
	if body.HotelPreferences != nil {
		for _, p := range *body.HotelPreferences {
			group := deref(p.PreferenceGroup)
			n := len(out)
			out = appendItem(out, p.Code, p.Description, group)
			if len(out) > n {
				out[n].Global = lookupGlobal(global, group, out[n].Code)
			}
		}
	}
	return out, nil
}

// templateGlobals reads the template preferences' Global flags, keyed "GROUP|CODE", and
// "|CODE" for a template preference without a group.
func (c *Client) templateGlobals(ctx context.Context) (map[string]bool, error) {
	var body crmcfg.TemplatePreferences
	if err := decode("getTemplatePreferences", &body)(c.crmcfg.GetTemplatePreferences(ctx, nil)); err != nil {
		return nil, err
	}
	out := map[string]bool{}
	if body.TemplatePreferences == nil {
		return out, nil
	}
	for _, t := range *body.TemplatePreferences {
		if t.Global == nil || deref(t.Code) == "" {
			continue
		}
		out[deref(t.PreferenceGroup)+"|"+deref(t.Code)] = *t.Global
	}
	return out, nil
}

// lookupGlobal finds a preference's flag by group and code, then by code alone when the
// template preference has no group. Nil = not known.
func lookupGlobal(global map[string]bool, group, code string) *bool {
	if g, ok := global[group+"|"+code]; ok {
		return &g
	}
	if g, ok := global["|"+code]; ok {
		return &g
	}
	return nil
}

// GetProfileRestrictionReasons returns the profile restriction reason codes.
func (c *Client) GetProfileRestrictionReasons(ctx context.Context) ([]ListItem, error) {
	var body crmcfg.ProfileRestrictionReasonsDetails
	if err := decode("getProfileRestrictionReasons", &body)(c.crmcfg.GetProfileRestrictionReasons(ctx, nil)); err != nil {
		return nil, err
	}
	var out []ListItem
	if body.ProfileRestrictionReasons != nil {
		for _, r := range *body.ProfileRestrictionReasons {
			var desc *string
			if r.Description != nil {
				desc = r.Description.DefaultText
			}
			out = appendItem(out, r.Code, desc, "")
		}
	}
	return out, nil
}

// GetKeywordTypes returns the profile keyword types (crmcfg getKeywordTypes; phase 17e).
func (c *Client) GetKeywordTypes(ctx context.Context) ([]ListItem, error) {
	var body crmcfg.KeywordTypesDetails
	if err := decode("getKeywordTypes", &body)(c.crmcfg.GetKeywordTypes(ctx, nil)); err != nil {
		return nil, err
	}
	var out []ListItem
	if body.KeywordTypes != nil {
		for _, k := range *body.KeywordTypes {
			var desc *string
			if k.Description != nil {
				desc = k.Description.DefaultText
			}
			out = appendItem(out, k.Code, desc, "")
		}
	}
	return out, nil
}

// GetAlertCodes returns the hotel's alert codes.
func (c *Client) GetAlertCodes(ctx context.Context) ([]ListItem, error) {
	var body rsvcfg.AlertCodes
	if err := decode("getAlertCodes", &body)(c.rsvcfg.GetAlertCodes(ctx, c.cfg.HotelID, nil)); err != nil {
		return nil, err
	}
	var out []ListItem
	if body.Alerts != nil {
		for _, a := range *body.Alerts {
			out = appendItem(out, a.Code, a.Description, "")
		}
	}
	return out, nil
}

// policyPage is the part of a getDepositPolicy / getCancellationPolicy page we read. The
// generated types cannot be used: UAT sends deadline dates as "2023-02-17 16:00:00.0", not
// the RFC 3339 the spec declares, so decoding the full type fails. Field names are the
// spec's (DepositPolicyDetails, CancellationPolicyDetails in rsvcfg.json).
type policyPage struct {
	HasMore  *bool `json:"hasMore"`
	Policies []struct {
		Deposit []policyCode `json:"depositPolicy"`
		Cancel  []policyCode `json:"cancelPenaltyConfig"`
	}
}

type policyCode struct {
	PolicyCode         *string `json:"policyCode"`
	Description        *string `json:"description"`
	PenaltyDescription *string `json:"penaltyDescription"`
	Inactive           *bool   `json:"inactive"`
}

// GetDepositPolicies returns the hotel's deposit policy codes, all pages.
func (c *Client) GetDepositPolicies(ctx context.Context) ([]ListItem, error) {
	return c.policies(ctx, "getDepositPolicy", func(page int) (*http.Response, error) {
		return c.rsvcfg.GetDepositPolicy(ctx, &rsvcfg.GetDepositPolicyParams{Limit: ptr(policyPageSize), PageNumber: ptr(page), HotelIds: &[]string{c.cfg.HotelID}})
	}, func(raw json.RawMessage) (policyPage, error) {
		var body struct {
			DepositPolicies struct {
				HasMore  *bool             `json:"hasMore"`
				Policies []json.RawMessage `json:"depositPolicies"`
			} `json:"depositPolicies"`
		}
		return toPage(raw, &body, &body.DepositPolicies.HasMore, &body.DepositPolicies.Policies)
	})
}

// GetCancellationPolicies returns the hotel's cancellation policy codes, all pages.
func (c *Client) GetCancellationPolicies(ctx context.Context) ([]ListItem, error) {
	return c.policies(ctx, "getCancellationPolicy", func(page int) (*http.Response, error) {
		return c.rsvcfg.GetCancellationPolicy(ctx, &rsvcfg.GetCancellationPolicyParams{Limit: ptr(policyPageSize), PageNumber: ptr(page), HotelIds: &[]string{c.cfg.HotelID}})
	}, func(raw json.RawMessage) (policyPage, error) {
		var body struct {
			CancelPenalties struct {
				HasMore  *bool             `json:"hasMore"`
				Policies []json.RawMessage `json:"cancelPenalties"`
			} `json:"cancelPenalties"`
		}
		return toPage(raw, &body, &body.CancelPenalties.HasMore, &body.CancelPenalties.Policies)
	})
}

// toPage decodes raw into body, then each hotel entry into the policy lists.
func toPage(raw json.RawMessage, body any, hasMore **bool, hotels *[]json.RawMessage) (policyPage, error) {
	var p policyPage
	if err := json.Unmarshal(raw, body); err != nil {
		return p, err
	}
	p.HasMore = *hasMore
	for _, h := range *hotels {
		var entry struct {
			Deposit []policyCode `json:"depositPolicy"`
			Cancel  []policyCode `json:"cancelPenaltyConfig"`
		}
		if err := json.Unmarshal(h, &entry); err != nil {
			return p, err
		}
		p.Policies = append(p.Policies, entry)
	}
	return p, nil
}

// policies reads every page of a policy list; inactive policies are skipped.
func (c *Client) policies(ctx context.Context, op string, get func(page int) (*http.Response, error), parse func(json.RawMessage) (policyPage, error)) ([]ListItem, error) {
	var out []ListItem
	for page := 1; page <= 1000; page++ {
		var raw json.RawMessage
		if err := decode(op, &raw)(get(page)); err != nil {
			return nil, err
		}
		p, err := parse(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: decode response: %w", op, err)
		}
		for _, h := range p.Policies {
			for _, pc := range append(h.Deposit, h.Cancel...) {
				if pc.Inactive != nil && *pc.Inactive {
					continue
				}
				desc := pc.Description
				if desc == nil {
					desc = pc.PenaltyDescription
				}
				out = appendItem(out, pc.PolicyCode, desc, "")
			}
		}
		if p.HasMore == nil || !*p.HasMore {
			return out, nil
		}
	}
	return nil, fmt.Errorf("%s: more than 1000 pages", op)
}

// GetPackages returns the hotel's package codes.
func (c *Client) GetPackages(ctx context.Context) ([]ListItem, error) {
	params := &rtp.GetPackagesParams{Limit: ptr(packagesLimit), HotelId: &[]string{c.cfg.HotelID}}
	var body rtp.PackagesInfo
	if err := decode("getPackages", &body)(c.rtp.GetPackages(ctx, params)); err != nil {
		return nil, err
	}
	var out []ListItem
	pl := body.PackageCodesList
	if pl == nil || pl.PackageCodes == nil {
		return out, nil
	}
	if pl.HasMore != nil && *pl.HasMore {
		return nil, fmt.Errorf("getPackages: more than %d packages; the list would be incomplete", packagesLimit)
	}
	for _, h := range *pl.PackageCodes {
		if h.PackageCodeInfo != nil {
			for _, p := range *h.PackageCodeInfo {
				out = appendItem(out, p.Code, p.Description, "")
			}
		}
		if h.PackageCodeShortInfo != nil {
			for _, p := range *h.PackageCodeShortInfo {
				out = appendItem(out, p.Code, nil, "")
			}
		}
	}
	return out, nil
}

// GetRatePlans returns every rate plan of the hotel with its sell period, also the ones that are
// not on sale on the business date, which getRatePlansLOV leaves out (phase 61a). They come only
// with includeInactive=true. Paging follows hasMore and the next offset of the answer: an offset
// past the end returns the last page again (UAT HRSSG 2026-12-22). A list shorter than
// totalResults is an error, so a missing rate is never taken for one that does not exist.
func (c *Client) GetRatePlans(ctx context.Context) ([]ListItem, error) {
	const op = "getRatePlans"
	var out []ListItem
	seen := map[string]bool{}
	offset := 0
	for page := 1; page <= 1000; page++ {
		at := offset
		params := &rtp.GetRatePlansParams{HotelId: []string{c.cfg.HotelID}, IncludeInactive: ptr(true), Limit: ptr(ratePlanPageSize), Offset: &at}
		// Own struct: the generated one is strict about dates and enum values this does not need.
		var body struct {
			List struct {
				HasMore      bool `json:"hasMore"`
				Offset       *int `json:"offset"`
				TotalResults *int `json:"totalResults"`
				Rates        []struct {
					Code    string `json:"ratePlanCode"`
					Primary struct {
						Description struct {
							Text string `json:"defaultText"`
						} `json:"description"`
						Start string `json:"startSellDate"`
						End   string `json:"endSellDate"`
					} `json:"primaryDetails"`
				} `json:"ratePlanShortInfo"`
			} `json:"ratePlanShortInfoList"`
		}
		if err := decode(op, &body)(c.rtp.GetRatePlans(ctx, params)); err != nil {
			return nil, err
		}
		for _, r := range body.List.Rates {
			if r.Code == "" || seen[r.Code] {
				continue
			}
			seen[r.Code] = true
			out = append(out, ListItem{Code: r.Code, Description: r.Primary.Description.Text, SellStart: r.Primary.Start, SellEnd: r.Primary.End})
		}
		if !body.List.HasMore {
			if t := body.List.TotalResults; t != nil && len(out) < *t {
				return nil, fmt.Errorf("%s: %d of %d rates read; the list would be incomplete", op, len(out), *t)
			}
			return out, nil
		}
		offset += len(body.List.Rates)
		if n := body.List.Offset; n != nil {
			offset = *n
		}
		if offset <= at {
			return nil, fmt.Errorf("%s: the next page does not follow offset %d; the list would be incomplete", op, at)
		}
	}
	return nil, fmt.Errorf("%s: more than 1000 pages", op)
}

// GetCashier looks up one cashier by ID (getCashiers, active only). getListOfValues Cashiers
// lists only cashiers attached to a user, so an interface cashier (PDXSIN-PRD 9997) is found
// only here (decisions.md 2026-11-30). A cashier reserved for another hotel does not count.
// Description is the cashier's name and, when OPERA Cloud gives it, its type.
func (c *Client) GetCashier(ctx context.Context, id int) (ListItem, bool, error) {
	inactive := false
	params := &fofcfg.GetCashiersParams{CashierIDs: []float32{float32(id)}, IncludeInactive: &inactive}
	var body fofcfg.CashiersDetails
	if err := decode("getCashiers", &body)(c.fofcfg.GetCashiers(ctx, params)); err != nil {
		return ListItem{}, false, err
	}
	if body.Cashiers == nil {
		return ListItem{}, false, nil
	}
	for _, k := range *body.Cashiers {
		if k.CashierId == nil || int(*k.CashierId) != id || (k.Inactive != nil && *k.Inactive) {
			continue
		}
		if r := deref(k.ReservedResort); r != "" && !strings.EqualFold(r, c.cfg.HotelID) {
			continue
		}
		desc := deref(k.Name)
		if k.CashierType != nil && *k.CashierType != "" {
			desc = strings.TrimSpace(desc + " (" + string(*k.CashierType) + ")")
		}
		return ListItem{Code: strconv.Itoa(id), Description: desc}, true, nil
	}
	return ListItem{}, false, nil
}

// GetRevenueBucketTypes returns the hotel's revenue bucket type codes.
func (c *Client) GetRevenueBucketTypes(ctx context.Context) ([]ListItem, error) {
	params := &fofcfg.GetRevenueBucketTypesParams{HotelIds: []string{c.cfg.HotelID}}
	var body fofcfg.RevenueBucketTypes
	if err := decode("getRevenueBucketTypes", &body)(c.fofcfg.GetRevenueBucketTypes(ctx, params)); err != nil {
		return nil, err
	}
	var out []ListItem
	if body.RevenueBucketTypes != nil {
		for _, b := range *body.RevenueBucketTypes {
			out = appendItem(out, b.Code, b.Description, "")
		}
	}
	return out, nil
}

// GetBlockRateOverrideReasons returns the block rate override reason codes.
func (c *Client) GetBlockRateOverrideReasons(ctx context.Context) ([]ListItem, error) {
	var body blkcfg.BlockRateOverrideReasonsDetails
	if err := decode("getBlockRateOverrideReasons", &body)(c.blkcfg.GetBlockRateOverrideReasons(ctx, nil)); err != nil {
		return nil, err
	}
	var out []ListItem
	if body.BlockRateOverrideReasons != nil {
		for _, r := range *body.BlockRateOverrideReasons {
			var desc *string
			if r.Description != nil {
				desc = r.Description.DefaultText
			}
			out = appendItem(out, r.Code, desc, "")
		}
	}
	return out, nil
}

// GetBlockCancellationReasons returns the block cancellation reason codes (phase 59g): the
// reason sent with a block cancelled, lost or refused in V5 after the load.
func (c *Client) GetBlockCancellationReasons(ctx context.Context) ([]ListItem, error) {
	var body blkcfg.BlockCancellationReasonsDetails
	if err := decode("getBlockCancellationReasons", &body)(c.blkcfg.GetBlockCancellationReasons(ctx, nil)); err != nil {
		return nil, err
	}
	var out []ListItem
	if body.BlockCancellationReasons != nil {
		for _, r := range *body.BlockCancellationReasons {
			var desc *string
			if r.Description != nil {
				desc = r.Description.DefaultText
			}
			out = appendItem(out, r.Code, desc, "")
		}
	}
	return out, nil
}

// GetBlockStatusCodes returns the block status codes (master list of getNextBlockStatusCodes).
// Group holds the status's room status type as configured for the chain (DeductInv, Actual,
// NonDeductInv, Inquiry, ...): the availability balance (phase 20g2) reads from it which blocks
// take rooms from availability (UAT HRSSG 2026-11-09: DEF DeductInv, ACT Actual, the rest not).
func (c *Client) GetBlockStatusCodes(ctx context.Context) ([]ListItem, error) {
	var body blkcfg.NextBlockStatusCodeDetails
	if err := decode("getNextBlockStatusCodes", &body)(c.blkcfg.GetNextBlockStatusCodes(ctx, nil)); err != nil {
		return nil, err
	}
	next := blockStatusFlow(body.NextBlockStatusCodeList)
	var out []ListItem
	if body.BlockStatusCodeMasterList != nil {
		for _, s := range *body.BlockStatusCodeMasterList {
			if s.Status != nil {
				group := ""
				if s.RoomStatusType != nil {
					group = string(*s.RoomStatusType)
				}
				n := len(out)
				out = appendItem(out, s.Status.Code, s.Status.Description, group)
				if len(out) > n && next != nil {
					out[n].Next = next[out[n].Code] // none: the status ends the flow
				}
			}
		}
	}
	return out, nil
}

// blockStatusFlow reads the configured next statuses of each status, in the order OPERA Cloud
// gives them. nil when the answer holds no flow at all (then nothing is known, which is not
// the same as every status being an end).
func blockStatusFlow(list *blkcfg.NextBlockStatusCodeListType) map[string][]string {
	if list == nil || len(*list) == 0 {
		return nil
	}
	out := map[string][]string{}
	for _, st := range *list {
		if st.Status == nil || *st.Status == "" || st.NextConfiguredStatusList == nil {
			continue
		}
		infos := append([]blkcfg.NextBlockStatusCodeInfoType(nil), *st.NextConfiguredStatusList...)
		sort.SliceStable(infos, func(i, j int) bool { return orderOf(infos[i]) < orderOf(infos[j]) })
		for _, in := range infos {
			if in.Status != nil && *in.Status != "" {
				out[*st.Status] = append(out[*st.Status], *in.Status)
			}
		}
	}
	return out
}

func orderOf(in blkcfg.NextBlockStatusCodeInfoType) int {
	if in.Order == nil {
		return 0
	}
	return *in.Order
}

// appendItem skips entries without a code; an empty code can never be a mapping target.
func appendItem(out []ListItem, code, desc *string, group string) []ListItem {
	if code == nil || *code == "" {
		return out
	}
	return append(out, ListItem{Code: *code, Description: deref(desc), Group: group})
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func ptr[T any](v T) *T { return &v }
