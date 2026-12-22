package transform

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/oxi"
)

// ReservationOptions are the inputs of Reservation besides the XML.
type ReservationOptions struct {
	Resolver       Resolver
	HotelID        string
	Location       *time.Location // hotel time zone; nil = UTC
	UDFStampPrefix string         // prefix of UDFC14/UDFC15; "" = HotelID
	BucketAges     []int          // age sent per V5 child bucket (settings.BucketAges)
	// ChildBuckets are OPERA Cloud's child buckets when loaded from OPERA Cloud
	// (settings.CloudBuckets); nil or empty = unknown or off: ages are neither checked nor fitted.
	ChildBuckets [][]int
	// AmendChildAges (setting amendChildAges, phase 26b): ages outside ChildBuckets are fitted
	// to the nearest edge, and children in no V5 bucket get ChildAgeNoBucket. Off: an age
	// outside ChildBuckets is an error.
	AmendChildAges bool
	// ChildAgeNoBucket is the age of a child in no V5 bucket (used only with AmendChildAges);
	// nil = such a child is sent without an age.
	ChildAgeNoBucket    *int
	PseudoRoomTypes     []string // cloud room types flagged pseudoRoom
	DefaultRatePlanCode string   // used when the XML has no rate code; "" = none
	// DefaultPaymentMethod (cloud code) is sent when the XML has no payment method; "" = such a
	// reservation is an error (OPERA Cloud refuses it, RSV01314; decisions.md 2026-10-20).
	DefaultPaymentMethod string
	SkipSystemComments   bool
	// ProfileID gives the cloud profile ID for a V5 profile ID. Nil: the placeholder
	// {{profile:<v5 id>}}, so transform works without a job store.
	ProfileID func(v5 string) string
	// HasToken reports whether the token file has a token for the card. Nil: no token file,
	// the card keeps its placeholder. A card without a token is not posted (decisions.md).
	HasToken func(reservationID, last4 string) bool
	// HasCardNumber reports whether the export holds a value of the card (setting
	// postCardNumbers, decisions.md 2026-10-31): a card without a token is then sent as the
	// placeholder {{card:...}}, swapped for the value inside the HTTP request only. Nil: off.
	HasCardNumber func(reservationID, last4 string) bool
	// CardAsIs reports whether that value is masked or partial (not a full number): it is
	// still sent, as is, and the warning says so (decisions.md 2026-11-21). Nil: none is.
	CardAsIs func(reservationID, last4 string) bool
	// CardBrand gives the brand of the card from the first digits of its full number (VA, MC,
	// AX, ...; decisions.md 2026-11-25), "" when unknown. Nil: the brand comes from the codes.
	CardBrand func(reservationID, last4 string) string
	// CardBrands (setting cardBrands, phase 39a) gives the brand of the hotel's own V5 card
	// types (VAW -> VA) when the number gives none. Nil: brand codes only.
	CardBrands map[string]string
	// OverwriteCardType (setting overwriteCardType, phase 39d): when not "", the cardType of every
	// card sent from the export, the brand lookup skipped.
	OverwriteCardType string
	// ShareRoomless leaves the room number out of the joining leg of a share (setting
	// combineShares): both V5 legs hold the same room, which OPERA Cloud gives to one
	// reservation only until they are shared; the share step assigns it after the combine.
	ShareRoomless bool
	// ShareKeepsRoom (set by the post) names the joining legs that keep their room although
	// ShareRoomless is on: legs that will not be combined (partner's stay over, rooms differ).
	// Nil: none.
	ShareKeepsRoom func(reservationID string) bool
	// ShareOverrideInventory (setting shareOverrideInventory, phase 25a): the joining leg of a
	// share that will be combined is created with overrideInventoryCheck. Needs ShareRoomless.
	ShareOverrideInventory bool
	// ShareAutoBorrow (setting shareAutoBorrow, phase 38a test): that joining leg, when it
	// carries a block, is created with autoBorrowFromHouse.
	ShareAutoBorrow bool
	// ShareWithoutBlock (setting shareWithoutBlock, phase 38a test B6): that joining leg is
	// created without its block; the post links it once the share is joined.
	ShareWithoutBlock bool
	// SharerOwnPMSID (setting sharerOwnPMSID, phase 35e): a PMSID reference that is another
	// reservation's is sent as the reservation's own ID (warning). Off: it is an error.
	SharerOwnPMSID bool
	// BlockID gives the cloud block ID for a V5 block code. Nil: {{block:<code>}}. "": the
	// block is left out (linked after the create).
	BlockID func(code string) string
	// SkippedBlocks (set by the post and the dry run) names the V5 blocks of the run that are
	// not migrated (status Cancel, Lost or Refused in OPERA Cloud, phase 28b) and why: their
	// reservations are posted without the block link, with a warning. Nil: none.
	SkippedBlocks map[string]string
	// BusinessDate (YYYY-MM-DD) is the hotel's cloud business date; a trace dated before it is
	// left out (UAT answers HTTP 500 to one). "" = no check (offline transform and validate).
	BusinessDate string
	// DueOutRatePlanCode (cloud code, settings dueOutRatePlanCode, e.g. CUTOFF): an in-house
	// stay that departs on the business date is posted as a day use with this rate and the V5
	// amount of its last night, then checked in (phase 18g). "": such a stay is over (Ignore).
	DueOutRatePlanCode string
	// CancellationSync (settings cancellationSync): a reservation cancelled in V5 is created as
	// Reserved when the cloud lacks it and cancelled by the post-phase (decisions.md
	// 2026-10-24). Off: a cancelled reservation is an error.
	CancellationSync bool
	// DefaultCancellationReason (cloud code, settings defaultCancellationReason, phase 42b) is
	// the reason of a V5 cancellation without mfCancellationCode. "": such a cancellation is an
	// error. A V5 code always goes through CancellationReasonCodesMapping, never this.
	DefaultCancellationReason string
	// SendDiscounts (settings sendDiscounts, phase 43b): a non-zero V5 discount goes as
	// discount.percent or discount.amount with its reason (DiscountReasonCodesMapping). Off: the
	// discount is 0 and a warning names the V5 one; the reason is not resolved.
	SendDiscounts bool
	// Package gives the cloud code of a V5 package the tool creates (phase 15: done in the job
	// store or planned in the same run). Nil, or "" from it: hard rule 4 against the catalogue.
	Package func(v5 string) string
}

// Mapping files used by the reservation transformer (profile.go has the shared ones).
const (
	mapRoomType      = "RoomTypesMapping"
	mapRatePlan      = "RatePlanMapping"
	mapMarket        = "MarketCodesMapping"
	mapSource        = "SourceCodesMapping"
	mapBookingMedium = "BookingMediumMapping"
	mapGuarantee     = "GuaranteeCodesMapping"
	mapPaymentType   = "PaymentTypesMapping"
	mapCommentType   = "CommentTypesMapping"
	mapCommentLoc    = "CommentLocationTypesMapping"
	mapAlert         = "AlertsMapping"
	mapDepartment    = "DepartmentCodesMapping"
	mapInvItem       = "InventoryItemCodesMapping"
	mapRoom          = "RoomsMapping"
	mapTransportType = "TransportTypesMapping"
)

// commentTitle is what the original tool sent for every reservation note; OXI has no title.
const commentTitle = "Reservation Notes"

var stayProfileTypes = map[string]string{
	"CORPORATE": "Company", "TRAVEL": "TravelAgent", "GROUP": "Group", "SOURCE": "Source",
	"WHOLESALER": "Source", "CONTACT": "ReservationContact", // decisions.md 2026-10-16
}

var reservationStatuses = map[string]string{
	"RESERVED": "Reserved", "INHOUSE": "Reserved", // in-house is checked in by the post-phase
}

// joiningLeg tells whether the reservation is the joining leg (rate SHARE without an amount) of
// a share that will be combined: combine shares is on and the post has not named it as a leg
// that keeps its room (partner's stay over, rooms differ). One definition for "will be combined":
// the room is left out of it and, with ShareOverrideInventory, it gets overrideInventoryCheck.
// JoiningLeg tells pre-flight whether the reservation is a share leg that joins a main leg
// (combined, without a room of its own once joined).
func JoiningLeg(x *oxi.Reservation, opt ReservationOptions) bool { return joiningLeg(x, opt) }

func joiningLeg(x *oxi.Reservation, opt ReservationOptions) bool {
	sh, ok := Share(x)
	return ok && opt.ShareRoomless && !sh.Rated &&
		(opt.ShareKeepsRoom == nil || !opt.ShareKeepsRoom(trim(x.ReservationID)))
}

// ShareLeavesBlock gives the block a joining leg is created without (setting
// shareWithoutBlock, phase 38a test B6): its first room stay's block, "" when the setting is
// off, the leg will not be combined or it has no block. The post links it after the share join.
func ShareLeavesBlock(x *oxi.Reservation, opt ReservationOptions) string {
	if !opt.ShareWithoutBlock || len(x.RoomStays) == 0 || !joiningLeg(x, opt) {
		return ""
	}
	code := trim(x.RoomStays[0].InventoryBlockCode)
	if _, skipped := opt.SkippedBlocks[code]; skipped {
		return ""
	}
	return code
}

