package catalogue

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/progress"
)

// Item is one code of a cloud list. Group is set for preferences (their group) and membership
// levels (their membership type) only.
type Item struct {
	Code        string `json:"code"`
	Description string `json:"description"`
	Group       string `json:"group,omitempty"`
	// Next is set for block statuses when OPERA Cloud gave the flow: the statuses allowed after
	// this one, in the hotel's order. Phase 28a.
	Next []string `json:"next,omitempty"`
	// Global is set for preferences when OPERA Cloud's template preference gave it: the code is
	// available at all properties, so a profile preference must be posted with global true.
	// Nil = not known (a snapshot written before the flag was read, or no template preference).
	Global *bool `json:"global,omitempty"`
	// SellStart and SellEnd are the sell period of a rate in ratePlansNotOnSale (yyyy-mm-dd).
	SellStart string `json:"sellStart,omitempty"`
	SellEnd   string `json:"sellEnd,omitempty"`
}

// SellPeriod is the rate's sell period as text, "" when OPERA Cloud gave no dates.
func (i Item) SellPeriod() string {
	switch {
	case i.SellStart != "" && i.SellEnd != "":
		return "sell period " + i.SellStart + " to " + i.SellEnd
	case i.SellStart != "":
		return "sell period from " + i.SellStart
	case i.SellEnd != "":
		return "sell period to " + i.SellEnd
	}
	return ""
}

// Catalogue holds the cloud lists of one run. It is never changed after Fetch or Read, so
// it is safe to share between workers.
type Catalogue struct {
	lists   map[string][]Item          // sorted by group, code
	index   map[string]map[string]bool // list -> code -> present
	prefs   map[string][]string        // preference code -> groups
	globals map[string]bool            // "GROUP|CODE" -> Global flag, for the preferences that have one
	levels  map[string]map[string]bool // membership type -> its levels (empty: not known)
	offSale map[string]Item            // rate code -> the rate, for rates that exist but are not on sale
	sources map[string]string          // list -> SourceCloud or SourceMapping
}

// Where a list came from. A snapshot built by FromMapping is marked so nobody mistakes it
// for what a cloud returned.
const (
	SourceCloud   = "cloud"
	SourceMapping = "mapping"
)