// Reservation builds the create body for one V5 reservation (one room stay). Values that
// cannot be converted are problems and are left out, never sent empty. The body is nil only
// when the reservation has no room stay to post.
func Reservation(x *oxi.Reservation, opt ReservationOptions) (*ReservationBody, []Problem) {
	b := &builder{res: opt.Resolver, loc: opt.Location}
	rid := trim(x.ReservationID)
	if rid == "" {
		b.ps.add(SeverityError, "reservationID", "", "reservation has no ID")
	}
	if len(x.RoomStays) == 0 {
		b.ps.add(SeverityError, "RoomStays/RoomStay", "", "reservation has no room stay")
		return nil, b.ps
	}
	if len(x.RoomStays) > 1 {
		b.ps.add(SeverityError, "RoomStays/RoomStay", "", "more than one room stay; only one per reservation is supported")
	}
	rs := &x.RoomStays[0]
	if departure, past := ReservationPast(x, opt); past {
		// The stay is over: nothing is posted, so its other problems are not worth reporting
		// (the file goes to Ignore, decisions.md 2026-10-25).
		hint := ""
		if departure == opt.BusinessDate && inHouse(rs) {
			hint = " (set dueOutRatePlanCode to post due-outs as day use)"
		}
		b.ps.add(SeverityWarning, "RoomStay/TimeSpan/startTime", "", "reservation departs "+departure+
			", on or before the business date "+opt.BusinessDate+": the stay is over, not migrated (Ignore)"+hint)
		return nil, b.ps
	}
	guest, guestID, accompany, stay := b.resProfiles(x.ResProfiles, opt, b.pseudoRoom(rs, opt))

	r := ReservationItem{
		HotelID:               opt.HotelID,
		OverrideRoomOwnership: true, // as the original: the migration owns the room assignment
		OverrideRotationRoom:  true,
		RoomStayReservation:   false,
		// Only a joining leg of a share to be combined: it holds a second room until the join.
		OverrideInventoryCheck: opt.ShareOverrideInventory && joiningLeg(x, opt),
		SourceOfSale:           &SourceOfSale{SourceCode: opt.HotelID, SourceType: "PMS"},
	}
	if st, ok := reservationStatuses[strings.ToUpper(trim(rs.ReservationStatusType))]; ok {
		r.ReservationStatus, r.ComputedReservationStatus = st, st
	} else if Cancelled(x) && opt.CancellationSync {
		r.ReservationStatus, r.ComputedReservationStatus = "Reserved", "Reserved" // cancelled by the post-phase
	} else if Cancelled(x) {
		b.ps.add(SeverityError, "RoomStay/@reservationStatusType", trim(rs.ReservationStatusType), "cancelled in V5: switch on Cancel reservations (setting cancellationSync) to cancel it in OPERA Cloud")
	} else {
		b.ps.add(SeverityError, "RoomStay/@reservationStatusType", trim(rs.ReservationStatusType), "reservation status not supported")
	}
	if guest != nil {
		r.ReservationGuests = append([]ResGuestInfo{*guest}, accompany...)
	}
	var resGuest *oxi.ResGuest
	if len(x.ResGuests) > 0 {
		resGuest = &x.ResGuests[0]
		if len(r.ReservationGuests) > 0 {
			r.ReservationGuests[0].ArrivalTransport = b.transport("ResGuest/ArrivalTransport", resGuest.ArrivalTransport)
			r.ReservationGuests[0].DepartureTransport = b.transport("ResGuest/DepartureTransport", resGuest.DepartureTransport)
		}
		r.ExternalReferences = b.ownPMSID(b.externalRefs(resGuest.References), rid, opt.SharerOwnPMSID)
		r.ReservationIDList = b.taRecordLocator(resGuest.References)
		r.PreRegistered = yes(resGuest.PreRegistered)
	}
	r.RoomStay = b.roomStay(x, rs, resGuest, stay, opt)
	routing := b.routing(rs.RouteToProfiles, r.RoomStay.ArrivalDate, r.RoomStay.DepartureDate, rid, guestID, opt)
	roomRouting := b.roomRouting(rs.RouteToReservations, r.RoomStay.ArrivalDate, r.RoomStay.DepartureDate, rid, opt)
	if code := trim(rs.InventoryBlockCode); code != "" && r.RoomStay != nil && len(r.RoomStay.RoomRates) > 0 {
		// rsv.json roomRateType.reservationBlock. A block not in the cloud yet gives "": the
		// reservation is posted without it and linked later (decisions.md 2026-10-22), never
		// with an empty block ID.
		id := BlockPlaceholder(code)
		if opt.BlockID != nil {
			id = opt.BlockID(code)
		}
		if why, skipped := opt.SkippedBlocks[code]; skipped {
			b.ps.add(SeverityWarning, "RoomStays/RoomStay/inventoryBlockCode", code, "block "+code+" is not migrated ("+why+"): posted without the block link")
			id = ""
		}
		// Checked whatever BlockID gave: the post already answers "" for this leg's block.
		if ShareLeavesBlock(x, opt) == code {
			b.ps.add(SeverityWarning, "RoomStays/RoomStay/inventoryBlockCode", code, "joining share leg posted without block "+code+
				" (setting shareWithoutBlock): linked once the share is joined")
			id = ""
		}
		for i := range r.RoomStay.RoomRates {
			if id != "" {
				r.RoomStay.RoomRates[i].ReservationBlock = &ResBlock{BlockIDList: []IDRef{{ID: id, Type: "Block"}}}
			}
		}
		// Only a joining leg in a block: the block cannot take it until the join (UAT
		// 2026-11-26), so OPERA may borrow the room from the house for that moment.
		r.AutoBorrowFromHouse = id != "" && opt.ShareAutoBorrow && joiningLeg(x, opt)
	}
	r.ReservationPaymentMethods = b.paymentMethods(x, rs, rid, opt)
	if resGuest != nil {
		r.ReservationPaymentMethods = append(r.ReservationPaymentMethods, b.paymentWindows(resGuest.PaymentWindows, rid, opt)...)
	}
	b.checkMemberships(x, rs)
	r.Comments = b.resComments(x.ResComments, opt.SkipSystemComments)
	r.PreferenceCollection = b.resPreferences(x.SpecialRequests)
	r.Alerts = b.alerts(rs.Alerts)
	r.Traces = b.traces(rs.Traces, opt.BusinessDate)
	b.cancelPenalties(rs.CancelPenalties)
	r.InventoryItems = b.inventoryItems(rs.InventoryItems)
	var fixed []FixedChargeRequest
	if r.RoomStay != nil {
		r.ReservationPackages = b.resPackages(x.Services, r.RoomStay.ArrivalDate, r.RoomStay.DepartureDate, opt.Package)
		fixed = b.fixedCharges(rs.FixedCharges, r.RoomStay.ArrivalDate, r.RoomStay.DepartureDate)
	}
	r.UserDefinedFields = b.resUDFs(x.Udfs, udfStamps(opt, rid, guestID))

	return &ReservationBody{Reservations: ReservationList{Reservation: []ReservationItem{r}}, Routing: routing, FixedCharges: fixed, RoomRouting: roomRouting}, b.ps
}

// resProfiles splits the attached profiles: the guest goes to reservationGuests, companies,
// agents, groups and sources to stayProfiles. A missing profile section is reported, not a
// crash (known bug 3: the original failed on attached CORPORATE and GROUP profiles).
// resProfiles splits the attached profiles: the first GUEST is the reservation's guest, every
// further GUEST an accompanying guest (a reservationGuests entry with primary false, as in
// Oracle's "with Accompanying Guest" sample; phase 18h), the others stay profiles. Sharers
// were taken out before (EmbeddedSharers), so a further GUEST shares the room without a
// reservation of its own. With no GUEST the guest is, in this order: the GROUP on a pseudo room
// (27a), the first CONTACT (37k), the first CORPORATE on a pseudo room (51), the first TRAVEL on
// a pseudo room (54); else an error. A non-guest profile attached twice is linked once.
func (b *builder) resProfiles(in []oxi.ResProfile, opt ReservationOptions, pseudo bool) (*ResGuestInfo, string, []ResGuestInfo, []StayProfile) {
	var guest *ResGuestInfo
	guestID := ""
	var accompany []ResGuestInfo
	seen := map[string]bool{}
	var stay []StayProfile
	groupV5 := map[string]string{} // profile reference → V5 profile ID of the GROUP profiles
	var contactRef []IDRef         // the first CONTACT profile, the guest when there is no GUEST (phase 37k)
	contactV5 := ""
	var companyRef []IDRef // the first CORPORATE profile, the guest of a pseudo room with nothing else (phase 51)
	companyV5 := ""
	var agentRef []IDRef // the first TRAVEL profile, the guest of a pseudo room with nothing else (phase 54)
	agentV5 := ""
	linked := map[string]bool{} // V5 ID + type of the stay profiles: one attached twice is linked once
	for i, rp := range in {
		f := fmt.Sprintf("ResProfiles/ResProfile[%d]/Profile", i+1)
		if rp.Profile == nil {
			b.ps.add(SeverityError, f, "", "attached profile has no Profile element")
			continue
		}
		v5 := trim(rp.Profile.ResortProfileID)
		if v5 == "" {
			b.ps.add(SeverityError, f+"/mfResortProfileID", "", "attached profile has no V5 profile ID")
			continue
		}
		ref := []IDRef{{ID: profileRef(opt, v5), Type: "Profile"}}
		typ := strings.ToUpper(trim(rp.Profile.ProfileType))
		if typ == "GUEST" {
			switch {
			case guest == nil:
				guest, guestID = &ResGuestInfo{Primary: true, ProfileInfo: ProfileInfo{ProfileIDList: ref}}, v5
			case v5 == guestID || seen[v5]:
				// the same profile twice: attached once
			default:
				accompany = append(accompany, ResGuestInfo{Primary: false, ProfileInfo: ProfileInfo{ProfileIDList: ref}})
			}
			seen[v5] = true
			continue
		}
		st, ok := stayProfileTypes[typ]
		if !ok {
			b.ps.add(SeverityError, f+"/@profileType", typ, "unknown profile type")
			continue
		}
		// PDXSIN 6859289 attaches its travel agent twice; OPERA needs it once.
		if key := v5 + "|" + st; linked[key] {
			continue
		} else {
			linked[key] = true
		}
		stay = append(stay, StayProfile{ProfileIDList: ref, ReservationProfileType: st})
		if typ == "GROUP" {
			groupV5[ref[0].ID] = v5
		}
		if typ == "CONTACT" && contactRef == nil {
			contactRef, contactV5 = ref, v5
		}
		if typ == "CORPORATE" && companyRef == nil {
			companyRef, companyV5 = ref, v5
		}
		if typ == "TRAVEL" && agentRef == nil {
			agentRef, agentV5 = ref, v5
		}
	}
	if guest == nil && pseudo {
		// A V5 posting master (pseudo room) often has only its GROUP profile: V5 shows the group
		// name as the guest, so the group is the primary guest and stays linked as Group (phase 27a).
		for _, s := range stay {
			if s.ReservationProfileType == "Group" {
				guest, guestID = &ResGuestInfo{Primary: true, ProfileInfo: ProfileInfo{ProfileIDList: s.ProfileIDList}}, groupV5[s.ProfileIDList[0].ID]
				b.ps.add(SeverityWarning, "ResProfiles", guestID, "pseudo room without a guest profile: the group profile "+guestID+" is the guest")
				break
			}
		}
	}
	if guest == nil && contactRef != nil {
		// V5 lets a contact person be the name on a reservation (an individual-name profile of type
		// CONTACT): with no GUEST it is the primary guest and stays linked as ReservationContact
		// (phase 37k, user 2026-11-25).
		guest, guestID = &ResGuestInfo{Primary: true, ProfileInfo: ProfileInfo{ProfileIDList: contactRef}}, contactV5
		b.ps.add(SeverityWarning, "ResProfiles", guestID, "no guest profile: the contact profile "+guestID+" is the guest")
	}
	if guest == nil && pseudo && companyRef != nil {
		// A V5 posting master can carry only the company it bills (PDXSIN 6417465): on a pseudo
		// room the company is the primary guest and stays linked as Company (phase 51, user
		// 2026-11-29). On a real room a company alone stays an error.
		guest, guestID = &ResGuestInfo{Primary: true, ProfileInfo: ProfileInfo{ProfileIDList: companyRef}}, companyV5
		b.ps.add(SeverityWarning, "ResProfiles", guestID, "pseudo room without a guest profile: the company profile "+guestID+" is the guest")
	}
	if guest == nil && pseudo && agentRef != nil {
		// Likewise a posting master with only its travel agent (PDXSIN 6859289, 6859298, 6859300):
		// the agent is the primary guest and stays linked as TravelAgent (phase 54, user
		// 2026-11-30). On a real room an agent alone stays an error.
		guest, guestID = &ResGuestInfo{Primary: true, ProfileInfo: ProfileInfo{ProfileIDList: agentRef}}, agentV5
		b.ps.add(SeverityWarning, "ResProfiles", guestID, "pseudo room without a guest profile: the travel agent profile "+guestID+" is the guest")
	}
	if guest == nil {
		b.ps.add(SeverityError, "ResProfiles", "", "reservation has no guest profile")
	}
	return guest, guestID, accompany, stay
}

// pseudoRoom tells whether the room stay's room type resolves to one of pseudoRoomTypes; its
// problems are reported by roomRate.
func (b *builder) pseudoRoom(rs *oxi.RoomStay, opt ReservationOptions) bool {
	c, err := b.res.Code(mapRoomType, trim(rs.RoomInventoryCode))
	return err == nil && c != "" && contains(opt.PseudoRoomTypes, c)
}

func profileRef(opt ReservationOptions, v5 string) string {
	if opt.ProfileID != nil {
		return opt.ProfileID(v5)
	}
	return "{{profile:" + v5 + "}}"
}

// ownPMSID makes the PMSID reference carry the reservation's own ID (phase 35d, decisions.md
// 2026-11-24). The post's duplicate check finds a reservation by PMSID = its V5 ID, so a PMSID
// that is another reservation's would refuse it, or worse find that other one for it. Embedded
// sharers are already corrected by EmbeddedSharers (said once per run); this covers a message
// whose own guest carries another reservation's PMSID, with a warning per record. Exactly one
// PMSID reference is kept: the own one if there is one, else the first, set to the own ID.
// The correction needs the setting sharerOwnPMSID (phase 35e); off, a PMSID that is not the
// own ID is an error with the hint to switch it on, and nothing is changed.
func (b *builder) ownPMSID(refs []ExternalReference, rid string, correct bool) []ExternalReference {
	if rid == "" {
		return refs
	}
	const field = "ReservationReferences/ReservationReference[@type='PMSID']/@referenceNumber"
	keep, n := -1, 0
	for i := range refs {
		if strings.EqualFold(refs[i].IDContext, "PMSID") {
			n++
			if keep < 0 || (refs[i].ID == rid && refs[keep].ID != rid) {
				keep = i
			}
		}
	}
	if keep < 0 {
		return refs // no PMSID: the post refuses it (duplicate check impossible)
	}
	if refs[keep].ID != rid && !correct {
		b.ps.add(SeverityError, field, refs[keep].ID, PMSIDNotOwnProblem(refs[keep].ID, rid))
		return refs
	}
	if refs[keep].ID != rid {
		b.ps.add(SeverityWarning, field, refs[keep].ID,
			"PMSID is not the reservation's own ID "+rid+" (the export copied another reservation's): sent as "+rid)
		refs[keep].ID = rid
	}
	if n == 1 {
		return refs
	}
	out := make([]ExternalReference, 0, len(refs)-n+1)
	var dropped []string
	for i, r := range refs {
		if i != keep && strings.EqualFold(r.IDContext, "PMSID") {
			dropped = append(dropped, r.ID)
			continue
		}
		out = append(out, r)
	}
	b.ps.add(SeverityWarning, field, strings.Join(dropped, ", "),
		fmt.Sprintf("%d PMSID references: one kept as the reservation's own ID %s, the others left out", n, rid))
	return out
}

// SharerOwnPMSIDHint names the switch that sends a reservation with its own ID as PMSID.
const SharerOwnPMSIDHint = `switch on "Send sharers with their own reservation ID" (Step 1 Connect, Migration postings; setting sharerOwnPMSID) to send it with its own ID`

// PMSIDNotOwnProblem is the error of a reservation whose PMSID is another reservation's while
// the setting sharerOwnPMSID is off (phase 35e).
func PMSIDNotOwnProblem(pmsid, rid string) string {
	return "PMSID " + pmsid + " is another reservation's, not this reservation's own ID " + rid +
		": not posted (the duplicate check needs its own ID); " + SharerOwnPMSIDHint + " " + rid
}

// taRecordLocator sends a V5 TA_RECORD_LOCATOR reference also as the reservation's
// TaRecordLocator, the field OPERA Cloud shows as "TA Record Locator" (phase 57a, decisions.md
// 2026-12-04); externalRefs leaves it out of externalReferences. The cloud holds one: the first
// is sent, and a different value after it is a warning.
func (b *builder) taRecordLocator(in []oxi.Reference) []ResID {
	const field = "ReservationReferences/ReservationReference[@type='TA_RECORD_LOCATOR']/@referenceNumber"
	var out []ResID
	for _, ref := range in {
		id := trim(ref.ReferenceNumber)
		if id == "" || !strings.EqualFold(trim(ref.Type), "TA_RECORD_LOCATOR") {
			continue
		}
		if len(out) == 0 {
			out = []ResID{{ID: id, Type: "TaRecordLocator"}}
		} else if id != out[0].ID {
			b.ps.add(SeverityWarning, field, id, "a second TA record locator; only "+out[0].ID+" is sent as TaRecordLocator")
		}
	}
	return out
}

func (b *builder) externalRefs(in []oxi.Reference) []ExternalReference {
	var out []ExternalReference
	for i, ref := range in {
		id, ctx := trim(ref.ReferenceNumber), trim(ref.Type)
		// A TA record locator goes only to reservationIdList (taRecordLocator): UAT HRSSG
		// dropped it from externalReferences (1052728, 2026-12-04; decisions.md 2026-12-04).
		if id == "" || ctx == "" || strings.EqualFold(ctx, "TA_RECORD_LOCATOR") {
			continue
		}
		e := ExternalReference{ID: id, IDContext: ctx}
		if leg := trim(ref.LegNumber); leg != "" {
			if n, err := strconv.Atoi(leg); err == nil {
				e.IDExtension = &n
			} else {
				b.ps.add(SeverityWarning, fmt.Sprintf("ReservationReferences/ReservationReference[%d]/@legNumber", i+1), leg, "not a number, left out")
			}
		}
		out = append(out, e)
	}
	return out
}

func (b *builder) roomStay(x *oxi.Reservation, rs *oxi.RoomStay, g *oxi.ResGuest, stay []StayProfile, opt ReservationOptions) *ResRoomStay {
	arrival, departure := b.stayOn(x, rs, opt)
	if arrival != "" && arrival == departure && !DueOut(x, opt) {
		b.ps.add(SeverityWarning, "RoomStay/TimeSpan/numberOfTimeUnits", "0", "zero nights in V5: posted as a day use on "+arrival)
	}
	out := &ResRoomStay{
		ArrivalDate:   arrival,
		BookingMedium: b.code(mapBookingMedium, "RoomStay/mfchannelCode", rs.ChannelCode, SeverityError),
		DepartureDate: departure,
	}
	if g != nil {
		et := ResExpectedTimes{ArrivalTime: b.clockTime("ResGuest/arrivalTime", g.ArrivalTime), DepartureTime: b.clockTime("ResGuest/departureTime", g.DepartureTime)}
		if et != (ResExpectedTimes{}) {
			out.ExpectedTimes = &et
		}
	}
	if rs.GuaranteeInfo != nil {
		if gc := b.guarantee(rs); gc != "" {
			out.Guarantee = &ResGuarantee{GuaranteeCode: gc}
		}
	}
	out.RoomRates = b.roomRates(x, rs, arrival, departure, stay, opt)
	return out
}

// roomRates: one roomRates entry per V5 RatePlan of the stay (phase 37l), split again wherever
// a per-night value of the segment key changes (phase 43a, segmentKey): each entry on its own
// nights with its own rate code, market, source, guest counts and amounts; room, room type and
// profiles are the same on every entry. A day use or a due-out: one entry.
func (b *builder) roomRates(x *oxi.Reservation, rs *oxi.RoomStay, arrival, departure string, stay []StayProfile, opt ReservationOptions) []ResRoomRate {
	base := b.roomRateBase(x, rs, stay, opt)
	b.discountWarning(rs, newDiscountRule(rs, opt))
	plans := rs.RatePlans
	if len(plans) == 0 || arrival == "" || departure == "" || arrival == departure {
		rr := base
		var plan *oxi.RatePlan
		var seg segment
		switch {
		case len(plans) > 0 && DueOut(x, opt):
			// the key of the last night before the business date, whose amount dayUseRate takes
			plan = b.planOn(plans, dayBefore(arrival))
			seg.key = lastRate(plan.Rates)
		case len(plans) > 0:
			plan = b.planOn(plans, arrival)
			if len(plan.Rates) > 0 {
				seg.key = &plan.Rates[0]
			}
		}
		if plan != nil {
			seg.rates = plan.Rates
		}
		seg.start, seg.departure = arrival, departure
		b.applyPlan(&rr, x, rs, plan, seg, true, opt)
		return []ResRoomRate{rr}
	}
	periods := []planPeriod{{plan: &plans[0], start: arrival, departure: departure}}
	if len(plans) > 1 {
		var ok bool
		if periods, ok = b.planPeriods(plans, arrival, departure); !ok {
			return []ResRoomRate{base}
		}
	}
	var out []ResRoomRate
	var all []segment
	for _, p := range periods {
		for _, s := range b.segments(p.plan, rs, p.start, p.departure, newDiscountRule(rs, opt)) {
			rr := base
			b.applyPlan(&rr, x, rs, p.plan, s, len(out) == 0, opt)
			out = append(out, rr)
			all = append(all, s)
		}
	}
	b.checkExtras(all)
	return out
}

// dayBefore is the date before day ("" when day is not a date).
func dayBefore(day string) string {
	d, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return ""
	}
	return d.AddDate(0, 0, -1).Format(time.DateOnly)
}

// planPeriod is one V5 RatePlan on its nights: start..departure (exclusive), clipped to the stay.
type planPeriod struct {
	plan             *oxi.RatePlan
	start, departure string
}

// planPeriods orders the rate plans by date and clips them to the stay (an in-house stay moved
// to the business date drops the plans before it). The plans must cover the stay night by night:
// a gap or an overlap is an error, as OPERA Cloud needs one rate on every night.
func (b *builder) planPeriods(plans []oxi.RatePlan, arrival, departure string) ([]planPeriod, bool) {
	var out []planPeriod
	for i := range plans {
		p := &plans[i]
		f := fmt.Sprintf("RoomStay/RatePlans/RatePlan[%d]/TimeSpan", i+1)
		if p.TimeSpan == nil {
			b.ps.add(SeverityError, f, "", "rate plan without its dates, with more than one rate plan on the stay")
			return nil, false
		}
		start, n, ok := b.spanMin(f, p.TimeSpan, 1)
		if !ok {
			return nil, false
		}
		s, d := start.Format(time.DateOnly), start.AddDate(0, 0, n).Format(time.DateOnly)
		s, d = max(s, arrival), min(d, departure)
		if s >= d {
			continue // ends before the (moved) arrival or starts after the departure
		}
		out = append(out, planPeriod{plan: p, start: s, departure: d})
	}
	slices.SortFunc(out, func(a, c planPeriod) int { return strings.Compare(a.start, c.start) })
	at := arrival
	for _, p := range out {
		if p.start != at {
			b.ps.add(SeverityError, "RoomStay/RatePlans", p.start, "the rate plans do not cover the stay night by night (a gap or an overlap at "+min(p.start, at)+")")
			return nil, false
		}
		at = p.departure
	}
	if at != departure {
		b.ps.add(SeverityError, "RoomStay/RatePlans", at, "the rate plans do not cover the stay night by night (no rate from "+at+")")
		return nil, false
	}
	return out, true
}

// planOn is the rate plan whose nights include day (a due-out's business date), else the first.
func (b *builder) planOn(plans []oxi.RatePlan, day string) *oxi.RatePlan {
	for i := range plans {
		p := &plans[i]
		if p.TimeSpan == nil || day == "" {
			continue
		}
		if start, err := time.Parse(time.DateOnly, firstN(trim(p.TimeSpan.StartTime), 10)); err == nil {
			n, _ := strconv.Atoi(trim(p.TimeSpan.NumberOfTimeUnits))
			s, d := start.Format(time.DateOnly), start.AddDate(0, 0, max(n, 1)).Format(time.DateOnly)
			if s <= day && day < d {
				return p
			}
		}
	}
	return &plans[0]
}