// fetchers lists every cloud list and the call that loads it.
var fetchers = []struct {
	list  string
	fetch func(*ohip.Client, context.Context) ([]ohip.ListItem, error)
}{
	{ListAddressTypes, generic("AddressTypes")},
	{ListBankAccounts, hotelLOV("getBankAccountsLOV")}, // commission bank accounts (phase 17m)
	{ListAlertCodes, (*ohip.Client).GetAlertCodes},
	{ListBlockOwners, generic("BlockOwners")},
	{ListBlockCancellationReasons, (*ohip.Client).GetBlockCancellationReasons}, // phase 59g
	{ListBlockRateOverrideReasons, (*ohip.Client).GetBlockRateOverrideReasons},
	{ListBlockStatuses, (*ohip.Client).GetBlockStatusCodes},
	{ListCancellationPolicies, (*ohip.Client).GetCancellationPolicies},
	{ListCancellationReasons, generic("CancellationReasons")},
	{ListCommissionCodes, hotelLOV("getCommissionCodeLOV")},
	{ListCommunicationTypeEmail, generic("CommunicationTypeEmail")},
	// Departments without a parameter are another property's (ORS on UAT, x-hotelid is not
	// used); HotelCode gives the hotel's own (probe on UAT HRSSG 2026-11-29).
	{ListDepartments, genericOfHotel("Departments", "HotelCode")},
	{ListDepositPolicies, (*ohip.Client).GetDepositPolicies},
	{ListDiscountReasons, generic("DiscountReasons")}, // phase 43b
	{ListGuaranteeCodes, generic("GuaranteeCodes")},
	{ListIdentificationTypes, generic("IdentificationTypes")},
	{ListInvItemsClasses, hotelLOV("getInvItemsClassesLOV")},
	{ListItemCodes, (*ohip.Client).GetItemCodes},       // item codes, not the LOV's item IDs (decisions.md 2026-10-26)
	{ListKeywordTypes, (*ohip.Client).GetKeywordTypes}, // phase 17e
	{ListLanguageCodes, generic("LanguageCodes")},
	{ListMarketCodes, generic("MarketCodes")},
	{ListMembershipLevels, generic("MembershipLevels")}, // and per type, see levelsPerType
	{ListMembershipTypes, generic("MembershipTypes")},
	// Profile note types (phase 17f): department ACCOUNT, plus CONTACT where PDXSIN-PRD keeps
	// its guest note types such as BKG (user, 2026-12-01).
	{ListNoteTypesProfile, noteTypes("ACCOUNT", "CONTACT")},
	{ListNoteTypesReservation, noteTypes("RESERVATION")},
	// Reservation comment locations (notificationLocation: CASHIER, GENERAL, IN HOUSE,
	// RESERVATION; phase 24c). The list named NotificationAreas holds other values.
	{ListNoteLocationsReservation, generic("ReservationNoteTypes")},
	{ListNoteTypesBlock, noteTypes("BOOKING")},           // block note types (phase 24c; BLOCK is empty on UAT)
	{ListOutOfOrderReasons, generic("OOSReasonsConfig")}, // phase 16b; rmcfg getOutOfOrderServiceReasons is not generated
	{ListPackages, (*ohip.Client).GetPackages},
	{ListPaymentMethods, hotelLOV("getPaymentMethodsLOV")},
	{ListPaymentTypes, hotelLOV("getPaymentTypesLOV")},
	{ListPhoneTypes, generic("PhoneTypes")},
	{ListPreferences, (*ohip.Client).GetPreferences},
	{ListProfileRestrictionReasons, (*ohip.Client).GetProfileRestrictionReasons},
	{ListRateCategories, hotelLOV("getRateCategoriesLOV")},
	{ListRelationshipPairs, (*ohip.Client).GetRelationshipPairs}, // phase 17s
	{ListRateClasses, hotelLOV("getResortRateClassesLOV")},
	{ListRatePlans, hotelLOV("getRatePlansLOV")},
	{ListRatePlansNotOnSale, (*ohip.Client).GetRatePlans}, // phase 61a: every rate; Fetch takes out the ones on sale
	{ListReservationStatuses, hotelLOV("getReservationStatusesHotelLOV")},
	{ListRevenueBucketCodes, (*ohip.Client).GetProfileRevenueBuckets},
	{ListRevenueBucketTypes, (*ohip.Client).GetRevenueBucketTypes},
	{ListRooms, hotelLOV("getRoomsLOV")},
	{ListRoomTypes, hotelLOV("getRoomTypesLOV")},
	{ListSourceCodes, generic("SourceCodes")},
	{ListSourceGroups, hotelLOV("getSourceGroupsLOV")},
	{ListTransactionCodes, hotelLOV("getTransactionCodesLOV")},
	{ListTransportTypes, hotelLOV("getTransportTypesHotelLOV")},
	{ListVIPStatuses, generic("VIPStatuses")},
}

func generic(name string) func(*ohip.Client, context.Context) ([]ohip.ListItem, error) {
	return func(c *ohip.Client, ctx context.Context) ([]ohip.ListItem, error) {
		return c.GetListOfValues(ctx, name)
	}
}

// genericOfHotel reads a generic list filtered to the run's hotel (parameterName = param,
// parameterValue = the hotel ID), for the lists OPERA Cloud keeps per property.
func genericOfHotel(name, param string) func(*ohip.Client, context.Context) ([]ohip.ListItem, error) {
	return func(c *ohip.Client, ctx context.Context) ([]ohip.ListItem, error) {
		return c.GetListOfValuesFor(ctx, name, param, c.HotelID())
	}
}

// levelWorkers bounds the parallel level reads (one per membership type, about 70 on UAT),
// so an online validate does not wait for them one by one.
const levelWorkers = 8

// levelsPerType reads the levels of every membership type: OPERA Cloud keeps levels per type
// and refuses a level of another type (CRM00076, UAT profile 1652218, 2026-10-23), which the
// plain list cannot show. Levels of the plain list that no type returned are kept without a
// type, so the same-code rule sees every level as before.
func levelsPerType(ctx context.Context, c *ohip.Client, all, types []Item) ([]Item, error) {
	perType := make([][]ohip.ListItem, len(types))
	errs := make([]error, len(types))
	sem := make(chan struct{}, levelWorkers)
	var wg sync.WaitGroup
	for i, t := range types {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			perType[i], errs[i] = c.GetListOfValuesFor(ctx, "MembershipLevels", "MembershipType", t.Code)
		}()
	}
	wg.Wait()
	var out []Item
	typed := map[string]bool{}
	for i, t := range types {
		if errs[i] != nil {
			return nil, fmt.Errorf("levels of membership type %s: %w", t.Code, errs[i])
		}
		for _, l := range perType[i] {
			out = append(out, Item{Code: l.Code, Description: l.Description, Group: t.Code})
			typed[l.Code] = true
		}
	}
	for _, l := range all {
		if !typed[l.Code] {
			out = append(out, l)
		}
	}
	return out, nil
}