// stayOn applies the business date to the stay (decisions.md 2026-10-23); offline ("") the V5
// dates are kept. OPERA Cloud takes no arrival before the business date (BLK00093): a
// reservation that is not in-house is an error, an in-house one is posted from the business
// date (earlier nights are not migrated) and checked in by the post-phase.
func (b *builder) stayOn(x *oxi.Reservation, rs *oxi.RoomStay, opt ReservationOptions) (string, string) {
	businessDate := opt.BusinessDate
	arrival, departure := b.stayDates(x, rs)
	if businessDate == "" || arrival == "" || arrival >= businessDate {
		return arrival, departure
	}
	if Cancelled(x) && opt.CancellationSync {
		b.ps.add(SeverityWarning, "RoomStay/TimeSpan/startTime", arrival, "cancelled in V5, arrival "+arrival+" is before the business date "+businessDate+
			": not created; cancelled only if it is in OPERA Cloud already")
		return arrival, departure
	}
	if !strings.EqualFold(trim(rs.ReservationStatusType), "INHOUSE") {
		b.ps.add(SeverityError, "RoomStay/TimeSpan/startTime", arrival, "arrival "+arrival+" is before the business date "+businessDate+
			": OPERA Cloud refuses it (BLK00093); fix the reservation in V5 or the export")
		return arrival, departure
	}
	if DueOut(x, opt) {
		b.ps.add(SeverityWarning, "RoomStay/TimeSpan/startTime", arrival, "in-house, due out on the business date "+businessDate+
			": posted as a day use with rate "+opt.DueOutRatePlanCode+" (arrival moved from "+arrival+")")
		return businessDate, businessDate
	}
	if departure <= businessDate {
		b.ps.add(SeverityError, "RoomStay/TimeSpan/startTime", arrival, "in-house reservation departs "+departure+
			", on or before the business date "+businessDate+": no night left to migrate")
		return arrival, departure
	}
	b.ps.add(SeverityWarning, "RoomStay/TimeSpan/startTime", arrival, "in-house: arrival moved from "+arrival+" to the business date "+businessDate+
		" (earlier nights are not migrated)")
	return businessDate, departure
}

// ReservationPast reports whether a reservation departs on or before the business date, whatever
// its V5 status (reserved, in-house, cancelled, ...): no night is left to migrate, so it is not
// posted, not cancelled and its file goes to Ignore (decisions.md 2026-10-25). A due-out is not
// past when dueOutRatePlanCode is set (phase 18g). A V5 day use (zero nights, phase 27a) is past
// only when its day is before the business date: on the business date it still takes place.
// Offline (no business date) nothing is past. It returns the departure.
func ReservationPast(x *oxi.Reservation, opt ReservationOptions) (string, bool) {
	arrival, departure := stayOf(x, opt.BusinessDate)
	if departure == "" {
		return "", false
	}
	if arrival == departure {
		return departure, departure < opt.BusinessDate
	}
	return departure, departure <= opt.BusinessDate && !DueOut(x, opt)
}

// DueOut reports an in-house stay that departs on the business date while dueOutRatePlanCode
// is set: it is posted as a day use on the business date and checked in (phase 18g). A V5 day
// use is not a due-out: it keeps its own rate (phase 27a).
func DueOut(x *oxi.Reservation, opt ReservationOptions) bool {
	if opt.DueOutRatePlanCode == "" {
		return false
	}
	arrival, departure := stayOf(x, opt.BusinessDate)
	return departure != "" && arrival != departure && departure == opt.BusinessDate && inHouse(&x.RoomStays[0])
}

// DayUse reports a V5 reservation of zero nights (arrival = departure), posted as a day use on
// its arrival date with its own rate (phase 27a).
func DayUse(x *oxi.Reservation) bool {
	if x == nil || len(x.RoomStays) == 0 {
		return false
	}
	b := &builder{} // its date problems are reported by the transform
	arrival, departure := b.stayDates(x, &x.RoomStays[0])
	return arrival != "" && arrival == departure
}

// stayOf gives the V5 arrival and departure; both "" offline (no business date).
func stayOf(x *oxi.Reservation, businessDate string) (string, string) {
	if businessDate == "" || x == nil || len(x.RoomStays) == 0 {
		return "", ""
	}
	b := &builder{} // its date problems are reported by the transform
	return b.stayDates(x, &x.RoomStays[0])
}

func inHouse(rs *oxi.RoomStay) bool {
	return strings.EqualFold(trim(rs.ReservationStatusType), "INHOUSE")
}

// guarantee resolves the V5 reservation type. An excluded type (mapping.Excluded: CHECKED IN,
// which V5 writes over the guest's own type at check-in) is left out without a problem by
// b.code, and OPERA Cloud applies the hotel's default type, then sets CHECKED IN itself at the
// check-in (phases 29e, 29f). That holds for an in-house stay only: on any other stay it means a
// broken export and stays an error. A mapping row to a real cloud code still wins.
func (b *builder) guarantee(rs *oxi.RoomStay) string {
	const field = "RoomStay/GuaranteeInfo/mfGuaranteeType"
	v5 := trim(rs.GuaranteeInfo.MfGuaranteeType)
	if !inHouse(rs) && mapping.IsExcluded(mapGuarantee, v5) {
		if c, err := b.res.Code(mapGuarantee, v5); err == nil {
			return c
		}
		b.ps.add(SeverityError, field, v5, "reservation type "+v5+" on a reservation that is not in house: no cloud code")
		return ""
	}
	return b.code(mapGuarantee, field, v5, SeverityError)
}

// stayDates: arrival is the room stay start, departure start + number of nights.
func (b *builder) stayDates(x *oxi.Reservation, rs *oxi.RoomStay) (string, string) {
	ts := rs.TimeSpan
	if ts == nil {
		ts = x.StayDateRange
	}
	if ts == nil {
		b.ps.add(SeverityError, "RoomStay/TimeSpan", "", "room stay has no dates")
		return "", ""
	}
	// zero days: a V5 day use, arrival = departure (phase 27a)
	start, nights, ok := b.spanMin("RoomStay/TimeSpan", ts, 0)
	if !ok {
		return "", ""
	}
	return start.Format(time.DateOnly), start.AddDate(0, 0, nights).Format(time.DateOnly)
}

// span reads a V5 TimeSpan: start date and number of days (at least 1).
func (b *builder) span(field string, ts *oxi.TimeSpan) (time.Time, int, bool) {
	return b.spanMin(field, ts, 1)
}

// spanMin is span with the smallest number of days allowed: 0 where V5 writes a day use
// (room stay, its rates and packages), 1 everywhere else (blocks, restrictions).
func (b *builder) spanMin(field string, ts *oxi.TimeSpan, min int) (time.Time, int, bool) {
	start, err := time.Parse(time.DateOnly, firstN(trim(ts.StartTime), 10))
	if err != nil {
		b.ps.add(SeverityError, field+"/startTime", trim(ts.StartTime), "not a date")
		return time.Time{}, 0, false
	}
	n, err := strconv.Atoi(trim(ts.NumberOfTimeUnits))
	if err != nil || n < min {
		what := "not a positive number of days"
		if min == 0 {
			what = "not a number of days"
		}
		b.ps.add(SeverityError, field+"/numberOfTimeUnits", trim(ts.NumberOfTimeUnits), what)
		return time.Time{}, 0, false
	}
	return start, n, true
}

// roomRateBase: what every roomRates entry of the stay shares (room, room type, units, flags,
// profiles); applyPlan adds the rate plan's part.
func (b *builder) roomRateBase(x *oxi.Reservation, rs *oxi.RoomStay, stay []StayProfile, opt ReservationOptions) ResRoomRate {
	rr := ResRoomRate{
		Commissionable: false, // as the original; commission is handled on the agent profile
		FixedRate:      true,
		StayProfiles:   stay,
		SuppressRate:   yes(rs.ConfidentialRate), // V5 mfconfidentialRate, as for rate plans (decisions.md 2026-10-27)
		Complimentary:  yes(x.Complementary),
		NumberOfUnits:  1,
	}
	if x.Image != nil && trim(x.Image.NumRooms) != "" {
		if n, err := strconv.Atoi(trim(x.Image.NumRooms)); err == nil && n > 0 {
			rr.NumberOfUnits = n
		} else {
			b.ps.add(SeverityError, "mfImage/numRooms", trim(x.Image.NumRooms), "not a positive number")
		}
	}
	rr.RoomType = b.code(mapRoomType, "RoomStay/roomInventoryCode", rs.RoomInventoryCode, SeverityError)
	if rr.RoomType == "" && trim(rs.RoomInventoryCode) == "" {
		b.ps.add(SeverityError, "RoomStay/roomInventoryCode", "", "room stay has no room type")
	}
	rr.PseudoRoom = contains(opt.PseudoRoomTypes, rr.RoomType)
	if sh, ok := Share(x); ok && joiningLeg(x, opt) && trim(rs.RoomID) != "" {
		b.ps.add(SeverityWarning, "RoomStay/roomID", trim(rs.RoomID), "joining share leg of "+strings.Join(sh.Partners, ", ")+": room left out, assigned after the combine")
	} else {
		rr.RoomID = b.code(mapRoom, "RoomStay/roomID", rs.RoomID, SeverityError)
	}
	return rr
}

// applyPlan sets one rate plan's segment on rr for the nights seg.start..seg.departure
// (exclusive; a day use or a due-out has start = departure): the amounts of seg.rates, the rest
// from seg.key. first: the stay's first entry, where the guest counts of the whole reservation
// are checked once.
func (b *builder) applyPlan(rr *ResRoomRate, x *oxi.Reservation, rs *oxi.RoomStay, plan *oxi.RatePlan, seg segment, first bool, opt ReservationOptions) {
	start, departure := seg.start, seg.departure
	rr.Start = start
	dueOut := DueOut(x, opt)
	dayUse := start != "" && start == departure // a V5 day use or a due-out
	if d, err := time.Parse(time.DateOnly, departure); err == nil && !dayUse {
		rr.End = d.AddDate(0, 0, -1).Format(time.DateOnly) // the last night
	} else if dayUse {
		rr.End = start // a day use: arrival = departure (the business date for a due-out)
	}
	arrival := start
	rr.RatePlanCode = b.ratePlan(plan, opt)
	if dueOut {
		rr.RatePlanCode = b.dueOutRate(opt)
	}
	market, marketField := marketOf(seg.key, plan, rs)
	rr.MarketCode = b.code(mapMarket, marketField, market, SeverityError)
	source, sourceField := sourceOf(seg.key, plan, rs)
	rr.SourceCode = b.code(mapSource, sourceField, source, SeverityError)
	if plan != nil && dueOut {
		rr.Rates.Rate = b.dayUseRate(plan.Rates, arrival, newDiscountRule(rs, opt))
		if seg.key != nil { // the day use is charged on the room type of the stay (phase 42a)
			rr.RoomTypeCharged = b.roomTypeCharged(seg.key, rs)
		}
	} else if plan != nil {
		rr.Rates.Rate = b.rates(seg.rates, arrival, dayUse, newDiscountRule(rs, opt))
		if seg.key != nil {
			r0 := seg.key
			rr.RoomTypeCharged = b.roomTypeCharged(r0, rs)
			var guestAges []oxi.ChildAge
			if len(x.ResGuests) > 0 {
				guestAges = x.ResGuests[0].ChildAges
			}
			rr.GuestCounts = b.guestCounts(r0, opt, guestAges)
			if first {
				b.checkGuestCounts(r0, map[string][]oxi.GuestCount{"GuestCounts": x.GuestCounts, "RoomStay/GuestCounts": rs.GuestCounts})
			}
		}
	}
	if len(rr.Rates.Rate) == 0 {
		b.ps.add(SeverityError, "RatePlan/Rates", "", "room stay has no rate")
	}
}