func hotelLOV(op string) func(*ohip.Client, context.Context) ([]ohip.ListItem, error) {
	return func(c *ohip.Client, ctx context.Context) ([]ohip.ListItem, error) { return c.GetHotelLOV(ctx, op) }
}

// noteTypes reads the note types of one or more note departments, a code listed in several
// departments once (the first department's description kept).
func noteTypes(depts ...string) func(*ohip.Client, context.Context) ([]ohip.ListItem, error) {
	return func(c *ohip.Client, ctx context.Context) ([]ohip.ListItem, error) {
		var out []ohip.ListItem
		seen := map[string]bool{}
		for _, d := range depts {
			items, err := c.GetNoteTypes(ctx, d)
			if err != nil {
				return nil, err
			}
			out = mergeNoteTypes(out, seen, items)
		}
		return out, nil
	}
}

// mergeNoteTypes appends the items whose code is not seen yet.
func mergeNoteTypes(out []ohip.ListItem, seen map[string]bool, items []ohip.ListItem) []ohip.ListItem {
	for _, it := range items {
		if !seen[it.Code] {
			seen[it.Code] = true
			out = append(out, it)
		}
	}
	return out
}

// ListNames returns the names of all stored lists (one snapshot file each), sorted.
// preferenceGroups has no fetcher: Fetch derives it from the preferences' groups.
func ListNames() []string {
	out := []string{ListPreferenceGroups}
	for _, f := range fetchers {
		out = append(out, f.list)
	}
	sort.Strings(out)
	return out
}

// Fetch loads every list once. One failing list fails the whole fetch: a catalogue with a
// gap would turn valid codes into "missing in the cloud".
func Fetch(ctx context.Context, c *ohip.Client) (*Catalogue, error) {
	lists := map[string][]Item{}
	total := len(fetchers) + 1 // the membership levels per type come last
	for i, f := range fetchers {
		items, err := f.fetch(c, ctx)
		if err != nil {
			return nil, fmt.Errorf("catalogue %s: %w", f.list, err)
		}
		conv := make([]Item, 0, len(items))
		for _, it := range items {
			conv = append(conv, Item{Code: it.Code, Description: it.Description, Group: it.Group, Next: it.Next, Global: it.Global, SellStart: it.SellStart, SellEnd: it.SellEnd})
		}
		lists[f.list] = conv
		progress.Report(ctx, progress.Lists, i+1, total)
	}
	levels, err := levelsPerType(ctx, c, lists[ListMembershipLevels], lists[ListMembershipTypes])
	if err != nil {
		return nil, fmt.Errorf("catalogue %s: %w", ListMembershipLevels, err)
	}
	progress.Report(ctx, progress.Lists, total, total)
	lists[ListMembershipLevels] = levels
	lists[ListRatePlansNotOnSale] = without(lists[ListRatePlansNotOnSale], lists[ListRatePlans])
	seen := map[string]bool{}
	for _, it := range lists[ListPreferences] {
		if it.Group != "" && !seen[it.Group] {
			seen[it.Group] = true
			lists[ListPreferenceGroups] = append(lists[ListPreferenceGroups], Item{Code: it.Group})
		}
	}
	sources := map[string]string{}
	for _, name := range ListNames() {
		sources[name] = SourceCloud
	}
	return build(lists, sources), nil
}

// without returns the items whose code is not in taken.
func without(items, taken []Item) []Item {
	in := map[string]bool{}
	for _, it := range taken {
		in[it.Code] = true
	}
	out := []Item{}
	for _, it := range items {
		if !in[it.Code] {
			out = append(out, it)
		}
	}
	return out
}