// roomTypeCharged: the room type the rate is charged on. V5 writes mfcomplementaryCode only when
// it differs from the room type held (an upgrade: PDXSIN 989 of 22,214 files, none with
// rateRoomType), so without it the room type held is charged (phase 42a). The error names the
// field the code came from; the fallback keeps the label it always had.
func (b *builder) roomTypeCharged(r0 *oxi.Rate, rs *oxi.RoomStay) string {
	switch {
	case trim(r0.RateRoomType) != "":
		return b.code(mapRoomType, "Rate/rateRoomType", r0.RateRoomType, SeverityError)
	case trim(rs.ComplementaryCode) != "":
		return b.code(mapRoomType, "RoomStay/mfcomplementaryCode", rs.ComplementaryCode, SeverityError)
	default:
		return b.code(mapRoomType, "Rate/rateRoomType", rs.RoomInventoryCode, SeverityError)
	}
}

// ratePlan resolves the rate code; an empty code takes defaultRatePlanCode (NORATE at the
// reference property), which must itself exist.
func (b *builder) ratePlan(plan *oxi.RatePlan, opt ReservationOptions) string {
	v5 := ""
	if plan != nil {
		v5 = trim(plan.RatePlanCode)
	}
	if v5 != "" {
		return b.reservationRate("RatePlan/ratePlanCode", v5)
	}
	if opt.DefaultRatePlanCode == "" {
		// Left out of the body, never sent empty (hard rule 1); OPERA Cloud takes it when the hotel
		// allows reservations without a rate code (phase 37k, user 2026-11-25).
		b.ps.add(SeverityWarning, "RatePlan/ratePlanCode", "", "no rate code in V5 and no defaultRatePlanCode: posted without a rate code (OPERA Cloud must allow reservations without one)")
		return ""
	}
	b.ps.add(SeverityWarning, "RatePlan/ratePlanCode", "", "no rate code: using defaultRatePlanCode "+opt.DefaultRatePlanCode)
	return opt.DefaultRatePlanCode
}

// reservationRate resolves a reservation's rate code. A rate that is not on sale on the business
// date is posted with a warning: OPERA Cloud accepts it (phase 61a, decisions.md 2026-12-22).
func (b *builder) reservationRate(field, v5 string) string {
	res, notOnSale, err := b.res.ResolveReservationRate(v5)
	if err != nil {
		return b.codeProblem(mapRatePlan, field, v5, SeverityError, err)
	}
	if notOnSale != nil {
		msg := fmt.Sprintf("rate %q: %s; the reservation is posted with it", res.Code, catalogue.NotOnSaleText(*notOnSale))
		if !slices.Contains(b.ps, Problem{Code: v5, Field: field, Problem: msg, Severity: SeverityWarning}) { // once, not per rate segment
			b.ps.add(SeverityWarning, field, v5, msg)
		}
	}
	return res.Code
}

// rates: one row per V5 rate period; a row ends on its last night. Nights before from (the
// arrival, later than V5's for an in-house stay moved to the business date) are left out.
// On a day use (dayUse) V5 gives the rate 0 days: the row is the one day (phase 27a).
func (b *builder) rates(in []oxi.Rate, from string, dayUse bool, disc discountRule) []ResRate {
	min := 1
	if dayUse {
		min = 0
	}
	var out []ResRate
	for i, r := range in {
		f := fmt.Sprintf("RatePlan/Rates/Rate[%d]", i+1)
		if r.TimeSpan == nil || r.Amount == nil {
			b.ps.add(SeverityError, f, "", "rate without period or amount")
			continue
		}
		start, n, ok := b.spanMin(f+"/TimeSpan", r.TimeSpan, min)
		if !ok {
			continue
		}
		amount, ok := b.money(f+"/Amount/valueNum", r.Amount.ValueNum)
		if !ok {
			continue
		}
		row := ResRate{
			Base:  RateBase{AmountBeforeTax: amount, CurrencyCode: trim(r.Amount.CurrencyCode)},
			End:   start.AddDate(0, 0, max(n, 1)-1).Format(time.DateOnly),
			Start: start.Format(time.DateOnly),
		}
		if from != "" && row.End < from {
			continue
		}
		if from != "" && row.Start < from {
			row.Start = from
		}
		row.Discount = b.discount(&in[i], f, disc)
		out = append(out, row)
	}
	return out
}

// dueOutRate is the cloud rate code of due-outs; with a catalogue it must be one of the hotel's
// rate plans (hard rule 1: never an unknown code).
func (b *builder) dueOutRate(opt ReservationOptions) string {
	code := opt.DueOutRatePlanCode
	if c := b.res.Catalogue; c != nil && c.Len(catalogue.ListRatePlans) > 0 && !c.Has(catalogue.ListRatePlans, code) {
		b.ps.add(SeverityError, "RatePlan/ratePlanCode", code, "dueOutRatePlanCode "+code+" is not a rate plan in OPERA Cloud")
		return ""
	}
	return code
}

// dayUseRate is the one rate row of a due-out (phase 18g): dated the business date, with the
// V5 amount of the last night (the rate row that starts last) as the override.
func (b *builder) dayUseRate(in []oxi.Rate, day string, disc discountRule) []ResRate {
	all := b.rates(in, "", false, disc)
	if len(all) == 0 {
		return nil
	}
	last := all[0]
	for _, r := range all[1:] {
		if r.Start > last.Start {
			last = r
		}
	}
	last.Start, last.End = day, day
	return []ResRate{last}
}

func (b *builder) money(field, v string) (Money, bool) {
	f, err := strconv.ParseFloat(trim(v), 64)
	if err != nil {
		b.ps.add(SeverityError, field, trim(v), "not an amount")
		return 0, false
	}
	return Money(f), true
}

// ChildAgeMark starts the warning of every child age adjusted or assumed (docs/child-ages.md
// rule 5), so Step 6 Verify can list them for the hotel.
const ChildAgeMark = "[child age] "

// ChildAgeNotes are the marked warnings of problems, the mark taken off.
func ChildAgeNotes(ps []Problem) []string {
	var out []string
	for _, p := range ps {
		if p.Severity == SeverityWarning && strings.HasPrefix(p.Problem, ChildAgeMark) {
			out = append(out, strings.TrimPrefix(p.Problem, ChildAgeMark))
		}
	}
	return out
}

// childAge is one age to send; assumed says where an age not from V5 came from ("" = V5's).
type childAge struct {
	age     int
	field   string
	assumed string
}

// guestCounts: adults and children from the rate, and one age per child (docs/child-ages.md,
// phase 26b). Shape 1: the real V5 ages. Shape 2: a child counted in mfChildren<n> gets the
// age of V5 bucket n (childBucketAges). Shape 3: a child in no V5 bucket gets childAgeNoBucket
// while amendChildAges is on; else no age, which is an error while OPERA Cloud's buckets are
// loaded and on (phase 26c), a warning otherwise. Then each age is checked against OPERA Cloud's
// buckets (fitChildAges). Ages only, never childBuckets counts.
func (b *builder) guestCounts(r *oxi.Rate, opt ReservationOptions, guestAges []oxi.ChildAge) ResGuestCounts {
	gc := ResGuestCounts{Adults: b.count("Rate/mfAdults", r.Adults), Children: b.count("Rate/mfChildren", r.Children)}
	perBucket := []string{r.Children1, r.Children2, r.Children3, r.Children4, r.Children5}
	counts := make([]int, len(perBucket))
	for i, v := range perBucket {
		counts[i] = b.count(fmt.Sprintf("Rate/mfChildren%d", i+1), v)
	}
	if ages, field := b.realAges(r.ChildAges, guestAges); len(ages) > 0 {
		if len(ages) == gc.Children {
			// Shape 1: real V5 ages, not the ones assumed from the buckets (phase 17j).
			in := make([]childAge, len(ages))
			for i, a := range ages {
				in[i] = childAge{age: a.Age, field: field}
			}
			gc.ChildAges = b.fitChildAges(in, opt)
			return gc
		}
		b.ps.add(SeverityWarning, field, strconv.Itoa(len(ages)),
			fmt.Sprintf("%d child age(s) for %d children: the V5 ages are not sent", len(ages), gc.Children))
	}

	var in []childAge
	sum := 0
	for i, n := range counts {
		if n == 0 {
			continue
		}
		sum += n
		field := fmt.Sprintf("Rate/mfChildren%d", i+1)
		if i >= len(opt.BucketAges) {
			// OHIP rejects ages outside the buckets (report, error 9): never guess one.
			b.ps.add(SeverityError, field, strconv.Itoa(n),
				fmt.Sprintf("children in V5 bucket %d without an age, and no age is set for V5 bucket %d (childBucketAges has %d)", i+1, i+1, len(opt.BucketAges)))
			continue
		}
		age := opt.BucketAges[i]
		b.ps.add(SeverityWarning, field, strconv.Itoa(n),
			ChildAgeMark+fmt.Sprintf("%s in V5 bucket %d without an age: age %d assumed (childBucketAges)", children(n), i+1, age))
		for range n {
			in = append(in, childAge{age: age, field: field, assumed: fmt.Sprintf("assumed age %d for V5 bucket %d", age, i+1)})
		}
	}
	switch rest := gc.Children - sum; {
	case rest < 0:
		b.ps.add(SeverityWarning, "Rate/mfChildren", strconv.Itoa(gc.Children),
			fmt.Sprintf("children per bucket add up to %d", sum))
	case rest > 0 && opt.AmendChildAges && opt.ChildAgeNoBucket != nil:
		// Shape 3 (rule 3).
		age := *opt.ChildAgeNoBucket
		b.ps.add(SeverityWarning, "Rate/mfChildren", strconv.Itoa(gc.Children),
			ChildAgeMark+fmt.Sprintf("%s in no V5 bucket: age %d assumed (childAgeNoBucket)", children(rest), age))
		for range rest {
			in = append(in, childAge{age: age, field: "Rate/mfChildren", assumed: fmt.Sprintf("assumed age %d for a child in no V5 bucket", age)})
		}
	case rest > 0:
		why := "childAgeNoBucket is not set"
		if !opt.AmendChildAges {
			why = "Allow amending child ages is off"
		}
		if len(opt.ChildBuckets) > 0 {
			// OPERA Cloud refuses a child without an age while its buckets are on (user, UAT
			// HRSSG 2026-11-17, phase 26c): an error before posting, never a refusal from OHIP.
			b.ps.add(SeverityError, "Rate/mfChildren", strconv.Itoa(gc.Children),
				fmt.Sprintf("%s in no V5 bucket and without an age (%s): OPERA Cloud refuses a child without an age while its child buckets are on; switch on Allow amending child ages and set childAgeNoBucket; not posted", children(rest), why))
			break
		}
		b.ps.add(SeverityWarning, "Rate/mfChildren", strconv.Itoa(gc.Children),
			ChildAgeMark+fmt.Sprintf("%s in no V5 bucket: sent without an age (%s); update in OPERA Cloud after the migration", children(rest), why))
	}
	gc.ChildAges = b.fitChildAges(in, opt)
	return gc
}