// build sorts and indexes the lists and records each preference code's groups.
func build(lists map[string][]Item, sources map[string]string) *Catalogue {
	c := &Catalogue{lists: map[string][]Item{}, index: map[string]map[string]bool{}, prefs: map[string][]string{}, globals: map[string]bool{}, levels: map[string]map[string]bool{}, offSale: map[string]Item{}, sources: sources}
	for name, items := range lists {
		c.lists[name] = dedupe(items)
		idx := map[string]bool{}
		for _, it := range c.lists[name] {
			idx[it.Code] = true
		}
		c.index[name] = idx
	}
	for _, it := range c.lists[ListRatePlansNotOnSale] {
		if !c.Has(ListRatePlans, it.Code) { // on sale wins
			c.offSale[it.Code] = it
		}
	}
	// Each preference also as GROUP|CODE, the keys of HotelPreferencesPairMapping. Derived here,
	// so a snapshot written before the pair file existed has them too.
	var pairs []Item
	pairIdx := map[string]bool{}
	for _, it := range c.lists[ListPreferences] {
		if it.Group != "" {
			c.prefs[it.Code] = append(c.prefs[it.Code], it.Group)
			key := PreferencePair(it.Group, it.Code)
			pairs = append(pairs, Item{Code: key, Description: it.Description, Group: it.Group, Global: it.Global})
			pairIdx[key] = true
			if it.Global != nil {
				c.globals[key] = *it.Global
			}
		}
	}
	if len(pairs) > 0 {
		c.lists[ListPreferencePairs], c.index[ListPreferencePairs] = pairs, pairIdx
	}
	// Each code of either side of a relationship pair, the cloud codes of
	// ProfileRelationshipsMapping. Derived, never stored.
	var rels []Item
	relIdx := map[string]bool{}
	for _, p := range c.RelationshipPairs() {
		for _, it := range []Item{{Code: p.FromCode, Description: p.FromDescription}, {Code: p.ToCode, Description: p.ToDescription}} {
			if !relIdx[it.Code] {
				relIdx[it.Code] = true
				rels = append(rels, it)
			}
		}
	}
	if len(rels) > 0 {
		c.lists[ListRelationships], c.index[ListRelationships] = dedupe(rels), relIdx
	}
	for _, it := range c.lists[ListMembershipLevels] {
		if it.Group != "" {
			if c.levels[it.Group] == nil {
				c.levels[it.Group] = map[string]bool{}
			}
			c.levels[it.Group][it.Code] = true
		}
	}
	return c
}

// BlockStatusType is the room status type OPERA Cloud configures for a block status code
// (DeductInv, Actual, NonDeductInv, Inquiry, ...); "" when the snapshot does not hold it (a
// snapshot written before phase 20g2, or a status not in the list).
func (c *Catalogue) BlockStatusType(code string) string {
	for _, it := range c.lists[ListBlockStatuses] {
		if it.Code == code {
			return it.Group
		}
	}
	return ""
}

// BlockStatusFlow is OPERA Cloud's block status flow: each status with the statuses allowed
// after it (a status that ends the flow has none). nil when no status has a next status: the
// snapshot was written before phase 28a or the cloud's answer had no flow, so nothing is
// known and the caller keeps the single hop from the start status.
func (c *Catalogue) BlockStatusFlow() map[string][]string {
	flow := map[string][]string{}
	known := false
	for _, it := range c.lists[ListBlockStatuses] {
		flow[it.Code] = it.Next
		known = known || len(it.Next) > 0
	}
	if !known {
		return nil
	}
	return flow
}

// Source tells where a list came from (SourceCloud or SourceMapping).
func (c *Catalogue) Source(list string) string { return c.sources[list] }

func dedupe(items []Item) []Item {
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Group != items[j].Group {
			return items[i].Group < items[j].Group
		}
		return items[i].Code < items[j].Code
	})
	out := items[:0:0]
	for i, it := range items {
		if i > 0 && it.Group == items[i-1].Group && it.Code == items[i-1].Code {
			continue
		}
		out = append(out, it)
	}
	return out
}

// Has reports whether code is in the named list.
func (c *Catalogue) Has(list, code string) bool { return c.index[list][code] }

// Len is the number of codes in a list.
func (c *Catalogue) Len(list string) int { return len(c.index[list]) }

// MembershipLevels returns the levels of a membership type (sorted). known is false when the
// catalogue has no levels per type (an older snapshot, the reference catalogue): then nothing
// can be checked. A known catalogue without the type returns no levels.
func (c *Catalogue) MembershipLevels(membershipType string) (levels []string, known bool) {
	if len(c.levels) == 0 {
		return nil, false
	}
	for l := range c.levels[membershipType] {
		levels = append(levels, l)
	}
	sort.Strings(levels)
	return levels, true
}