// guestCountCodes pair the V5 GuestCounts codes with the first rate's fields; a code missing in
// either counts as 0.
var guestCountCodes = []string{"ADULT", "CHILD", "CHILDREN1", "CHILDREN2", "CHILDREN3", "CHILDREN4", "CHILDREN5"}

// checkGuestCounts warns when the reservation's or the room stay's GuestCounts differ from the
// first rate, whose counts are sent (user, 2026-11-16: in the samples they agree in 3,880 of
// 3,881 reservations; 197807137 says 1 child there and 2 on the rate). One warning per
// distinct difference; nothing changes in the body.
func (b *builder) checkGuestCounts(r *oxi.Rate, blocks map[string][]oxi.GuestCount) {
	rate := map[string]string{"ADULT": r.Adults, "CHILD": r.Children, "CHILDREN1": r.Children1, "CHILDREN2": r.Children2,
		"CHILDREN3": r.Children3, "CHILDREN4": r.Children4, "CHILDREN5": r.Children5}
	rateCounts := countsOf(rate)
	seen := map[string]bool{}
	for _, field := range []string{"GuestCounts", "RoomStay/GuestCounts"} {
		gc := blocks[field]
		if len(gc) == 0 {
			continue
		}
		v := map[string]string{}
		for _, g := range gc {
			v[strings.ToUpper(trim(g.AgeQualifyingCode))] = g.Count
		}
		got := countsOf(v)
		if got == nil || rateCounts == nil || slices.Equal(got, rateCounts) {
			continue
		}
		msg := fmt.Sprintf("guest counts (%s) differ from the first rate (%s): the rate's counts are sent; check the reservation in V5",
			describeCounts(got), describeCounts(rateCounts))
		if !seen[msg] {
			seen[msg] = true
			b.ps.add(SeverityWarning, field, "", msg)
		}
	}
}

// countsOf reads the counts in guestCountCodes order; empty = 0, nil when one is not a number
// (the rate's own check reports that).
func countsOf(v map[string]string) []int {
	out := make([]int, len(guestCountCodes))
	for i, k := range guestCountCodes {
		t := trim(v[k])
		if t == "" {
			continue
		}
		n, err := strconv.Atoi(t)
		if err != nil {
			return nil
		}
		out[i] = n
	}
	return out
}

// describeCounts writes counts as "4 adults, 1 child" plus the V5 buckets that hold children.
func describeCounts(c []int) string {
	adults := strconv.Itoa(c[0]) + " adults"
	if c[0] == 1 {
		adults = "1 adult"
	}
	s := adults + ", " + children(c[1])
	for i, n := range c[2:] {
		if n != 0 {
			s += fmt.Sprintf(", V5 bucket %d: %d", i+1, n)
		}
	}
	return s
}

func children(n int) string {
	if n == 1 {
		return "1 child"
	}
	return strconv.Itoa(n) + " children"
}

// fitChildAges checks each age against OPERA Cloud's loaded buckets (rule 4): with
// amendChildAges on, an age outside them is sent as the nearest edge (marked warning); off, it
// is an error, so the reservation stops in Check instead of being refused by OHIP. Unknown or
// no buckets: unchanged.
func (b *builder) fitChildAges(in []childAge, opt ReservationOptions) []ChildAge {
	var out []ChildAge
	seen := map[string]bool{}
	for _, a := range in {
		age, fitted := FitChildAge(a.age, opt.ChildBuckets)
		what := fmt.Sprintf("child age %d", a.age)
		if a.assumed != "" {
			what = a.assumed
		}
		msg := ""
		sev := SeverityWarning
		switch {
		case !fitted:
		case opt.AmendChildAges:
			msg = ChildAgeMark + fmt.Sprintf("%s is outside the OPERA Cloud child buckets (%s): sent as %d", what, formatBuckets(opt.ChildBuckets), age)
		default:
			sev = SeverityError
			msg = fmt.Sprintf("%s is outside the OPERA Cloud child buckets (%s): not posted; align the buckets, or switch on Allow amending child ages on the Connection screen", what, formatBuckets(opt.ChildBuckets))
			age = a.age
		}
		if msg != "" && !seen[a.field+msg] {
			seen[a.field+msg] = true
			b.ps.add(sev, a.field, strconv.Itoa(a.age), msg)
		}
		out = append(out, ChildAge{Age: age})
	}
	return out
}

// FitChildAge fits an age to OPERA Cloud's child buckets ([[min,max], …], in order, both ends
// included; docs/child-ages.md rule 4): inside a bucket unchanged; below the lowest, its min;
// above the highest, its max; in a gap, the nearer edge, a tie going to the lower bucket's max.
// No buckets: unchanged. fitted reports a change.
func FitChildAge(age int, buckets [][]int) (int, bool) {
	best, dist := age, -1
	for _, r := range buckets {
		if len(r) != 2 {
			continue
		}
		if age >= r[0] && age <= r[1] {
			return age, false
		}
		edge := r[1]
		if age < r[0] {
			edge = r[0]
		}
		d := edge - age
		if d < 0 {
			d = -d
		}
		// Strictly nearer only: buckets are in order, so a tie keeps the lower bucket's max.
		if dist < 0 || d < dist {
			best, dist = edge, d
		}
	}
	return best, dist >= 0
}

// formatBuckets writes buckets as the Connection screen shows them: "0–5, 6–11".
func formatBuckets(b [][]int) string {
	parts := make([]string, 0, len(b))
	for _, r := range b {
		if len(r) == 2 {
			parts = append(parts, fmt.Sprintf("%d–%d", r[0], r[1]))
		}
	}
	return strings.Join(parts, ", ")
}

// realAges returns the V5 child ages of the rate, else of the guest, with the field they came
// from; an age that is not a whole number 0-17 is reported and the list is not used.
func (b *builder) realAges(rate, guest []oxi.ChildAge) ([]ChildAge, string) {
	in, field := rate, "Rate/ReservationChildAges"
	if len(in) == 0 {
		in, field = guest, "ResGuest/ReservationChildAges"
	}
	var out []ChildAge
	for i, a := range in {
		age, err := strconv.Atoi(trim(a.Age))
		if err != nil || age < 0 || age > 17 {
			b.ps.add(SeverityWarning, fmt.Sprintf("%s/ReservationChildAge[%d]/@childAge", field, i+1), trim(a.Age), "not a child age: the bucket ages are sent")
			return nil, field
		}
		out = append(out, ChildAge{Age: age})
	}
	return out, field
}

func (b *builder) count(field, v string) int {
	v = trim(v)
	if v == "" {
		return 0
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		b.ps.add(SeverityError, field, v, "not a count")
		return 0
	}
	return n
}

// clockTime: a V5 time is hotel local time; 00:00 means "no time" and is left out. The
// original shifted these by +7 hours (decisions.md).
// clockTime is a V5 time of day (expected arrival/departure, transport) as the hotel's local
// clock time without a zone: OHIP reads these fields in the hotel's time zone, and an offset
// made OPERA store the UTC clock time instead (14:00+07:00 read back as 07:00, UAT 915949).
func (b *builder) clockTime(field, v string) string {
	if v = trim(v); v == "" || (len(v) >= 19 && v[11:19] == "00:00:00") {
		return ""
	}
	return b.localDateTime(field, v)
}

// localDateTime is a V5 date-time as the hotel's local time without a zone, for OHIP fields
// that read the hotel's time zone (expected times, transport, trace dates).
func (b *builder) localDateTime(field, v string) string {
	v = trim(v)
	if v == "" {
		return ""
	}
	for _, layout := range v5DateTimeLayouts {
		if t, err := time.Parse(layout, v); err == nil {
			return t.Format("2006-01-02T15:04:05")
		}
	}
	b.ps.add(SeverityWarning, field, v, "not a date-time, left out")
	return ""
}

// paymentMethods: the payment method of the room stay, with the reservation's card as a
// token or card-number placeholder (hard rule 2); the body never holds a card number.
func (b *builder) paymentMethods(x *oxi.Reservation, rs *oxi.RoomStay, rid string, opt ReservationOptions) []ResPaymentMethod {
	if len(rs.PaymentInstructions) == 0 || trim(rs.PaymentInstructions[0].PaymentMethod) == "" {
		return b.defaultPaymentMethod(opt)
	}
	pi := rs.PaymentInstructions[0]
	method := b.code(mapPaymentType, "PaymentInstruction/mfPaymentMethod", pi.PaymentMethod, SeverityError)
	if method == "" {
		return nil
	}
	pm := ResPaymentMethod{FolioView: 1, PaymentMethod: method}
	if card := linkedCard(x.ResCreditCards, pi.ResCreditCardRPH); card != nil {
		var posted bool
		if pm.PaymentCard, posted = b.card(card, rid, method, opt); !posted {
			pm.PaymentMethod = b.cardlessMethod("PaymentInstruction/mfPaymentMethod", method, card, opt)
		}
	}
	return []ResPaymentMethod{pm}
}

// checkMemberships: the V5 memberships a reservation is booked under are read, not sent
// (phase 17k). OPERA Cloud drops reservationMemberships in the create body, with or without
// membershipIdNo, and shows the guest profile's memberships on the reservation by itself (UAT
// 918571, 918590). So only a selected membership missing from the guest profile, which would
// be lost, is reported.
func (b *builder) checkMemberships(x *oxi.Reservation, rs *oxi.RoomStay) {
	linked := strings.FieldsFunc(rs.SelectedMembershipRPHs, func(r rune) bool { return r == ',' || r == ' ' })
	var onGuest []oxi.Membership
	for _, rp := range x.ResProfiles {
		if rp.Profile != nil && strings.EqualFold(trim(rp.Profile.ProfileType), "GUEST") {
			onGuest = rp.Profile.Memberships
			break
		}
	}
	for i, m := range x.SelectedMemberships {
		if len(linked) > 0 && !slices.Contains(linked, trim(m.RPH)) {
			continue
		}
		if !slices.ContainsFunc(onGuest, func(g oxi.Membership) bool {
			return trim(g.AccountID) == trim(m.AccountID) && strings.EqualFold(trim(g.ProgramCode), trim(m.ProgramCode))
		}) {
			b.ps.add(SeverityWarning, fmt.Sprintf("SelectedMemberships/SelectedMembership[%d]", i+1), trim(m.ProgramCode),
				"the reservation is booked under a membership that is not on its guest profile; OPERA Cloud shows only the guest's memberships, so it is not migrated")
		}
	}
}

// transport sends a V5 arrival or departure transport only when it holds more than the bare
// stay date V5 writes into almost every reservation (transportTime at 00:00): a transport ID
// (flight), a type (TransportTypesMapping; unmapped = error), the required flag, a real time,
// or the pickup location, sent as the comment (phase 17j). The location is the V5 station
// (Changi), so it is also sent as stationCode, free text in OPERA Cloud (no list of values);
// one over 20 characters stays in the comment only. transportID goes as V5 has it
// ("SQ121/": transport number / carrier, carrier nearly always empty) to both transportCode
// and carrierCode; the carrier keeps the first 20 characters of a longer one (user decisions
// 2026-11-30).
func (b *builder) transport(field string, t *oxi.Transport) *TransportInfo {
	if t == nil {
		return nil
	}
	out := TransportInfo{
		Comments:      b.textField(field+"/locationCode", t.Location, 2000),
		DateTime:      b.clockTime(field+"/transportTime", t.Time),
		TransportCode: b.textField(field+"/transportID", t.ID, 20),
	}
	out.CarrierCode = trim(t.ID)
	if r := []rune(out.CarrierCode); len(r) > 20 {
		out.CarrierCode = string(r[:20])
		b.ps.add(SeverityWarning, field+"/transportID", "", "over 20 characters: the carrier code gets the first 20")
	}
	if loc := trim(t.Location); utf8.RuneCountInString(loc) > 20 {
		b.ps.add(SeverityWarning, field+"/locationCode", "", "over 20 characters, not sent as station code (kept in the comment)")
	} else {
		out.StationCode = loc
	}
	if trim(t.Type) != "" {
		out.Type = b.code(mapTransportType, field+"/@transportType", t.Type, SeverityError)
	}
	if trim(t.Required) != "" {
		out.TransportationReqd = ptr(b.flag(field+"/mftransportRequired", t.Required))
	}
	if out == (TransportInfo{}) {
		return nil
	}
	return &out
}

// paymentWindows sends the payment methods of the further V5 folio windows (phase 17i) as
// more reservationPaymentMethods with their folioView; window 1 comes from the payment
// instruction, so a V5 window numbered 1 (or not a number 2-8) is reported, not sent twice. A
// card goes as the token placeholder only, like window 1's (hard rule 2).
func (b *builder) paymentWindows(in []oxi.PaymentWindow, rid string, opt ReservationOptions) []ResPaymentMethod {
	var out []ResPaymentMethod
	seen := map[int]bool{1: true}
	for i, w := range in {
		f := fmt.Sprintf("ResGuest/PaymentWindows/PaymentWindow[%d]", i+1)
		window, err := strconv.Atoi(trim(w.Folio))
		if err != nil || window < 2 || window > 8 || seen[window] {
			b.ps.add(SeverityWarning, f+"/@folio", trim(w.Folio), "payment window not migrated: window 1 comes from the payment instruction, and windows 2 to 8 once each")
			continue
		}
		if trim(w.PaymentMethod) == "" {
			continue
		}
		method := b.code(mapPaymentType, f+"/mfPaymentMethod", w.PaymentMethod, SeverityError)
		if method == "" {
			continue
		}
		seen[window] = true
		pm := ResPaymentMethod{FolioView: window, PaymentMethod: method}
		if w.CreditCard != nil && trim(w.CreditCard.Number) != "" {
			var posted bool
			if pm.PaymentCard, posted = b.card(w.CreditCard, rid, method, opt); !posted {
				pm.PaymentMethod = b.cardlessMethod(f+"/mfPaymentMethod", method, w.CreditCard, opt)
			}
		}
		out = append(out, pm)
	}
	return out
}

// defaultPaymentMethod: OPERA Cloud needs a payment method on folio window 1 ("Payment
// method for Window 1 is required", RSV01314 on UAT). Without one in V5 the setting
// defaultPaymentMethod is sent (warning), or the reservation is an error before posting.
func (b *builder) defaultPaymentMethod(opt ReservationOptions) []ResPaymentMethod {
	const field = "PaymentInstruction/mfPaymentMethod"
	code := trim(opt.DefaultPaymentMethod)
	if code == "" {
		b.ps.add(SeverityError, field, "", "reservation has no payment method and the setting defaultPaymentMethod is not set")
		return nil
	}
	if inCloud := b.inCloud(mapPaymentType); inCloud != nil && !inCloud(code) {
		b.ps.add(SeverityError, field, code, "defaultPaymentMethod is not in the cloud catalogue")
		return nil
	}
	b.ps.add(SeverityWarning, field, code, "no payment method in V5: defaultPaymentMethod "+code+" is sent")
	return []ResPaymentMethod{{FolioView: 1, PaymentMethod: code}}
}

// linkedCard finds the card the payment instruction points to, or the first card.
func linkedCard(cards []oxi.ResCreditCard, rph string) *oxi.CreditCard {
	for i := range cards {
		if cards[i].CreditCard != nil && trim(cards[i].ResCreditCardRPH) == trim(rph) && trim(rph) != "" {
			return cards[i].CreditCard
		}
	}
	for i := range cards {
		if cards[i].CreditCard != nil {
			return cards[i].CreditCard
		}
	}
	return nil
}

// card gives the card of a payment method in the order of decisions.md 2026-10-31: the
// provider token, else the export's card number (setting postCardNumbers), else nothing
// (posted false: the caller sends defaultPaymentMethod in place of the card method). method
// is the cloud payment method of the card.
func (b *builder) card(c *oxi.CreditCard, rid, method string, opt ReservationOptions) (*ResPaymentCard, bool) {
	last4 := c.Last4()
	if last4 == "" {
		b.ps.add(SeverityWarning, "ResCreditCard/CreditCard/creditCardNumber", "", "card has no last 4 digits; not posted")
		return nil, false
	}
	const field = "ResCreditCard/CreditCard"
	if opt.HasToken == nil || opt.HasToken(rid, last4) {
		return &ResPaymentCard{
			CardHolderName:        trim(c.HolderName),
			CardNumber:            TokenPlaceholder(rid, last4),
			CardNumberLast4Digits: last4,
			CardOrToken:           "Token",
			ExpirationDate:        b.date("ResCreditCard/CreditCard/creditCardExpire", c.Expire),
		}, true
	}
	if opt.HasCardNumber != nil && opt.HasCardNumber(rid, last4) {
		// The shape of the hotel's working request (UAT HRSSG 2026-10-31): cardOrToken Token,
		// cardType the card brand, cardNumberMasked. With cardOrToken CardNumber and the
		// spec's cardType (Va) OPERA Cloud answered 201 and stored no payment at all.
		brand := opt.OverwriteCardType
		if brand != "" {
			b.ps.add(SeverityWarning, field, "*"+last4, "cardType sent as "+brand+", not the card's brand (setting overwriteCardType)")
		} else {
			brand = b.cardBrand(c, rid, method, opt)
		}
		if brand == "" {
			// Hard rule 1: no cardType guessed or left empty; the reservation is not posted.
			b.ps.add(SeverityError, "ResCreditCard/CreditCard/creditCardCode", "*"+last4,
				"card brand unknown: the card value has no brand in its first digits, and neither the V5 card type "+
					trim(c.Code)+" nor the payment method "+method+" is a brand (VA, MC, AX, JC, DC, DS, CU); add the card type to the setting cardBrands")
			return nil, true
		}
		if opt.CardAsIs != nil && opt.CardAsIs(rid, last4) {
			b.ps.add(SeverityWarning, field, "*"+last4, "no token in the token file: the masked card value from the export is sent as is (setting postCardNumbers); it cannot be charged, add the card in OPERA Cloud")
		} else {
			b.ps.add(SeverityWarning, field, "*"+last4, "no token in the token file: the card number from the export is sent (setting postCardNumbers)")
		}
		return &ResPaymentCard{
			CardHolderName:   trim(c.HolderName),
			CardNumber:       CardPlaceholder(rid, last4),
			CardNumberMasked: "XXXXXXXXXXXX" + last4,
			CardOrToken:      "Token",
			CardType:         brand,
			ExpirationDate:   b.date("ResCreditCard/CreditCard/creditCardExpire", c.Expire),
		}, true
	}
	b.ps.add(SeverityWarning, field, "*"+last4, "no token in the token file; card not posted")
	return nil, false
}

// cardBrand: the cardType of a card sent from the export (decisions.md 2026-11-25). OPERA
// Cloud takes a brand only, not the hotel's payment method (PLVA: OPERAWS-GEN01242), so it is
// the brand of the number's first digits, else the V5 card type when it is a brand or is in the
// hotel's table (setting cardBrands, phase 39a), else the cloud payment method when that code is
// a brand; "" when none is.
func (b *builder) cardBrand(c *oxi.CreditCard, rid, method string, opt ReservationOptions) string {
	if opt.CardBrand != nil {
		if brand := opt.CardBrand(rid, c.Last4()); brand != "" {
			return brand
		}
	}
	if brand := oxi.BrandOf(c.Code, opt.CardBrands); brand != "" {
		return brand
	}
	return oxi.BrandOfCode(method)
}

// cardlessMethod: the V5 method of a card that is not posted. A card method without its card
// makes OPERA Cloud refuse the check-in (FOF00073, UAT 2026-10-31), so defaultPaymentMethod
// is sent in its place when it is set.
func (b *builder) cardlessMethod(field, method string, c *oxi.CreditCard, opt ReservationOptions) string {
	card := method
	if l := c.Last4(); l != "" {
		card += " *" + l
	}
	code := trim(opt.DefaultPaymentMethod)
	if code == "" {
		b.ps.add(SeverityWarning, field, method, "card "+card+" not posted: "+method+" is sent without a card, and OPERA Cloud needs a card to check in; set defaultPaymentMethod or add the card in OPERA Cloud")
		return method
	}
	if inCloud := b.inCloud(mapPaymentType); inCloud != nil && !inCloud(code) {
		b.ps.add(SeverityError, field, code, "defaultPaymentMethod is not in the cloud catalogue")
		return method
	}
	b.ps.add(SeverityWarning, field, method, "card "+card+" not posted: defaultPaymentMethod "+code+" is sent in place of "+method+"; add the card in OPERA Cloud")
	return code
}

// CardPlaceholder is the card number sent in a body for a card posted from the export; the
// post swaps it for the number inside the HTTP request only, so no number reaches files,
// logs or the store.
func CardPlaceholder(reservationID, last4 string) string {
	return "{{card:" + reservationID + ":" + last4 + "}}"
}

// CardPlaceholderPattern matches CardPlaceholder output.
var CardPlaceholderPattern = regexp.MustCompile(`\{\{card:([^:}]+):(\d{4})\}\}`)

// TokenPlaceholder is the card number sent in every body; phase 8 replaces it with the
// provider token only inside the HTTP request, so no token reaches output files or logs.
func TokenPlaceholder(reservationID, last4 string) string {
	return "{{token:" + reservationID + ":" + last4 + "}}"
}

// TokenPlaceholderPattern matches TokenPlaceholder output.
var TokenPlaceholderPattern = regexp.MustCompile(`\{\{token:([^:}]+):(\d{4})\}\}`)

func (b *builder) resComments(in []oxi.ResComment, skipSystem bool) []ResCommentInfo {
	var out []ResCommentInfo
	for i, c := range in {
		f := fmt.Sprintf("ResComments/ResComment[%d]", i+1)
		typ := trim(c.CommentType)
		if skipSystem && strings.EqualFold(typ, "SYSTEM") {
			continue // PARTY=, RATE_FIXED=, HOTEL_DATE=: V5 bookkeeping, not guest notes
		}
		text := trim(c.Comment)
		if text == "" {
			continue
		}
		out = append(out, ResCommentInfo{Comment: ResComment{
			CommentTitle:         commentTitle,
			CreateDateTime:       b.dateTime(f+"/mfcommentDate", c.CommentDate),
			CreatorID:            trim(c.OriginatorCode),
			NotificationLocation: b.code(mapCommentLoc, f+"/mfcommentType", typ, SeverityError),
			Text:                 CommentText{Value: text},
			Type:                 b.code(mapCommentType, f+"/mfcommentType", typ, SeverityError),
		}})
	}
	return out
}