// RelationshipPair is one configured profile link: the relation code and description on each
// side and the profile type of each side (COMPANY, TRAVEL_AGENT, S = source, D = individual).
type RelationshipPair struct {
	FromType, FromCode, FromDescription string
	ToType, ToCode, ToDescription       string
}

// RelationshipPairs returns the configured profile links, in list order (nil when the
// catalogue lacks the list, e.g. an older snapshot).
func (c *Catalogue) RelationshipPairs() []RelationshipPair {
	var out []RelationshipPair
	for _, it := range c.lists[ListRelationshipPairs] {
		k := strings.Split(it.Code, "|")
		if len(k) != 4 {
			continue
		}
		from, to, _ := strings.Cut(it.Description, "|")
		out = append(out, RelationshipPair{FromType: k[0], FromCode: k[1], FromDescription: from, ToType: k[2], ToCode: k[3], ToDescription: to})
	}
	return out
}

// PreferenceGlobal returns OPERA Cloud's Global flag for a preference (group and code). known
// is false when the catalogue does not hold the flag: a code not in the list, a code without a
// template preference, or a snapshot written before the flags were read (see
// PreferenceGlobalsLoaded).
func (c *Catalogue) PreferenceGlobal(group, code string) (global, known bool) {
	global, known = c.globals[PreferencePair(group, code)]
	return global, known
}

// PreferenceGlobalsLoaded reports whether the catalogue holds any preference's Global flag. A
// snapshot written before 2026-11-23 (or the reference catalogue) holds none: then one notice
// to reload the cloud lists says more than a warning on every preference.
func (c *Catalogue) PreferenceGlobalsLoaded() bool { return len(c.globals) > 0 }

// PreferenceGroups returns the groups a preference code belongs to (sorted). More than one
// group means the code alone cannot pick the group (known bug 5).
func (c *Catalogue) PreferenceGroups(code string) []string { return c.prefs[code] }

// InCloud returns the same-code lookup for a mapping file (name with or without .json), for
// mapping.File.Resolve. It is nil when the file has no cloud list.
func (c *Catalogue) InCloud(mappingFile string) func(string) bool {
	list := Bindings[trimJSON(mappingFile)]
	if list == "" {
		return nil
	}
	return func(code string) bool { return c.Has(list, code) }
}

// NotOnSale returns the rate of a code that exists in OPERA Cloud but is not on sale on the
// business date, for the rate mapping file (phase 61a). OPERA Cloud takes a reservation on such a
// rate; nothing else is proven, so InCloud stays false for it.
func (c *Catalogue) NotOnSale(mappingFile, code string) (Item, bool) {
	if Bindings[trimJSON(mappingFile)] != ListRatePlans {
		return Item{}, false
	}
	it, ok := c.offSale[code]
	return it, ok
}

// Exists is InCloud that also accepts a rate not on sale: the code exists in OPERA Cloud,
// whether every record may use it or not.
func (c *Catalogue) Exists(mappingFile string) func(string) bool {
	in := c.InCloud(mappingFile)
	if in == nil {
		return nil
	}
	return func(code string) bool {
		_, off := c.NotOnSale(mappingFile, code)
		return off || in(code)
	}
}

// KnowsList reports whether the catalogue holds the cloud list of a mapping file, so a code
// missing from it is really missing (a snapshot without the list proves nothing).
func (c *Catalogue) KnowsList(mappingFile string) bool {
	list := Bindings[trimJSON(mappingFile)]
	return list != "" && len(c.index[list]) > 0
}

func trimJSON(name string) string {
	if len(name) > 5 && name[len(name)-5:] == ".json" {
		return name[:len(name)-5]
	}
	return name
}

// Items returns the cloud list of a mapping file (name with or without .json), for the
// mapping editor; nil when the file has no cloud list or the catalogue lacks it. The rates not on
// sale come last, their description saying so.
func (c *Catalogue) Items(mappingFile string) []Item {
	list := Bindings[trimJSON(mappingFile)]
	if list == "" {
		return nil
	}
	out := append([]Item(nil), c.lists[list]...)
	if list == ListRatePlans {
		for _, it := range c.lists[ListRatePlansNotOnSale] {
			if _, off := c.NotOnSale(mappingFile, it.Code); !off {
				continue
			}
			note := "not on sale"
			if p := it.SellPeriod(); p != "" {
				note += ", " + p
			}
			out = append(out, Item{Code: it.Code, Description: strings.TrimSpace(it.Description + " (" + note + ")")})
		}
	}
	return out
}