// resPreferences: group from the V5 request type, code from the request code (known bug 5);
// the request comment becomes the description.
func (b *builder) resPreferences(in []oxi.SpecialRequest) []ResPreferenceGroup {
	var groups []ResPreferenceGroup
	index := map[string]int{}
	for i, r := range in {
		f := fmt.Sprintf("SpecialRequests/SpecialRequest[%d]", i+1)
		if trim(r.RequestCode) == "" {
			continue
		}
		if trim(r.Type) == "" {
			b.ps.add(SeverityError, f+"/@mfSpecialRequestType", trim(r.RequestCode), "preference has no type, so no group")
			continue
		}
		group, code, ok := b.preference(f, r.Type, r.RequestCode)
		if !ok {
			continue
		}
		at, ok := index[group]
		if !ok {
			at = len(groups)
			index[group] = at
			groups = append(groups, ResPreferenceGroup{PreferenceType: group})
		}
		groups[at].Preference = append(groups[at].Preference, ResPreference{Description: trim(r.RequestComments), PreferenceValue: code})
	}
	return groups
}

// alertAreas: V5 area names to OHIP alert areas.
var alertAreas = map[string]string{"RESERVATION": "Reservation", "CHECK-IN": "CheckIn", "CHECKIN": "CheckIn", "CHECK-OUT": "CheckOut", "CHECKOUT": "CheckOut"}

func (b *builder) alerts(in []oxi.Alert) []ResAlert {
	var out []ResAlert
	for i, a := range in {
		f := fmt.Sprintf("ReservationAlerts/ReservationAlert[%d]", i+1)
		code := b.code(mapAlert, f+"/alertCode", a.AlertCode, SeverityError)
		if code == "" {
			continue
		}
		area, ok := alertAreas[strings.ToUpper(trim(a.AlertArea))]
		if !ok && trim(a.AlertArea) != "" {
			b.ps.add(SeverityWarning, f+"/alertArea", trim(a.AlertArea), "unknown alert area, left out")
		}
		// Screen alert only, as the original sent it.
		out = append(out, ResAlert{Area: area, Code: code, Description: trim(a.AlertDescription), ScreenNotification: true})
	}
	return out
}

func (b *builder) traces(in []oxi.Trace, businessDate string) []ResTrace {
	var out []ResTrace
	for i, t := range in {
		f := fmt.Sprintf("ReservationTraces/ReservationTrace[%d]", i+1)
		dept := b.code(mapDepartment, f+"/traceDepartment", t.TraceDepartment, SeverityError)
		// traceOn reads the hotel's time zone (rsv.json); an offset shifts it, as it did the
		// expected times (decisions.md 2026-10-27).
		on := b.localDateTime(f+"/traceDate", t.TraceDate)
		if dept == "" || on == "" {
			if trim(t.TraceDepartment) == "" {
				b.ps.add(SeverityError, f+"/traceDepartment", "", "trace has no department")
			}
			continue
		}
		if businessDate != "" && firstN(on, 10) < businessDate {
			// decisions.md 2026-10-16: OPERA answers HTTP 500 (OPERAWS-ODE09997) to the whole
			// reservation when a trace is dated before the business date.
			b.ps.add(SeverityWarning, f+"/traceDate", "", "trace dated "+firstN(on, 10)+", before the business date "+businessDate+": not migrated")
			continue
		}
		out = append(out, ResTrace{DepartmentID: dept, ResolveInfo: b.traceResolve(f, t), TimeInfo: TraceTimeInfo{TraceOn: on}, TraceText: trim(t.TraceText)})
	}
	return out
}

// traceResolve is the resolved date and user of a trace resolved in V5 (phase 17p); nil for an
// open trace. OHIP takes the date only; a resolver without a date is not sent.
func (b *builder) traceResolve(f string, t oxi.Trace) *TraceResolve {
	if trim(t.Resolved) == "" {
		return nil
	}
	on := b.date(f+"/resolved", firstN(trim(t.Resolved), 10))
	if on == "" {
		return nil
	}
	return &TraceResolve{ResolvedBy: b.textField(f+"/resolvedUser", t.ResolvedUser, 40), ResolvedOn: on}
}

func (b *builder) inventoryItems(in []oxi.InventoryItem) *ResInventoryItems {
	var out []ResInventoryItem
	for i, it := range in {
		f := fmt.Sprintf("InventoryItems/InventoryItem[%d]", i+1)
		code := b.code(mapInvItem, f+"/item", it.Item, SeverityError)
		if code == "" {
			continue
		}
		q := b.count(f+"/quantity", it.Quantity)
		if q == 0 {
			q = 1
		}
		item := ResInventoryItem{Item: InventoryItemCode{Code: code}, Quantity: q}
		span := DateRange{Start: b.date(f+"/beginDate", firstN(trim(it.BeginDate), 10)), End: b.date(f+"/endDate", firstN(trim(it.EndDate), 10))}
		if span != (DateRange{}) {
			item.TimeSpan = &span
		}
		out = append(out, item)
	}
	if len(out) == 0 {
		return nil
	}
	return &ResInventoryItems{Item: out}
}

// udfStamps: UDFC14 = <prefix>-<V5 reservation ID>, UDFC15 = <prefix>-<V5 guest profile ID>,
// as the original stamped them, so cloud reservations can be traced back to V5.
func udfStamps(opt ReservationOptions, rid, guestID string) *UserDefinedFields {
	prefix := opt.UDFStampPrefix
	if prefix == "" {
		prefix = opt.HotelID
	}
	var u []UDF
	if rid != "" {
		u = append(u, UDF{Name: "UDFC14", Value: prefix + "-" + rid})
	}
	if guestID != "" {
		u = append(u, UDF{Name: "UDFC15", Value: prefix + "-" + guestID})
	}
	if len(u) == 0 {
		return nil
	}
	return &UserDefinedFields{CharacterUDFs: u}
}

// resPackages sends the stand-alone V5 packages (Services; RateServices come with the rate
// code, decisions.md 2026-10-09). V5 beginDate..endDate are inclusive consumption dates. They
// are kept inside the posted stay (arrival, which for an in-house stay is the business date,
// to departure): a package left with no date in the stay is not sent (warning).
func (b *builder) resPackages(in []oxi.Service, arrival, departure string, created func(string) string) []ResPackage {
	var out []ResPackage
	for i, s := range in {
		f := fmt.Sprintf("Services/Service[%d]", i+1)
		v5 := trim(s.ServiceInventoryCode)
		if v5 == "" {
			b.ps.add(SeverityError, f+"/serviceInventoryCode", "", "package has no code")
			continue
		}
		code := ""
		if created != nil {
			code = created(v5)
		}
		if code == "" {
			code = b.code(mapPackage, f+"/serviceInventoryCode", v5, SeverityError)
		}
		start, end := b.serviceDates(f, &s)
		if code == "" || start == "" || end == "" {
			continue
		}
		if arrival != "" && start < arrival {
			start = arrival
		}
		if departure != "" && end > departure {
			b.ps.add(SeverityWarning, f+"/ServicePrices", end, "package ends after the departure "+departure+": ends on the departure")
			end = departure
		}
		if start > end {
			b.ps.add(SeverityWarning, f+"/ServicePrices", v5, "package has no date in the stay "+arrival+".."+departure+": not migrated")
			continue
		}
		q := b.count(f+"/quantity", s.Quantity)
		if q == 0 {
			q = 1
		}
		out = append(out, ResPackage{PackageCode: code, StartDate: start, EndDate: end, ConsumptionDetails: PackageConsumption{DefaultQuantity: q}})
	}
	return out
}

// serviceDates: the first and last ServicePrice date. Only without them TimeSpan start +
// numberOfTimeUnits is used; every sample has ServicePrices, and its unit count does not
// always match their dates, so the dates win.
func (b *builder) serviceDates(f string, s *oxi.Service) (string, string) {
	var start, end string
	for i, p := range s.ServicePrices {
		pf := fmt.Sprintf("%s/ServicePrices/ServicePrice[%d]", f, i+1)
		if d := b.date(pf+"/beginDate", firstN(trim(p.BeginDate), 10)); d != "" && (start == "" || d < start) {
			start = d
		}
		if d := b.date(pf+"/endDate", firstN(trim(p.EndDate), 10)); d != "" && d > end {
			end = d
		}
	}
	if start != "" && end != "" {
		return start, end
	}
	if s.TimeSpan != nil {
		if t, n, ok := b.spanMin(f+"/TimeSpan", s.TimeSpan, 0); ok { // 0 days: on a day use
			return t.Format(time.DateOnly), t.AddDate(0, 0, n).Format(time.DateOnly)
		}
	}
	b.ps.add(SeverityError, f, trim(s.ServiceInventoryCode), "package has no dates")
	return "", ""
}

// cancelPenalties sends no V5 cancellation or deposit rule (phase 17d, decisions.md
// 2026-10-27): a rule V5 attached from the rate code (manualRule 0, every rule seen so far) is
// left to OPERA Cloud, which applies the rate plan's policy on create; a manual rule is
// reported so the hotel adds it by hand, until an export with one and a working request exist.
func (b *builder) cancelPenalties(in []oxi.CancelPenalty) {
	for i, c := range in {
		if !yes(c.ManualRule) {
			continue
		}
		amount := ""
		if c.Amount != nil && trim(c.Amount.ValueNum) != "" {
			amount = ", amount " + trim(c.Amount.ValueNum) + " " + trim(c.Amount.CurrencyCode)
		}
		b.ps.add(SeverityWarning, fmt.Sprintf("RoomStay/CancelPenalties/CancelPenalty[%d]", i+1), trim(c.RuleCode),
			fmt.Sprintf("manual %s rule not migrated (deadline %s%s): add it in OPERA Cloud", strings.ToLower(trim(c.RuleType)), firstN(trim(c.CancelByDate), 10), amount))
	}
}

// resUDFs puts the V5 reservation UDFs (read as profile UDFs are) before the stamps. A column
// sent twice keeps its first value; a V5 value in a stamp column gives way to the stamp, since
// the stamps trace cloud reservations back to V5 (decisions.md 2026-10-26).
func (b *builder) resUDFs(in []oxi.Udf, stamps *UserDefinedFields) *UserDefinedFields {
	stamped := map[string]bool{}
	if stamps != nil {
		for _, s := range stamps.CharacterUDFs {
			stamped[s.Name] = true
		}
	}
	var out []UDF
	seen := map[string]bool{}
	if v5 := b.udfs(in); v5 != nil {
		for _, u := range v5.CharacterUDFs {
			name := strings.ToUpper(u.Name)
			switch {
			case stamped[name]:
				b.ps.add(SeverityWarning, "Udfs/Udf", u.Name, "V5 value left out: the column holds the tool's V5 ID stamp")
			case seen[name]:
				b.ps.add(SeverityWarning, "Udfs/Udf", u.Name, "column given twice: the first value is sent")
			default:
				seen[name] = true
				out = append(out, UDF{Name: name, Value: u.Value})
			}
		}
	}
	if stamps != nil {
		out = append(out, stamps.CharacterUDFs...)
	}
	if len(out) == 0 {
		return nil
	}
	return &UserDefinedFields{CharacterUDFs: out}
}

func firstSet(vs ...string) string {
	for _, v := range vs {
		if trim(v) != "" {
			return v
		}
	}
	return ""
}

func planField(p *oxi.RatePlan, get func(*oxi.RatePlan) string) string {
	if p == nil {
		return ""
	}
	return get(p)
}

func firstN(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
