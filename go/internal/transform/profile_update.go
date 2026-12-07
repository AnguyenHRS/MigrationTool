package transform

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Profile update (phase 19b, decisions.md 2026-10-31, user decisions 2026-11-02). A profile
// already in OPERA Cloud whose export changed is sent again with putProfile, in the shape of
// Oracle's "Put Profile (update)" samples (docs/ohip-templates/putProfile.jsonc). putProfile is a
// delta and its sub-records decide by their cloud id:
//   - content + id + type: updated in place;
//   - content, no id: added (so a sub-record re-sent without its id is a duplicate);
//   - id + type only: removed.
// Hence every V5 address, phone, e-mail, URL and ID document carries the id of the cloud
// record it replaces; one with no cloud counterpart is added; a cloud record V5 no longer has
// is left (warning) and never sent id-only, unless it is a duplicate (phase 59d, decisions.md
// 2026-12-07 (4)): an address, phone, e-mail or note with the same type and value as another
// record of the profile is removed id-only with the changed notes, before the update. Memberships are only added (putProfile refuses to
// change a membership number, CRM00052, and re-posting one fails, known bug 4). A note with the
// same type and title but new text is removed (id-only, its own PUT first) and added again.

// PutProfileBody is the putProfile body of an update. A company goes under profileDetails too
// (Oracle's "Put Company Profile" sample).
type PutProfileBody struct {
	ProfileDetails PutProfileDetails `json:"profileDetails"`
	ProfileIDList  []IDRef           `json:"profileIdList"`
}

// PutProfileDetails is crm.json profileType as the update sends it: the create's
// ProfileDetails with the sub-record lists carrying cloud ids. Left out: keywords and
// preferences (own steps, 17e/17r), commissionInfoList (dropped by OPERA, 17m) and the
// create's createDateTime/creatorId.
type PutProfileDetails struct {
	Addresses              *PutAddresses        `json:"addresses,omitempty"`
	Comments               *PutComments         `json:"comments,omitempty"`
	Company                *Company             `json:"company,omitempty"`
	Customer               *PutCustomer         `json:"customer,omitempty"`
	Emails                 *PutEmails           `json:"emails,omitempty"`
	MailingActions         *MailingActions      `json:"mailingActions,omitempty"`
	MarkAsRecentlyAccessed *bool                `json:"markAsRecentlyAccessed,omitempty"`
	MarkForHistory         *bool                `json:"markForHistory,omitempty"`
	PrivacyInfo            *PrivacyInfo         `json:"privacyInfo,omitempty"`
	ProfileMemberships     *ProfileMemberships  `json:"profileMemberships,omitempty"`
	ProfileRestrictions    *ProfileRestrictions `json:"profileRestrictions,omitempty"`
	ProfileType            string               `json:"profileType,omitempty"`
	RegisteredProperty     string               `json:"registeredProperty,omitempty"`
	RequestForHotel        string               `json:"requestForHotel,omitempty"`
	StatusCode             string               `json:"statusCode,omitempty"`
	Telephones             *PutTelephones       `json:"telephones,omitempty"`
	URLs                   *PutURLs             `json:"uRLs,omitempty"`
	UserDefinedFields      *UserDefinedFields   `json:"userDefinedFields,omitempty"`
}

// PutCustomer is Customer with ID documents carrying their cloud ids.
type PutCustomer struct {
	BirthDate       string              `json:"birthDate,omitempty"`
	BirthPlace      string              `json:"birthPlace,omitempty"`
	CompanyInfo     *CompanyInfo        `json:"companyInfo,omitempty"`
	Gender          string              `json:"gender,omitempty"`
	Identifications *PutIdentifications `json:"identifications,omitempty"`
	Language        string              `json:"language,omitempty"`
	Nationality     string              `json:"nationality,omitempty"`
	PersonName      []PersonName        `json:"personName,omitempty"` // left out by an add-only update with no name part to fill
	Profession      string              `json:"profession,omitempty"`
	VipStatus       string              `json:"vipStatus,omitempty"`
}

type PutAddresses struct {
	AddressInfo []PutAddressInfo `json:"addressInfo"`
}

type PutAddressInfo struct {
	Address *Address `json:"address,omitempty"`
	ID      string   `json:"id,omitempty"`
	Type    string   `json:"type,omitempty"`
}

type PutTelephones struct {
	TelephoneInfo []PutTelephoneInfo `json:"telephoneInfo"`
}

type PutTelephoneInfo struct {
	ID        string     `json:"id,omitempty"`
	Telephone *Telephone `json:"telephone,omitempty"`
	Type      string     `json:"type,omitempty"`
}

type PutEmails struct {
	EmailInfo []PutEmailInfo `json:"emailInfo"`
}

type PutEmailInfo struct {
	Email *Email `json:"email,omitempty"`
	ID    string `json:"id,omitempty"`
	Type  string `json:"type,omitempty"`
}

type PutURLs struct {
	URLInfo []PutURLInfo `json:"uRLInfo"`
}

type PutURLInfo struct {
	ID   string `json:"id,omitempty"`
	Type string `json:"type,omitempty"`
	URL  *URL   `json:"url,omitempty"`
}

type PutIdentifications struct {
	IdentificationInfo []PutIdentificationInfo `json:"identificationInfo"`
}

type PutIdentificationInfo struct {
	ID             string          `json:"id,omitempty"`
	Identification *Identification `json:"identification,omitempty"`
	Type           string          `json:"type,omitempty"`
}

type PutComments struct {
	CommentInfo []PutCommentInfo `json:"commentInfo"`
}

// PutCommentInfo is a note to add (Comment, no id) or to remove (id + type only).
type PutCommentInfo struct {
	Comment *ProfileNote `json:"comment,omitempty"`
	ID      string       `json:"id,omitempty"`
	Type    string       `json:"type,omitempty"`
}

// Sub-record kinds, for the read-back counts and messages.
const (
	KindAddress        = "address"
	KindTelephone      = "phone"
	KindEmail          = "e-mail"
	KindURL            = "URL"
	KindIdentification = "ID document"
	KindMembership     = "membership"
	KindComment        = "note"
)

var subKinds = []string{KindAddress, KindTelephone, KindEmail, KindURL, KindIdentification, KindMembership, KindComment}

// CloudRecord is one sub-record of a cloud profile: its id and type as getProfile returns them
// (sent back unchanged), its match key and its normalised content.
type CloudRecord struct {
	ID, Type, Key, Content string
	Detail                 string // memberships: level and expiry, to report a change
	Hotel                  string // notes: hotelId, "" = a global note (phase 48)
	Primary                bool   // addresses, phones, e-mails: primaryInd (phase 59d: the copy kept)
}

// CloudProfile is what a profile update needs from getProfile.
type CloudProfile struct {
	Records                         map[string][]CloudRecord // kind -> records, in cloud order
	Surname, GivenName, CompanyName string
	// Read for the add-only update (phase 48): the primary name as getProfile returns it, the
	// customer's single values by field name (birthDate, gender, language, nationality,
	// vipStatus) and the character UDFs by name; empty values are left out.
	PrimaryName *PersonName
	Fields      map[string]string
	UDFs        map[string]string
}

// cloudDetails decodes the parts of getProfile's profileDetails the update reads.
type cloudDetails struct {
	Addresses struct {
		AddressInfo []struct {
			Address Address `json:"address"`
			ID      string  `json:"id"`
			Type    string  `json:"type"`
		} `json:"addressInfo"`
	} `json:"addresses"`
	Comments struct {
		CommentInfo []struct {
			Comment ProfileNote `json:"comment"`
			ID      string      `json:"id"`
			Type    string      `json:"type"`
		} `json:"commentInfo"`
	} `json:"comments"`
	Company  *Company `json:"company"`
	Customer *struct {
		Identifications struct {
			IdentificationInfo []struct {
				Identification Identification `json:"identification"`
				ID             string         `json:"id"`
				Type           string         `json:"type"`
			} `json:"identificationInfo"`
		} `json:"identifications"`
		PersonName  []PersonName `json:"personName"`
		BirthDate   string       `json:"birthDate"`
		Gender      string       `json:"gender"`
		Language    string       `json:"language"`
		Nationality string       `json:"nationality"`
		VipStatus   string       `json:"vipStatus"`
	} `json:"customer"`
	UserDefinedFields *struct {
		CharacterUDFs []UDF `json:"characterUDFs"`
	} `json:"userDefinedFields"`
	Emails struct {
		EmailInfo []struct {
			Email Email  `json:"email"`
			ID    string `json:"id"`
			Type  string `json:"type"`
		} `json:"emailInfo"`
	} `json:"emails"`
	ProfileMemberships struct {
		ProfileMembership []Membership `json:"profileMembership"`
	} `json:"profileMemberships"`
	Telephones struct {
		TelephoneInfo []struct {
			ID        string    `json:"id"`
			Telephone Telephone `json:"telephone"`
			Type      string    `json:"type"`
		} `json:"telephoneInfo"`
	} `json:"telephones"`
	URLs struct {
		URLInfo []struct {
			ID   string `json:"id"`
			Type string `json:"type"`
			URL  URL    `json:"url"`
		} `json:"uRLInfo"`
	} `json:"uRLs"`
}

// ParseCloudProfile reads getProfile's profileDetails (ohip.Client.ProfileForUpdate).
func ParseCloudProfile(raw json.RawMessage) (CloudProfile, error) {
	var d cloudDetails
	if err := json.Unmarshal(raw, &d); err != nil {
		return CloudProfile{}, fmt.Errorf("profileDetails: %w", err)
	}
	c := CloudProfile{Records: map[string][]CloudRecord{}, Fields: map[string]string{}, UDFs: map[string]string{}}
	add := func(kind string, r CloudRecord) { c.Records[kind] = append(c.Records[kind], r) }
	for _, a := range d.Addresses.AddressInfo {
		add(KindAddress, CloudRecord{ID: a.ID, Type: idType(a.Type, a.Address.Type), Key: addressKey(a.Address), Content: addressContent(a.Address), Primary: a.Address.PrimaryInd})
	}
	for _, t := range d.Telephones.TelephoneInfo {
		add(KindTelephone, CloudRecord{ID: t.ID, Type: idType(t.Type, t.Telephone.PhoneUseType, t.Telephone.PhoneTechType), Key: phoneKey(t.Telephone), Content: phoneContent(t.Telephone), Primary: t.Telephone.PrimaryInd})
	}
	for _, e := range d.Emails.EmailInfo {
		add(KindEmail, CloudRecord{ID: e.ID, Type: idType(e.Type, e.Email.Type), Key: norm(e.Email.Type), Content: norm(e.Email.EmailAddress), Primary: e.Email.PrimaryInd})
	}
	for _, u := range d.URLs.URLInfo {
		add(KindURL, CloudRecord{ID: u.ID, Type: idType(u.Type, u.URL.Type), Key: norm(u.URL.Type), Content: norm(u.URL.Value)})
	}
	if d.Customer != nil {
		for _, i := range d.Customer.Identifications.IdentificationInfo {
			// getProfile answers idNumber in full (idNumberMasked apart, UAT 2026-11-02), so the
			// number decides which cloud document a V5 one replaces.
			add(KindIdentification, CloudRecord{ID: i.ID, Type: i.Type, Key: norm(i.Identification.IDType), Content: norm(i.Identification.IDNumber)})
		}
		if n, ok := primaryName(d.Customer.PersonName); ok {
			c.Surname, c.GivenName = n.Surname, n.GivenName
			c.PrimaryName = &n
		}
		cu := d.Customer
		for k, v := range map[string]string{"birthDate": cu.BirthDate, "gender": cu.Gender, "language": cu.Language, "nationality": cu.Nationality, "vipStatus": cu.VipStatus} {
			if v = strings.TrimSpace(v); v != "" {
				c.Fields[k] = v
			}
		}
	}
	if d.UserDefinedFields != nil {
		for _, u := range d.UserDefinedFields.CharacterUDFs {
			if v := strings.TrimSpace(u.Value); v != "" {
				c.UDFs[strings.ToUpper(strings.TrimSpace(u.Name))] = v
			}
		}
	}
	if d.Company != nil {
		c.CompanyName = d.Company.CompanyName
	}
	for _, m := range d.ProfileMemberships.ProfileMembership {
		add(KindMembership, CloudRecord{Key: norm(m.MembershipType), Content: norm(m.MembershipID), Detail: membershipDetail(m)})
	}
	for _, n := range d.Comments.CommentInfo {
		add(KindComment, CloudRecord{ID: n.ID, Type: n.Type, Key: noteKey(n.Comment), Content: norm(n.Comment.Text.Value), Hotel: strings.TrimSpace(n.Comment.HotelID)})
	}
	return c, nil
}

// UpdateExpect is what the read-back after the update must find.
type UpdateExpect struct {
	Counts map[string]int      // kind -> records after the update
	Values map[string][]string // kind -> key + content of every record sent
	// Removed: kind -> cloud ids that must be gone (changed notes; duplicates, phase 59d).
	Removed   map[string][]string
	Surname   string
	GivenName string
	Company   string
	// Fields: single values the add-only update filled (phase 48): a customer field by its name,
	// "udf:<NAME>" for a UDF, "name:<part>" for a name part.
	Fields map[string]string
}

// ProfileUpdate builds the update of create body b (as posted) against cloud profile c.
// removals is the putProfile that removes changed notes, sent and read back first (nil when no
// note changed); update is the whole profile. hotelID is the run's OPERA Cloud hotel: only its
// local notes and the global ones are compared; another hotel's notes are never touched.
func ProfileUpdate(b *ProfileBody, c CloudProfile, profileID, hotelID string) (removals *PutProfileBody, update PutProfileBody, want UpdateExpect, ps []Problem) {
	var pr problems
	d := b.ProfileDetails
	if b.CompanyDetails != nil {
		d = b.CompanyDetails
	}
	ids := []IDRef{{ID: profileID, Type: "Profile"}}
	want = UpdateExpect{Counts: map[string]int{}, Values: map[string][]string{}, Removed: map[string][]string{}}
	for _, k := range subKinds {
		want.Counts[k] = len(c.Records[k])
	}
	if d == nil {
		return nil, PutProfileBody{ProfileIDList: ids}, want, pr
	}
	sent := func(kind, key, content string) { want.Values[kind] = append(want.Values[kind], key+"\x00"+content) }
	// dupes: duplicate cloud records removed id-only before the update (phase 59d).
	var dupes PutProfileDetails
	drop := func(kind string, r CloudRecord) {
		switch kind {
		case KindAddress:
			if dupes.Addresses == nil {
				dupes.Addresses = &PutAddresses{}
			}
			dupes.Addresses.AddressInfo = append(dupes.Addresses.AddressInfo, PutAddressInfo{ID: r.ID, Type: r.Type})
		case KindTelephone:
			if dupes.Telephones == nil {
				dupes.Telephones = &PutTelephones{}
			}
			dupes.Telephones.TelephoneInfo = append(dupes.Telephones.TelephoneInfo, PutTelephoneInfo{ID: r.ID, Type: r.Type})
		case KindEmail:
			if dupes.Emails == nil {
				dupes.Emails = &PutEmails{}
			}
			dupes.Emails.EmailInfo = append(dupes.Emails.EmailInfo, PutEmailInfo{ID: r.ID, Type: r.Type})
		}
		want.Removed[kind] = append(want.Removed[kind], r.ID)
		want.Counts[kind]--
		pr.add(SeverityWarning, kind, "", fmt.Sprintf("the cloud profile has the same %s (type %s) twice; the copy with cloud id %s is removed", kind, r.Type, r.ID))
	}
	// match pairs V5 records to cloud ones; unpaired cloud records are reported and left, or
	// removed when they are duplicates (addresses, phones, e-mails).
	match := func(kind string, keys, contents []string) []int {
		m, extra := pairBy(keys, contents, c.Records[kind], sameContentFor(kind))
		for _, i := range extra {
			if (kind == KindAddress || kind == KindTelephone || kind == KindEmail) && duplicateRecord(kind, c.Records[kind], i, m, extra, keys, contents) {
				drop(kind, c.Records[kind][i])
				continue
			}
			pr.add(SeverityWarning, kind, "", fmt.Sprintf("the cloud profile has a %s (%s) that the V5 export no longer has; it is left as it is", kind, describe(c.Records[kind][i])))
		}
		for _, j := range m {
			if j < 0 {
				want.Counts[kind]++
			}
		}
		return m
	}

	u := PutProfileDetails{
		Company: d.Company, MailingActions: d.MailingActions, MarkAsRecentlyAccessed: d.MarkAsRecentlyAccessed,
		MarkForHistory: d.MarkForHistory, PrivacyInfo: d.PrivacyInfo, ProfileRestrictions: d.ProfileRestrictions,
		ProfileType: d.ProfileType, RegisteredProperty: d.RegisteredProperty, RequestForHotel: d.RequestForHotel,
		StatusCode: d.StatusCode, UserDefinedFields: d.UserDefinedFields,
	}
	if d.Company != nil {
		want.Company = d.Company.CompanyName
	}
	// The read-back checks every character UDF sent (phase 47): a whole-record update OPERA
	// Cloud accepts but stores without a UDF fails, so the next run sends it again.
	if d.UserDefinedFields != nil {
		for _, x := range d.UserDefinedFields.CharacterUDFs {
			if name, v := strings.ToUpper(strings.TrimSpace(x.Name)), strings.TrimSpace(x.Value); name != "" && v != "" {
				if want.Fields == nil {
					want.Fields = map[string]string{}
				}
				want.Fields["udf:"+name] = v
			}
		}
	}

	if d.Addresses != nil && len(d.Addresses.AddressInfo) > 0 {
		addrs := distinctAddresses(d.Addresses.AddressInfo)
		var keys, contents []string
		for _, a := range addrs {
			keys, contents = append(keys, addressKey(a)), append(contents, addressContent(a))
		}
		u.Addresses = &PutAddresses{}
		for i, j := range match(KindAddress, keys, contents) {
			a := addrs[i]
			e := PutAddressInfo{Address: &a}
			if j >= 0 {
				e.ID, e.Type = c.Records[KindAddress][j].ID, c.Records[KindAddress][j].Type
			}
			u.Addresses.AddressInfo = append(u.Addresses.AddressInfo, e)
			sent(KindAddress, keys[i], contents[i])
		}
	} else {
		match(KindAddress, nil, nil)
	}

	if d.Telephones != nil && len(d.Telephones.TelephoneInfo) > 0 {
		var keys, contents []string
		for _, t := range d.Telephones.TelephoneInfo {
			keys, contents = append(keys, phoneKey(t.Telephone)), append(contents, phoneContent(t.Telephone))
		}
		u.Telephones = &PutTelephones{}
		for i, j := range match(KindTelephone, keys, contents) {
			t := d.Telephones.TelephoneInfo[i].Telephone
			e := PutTelephoneInfo{Telephone: &t}
			if j >= 0 {
				e.ID, e.Type = c.Records[KindTelephone][j].ID, c.Records[KindTelephone][j].Type
			}
			u.Telephones.TelephoneInfo = append(u.Telephones.TelephoneInfo, e)
			sent(KindTelephone, keys[i], contents[i])
		}
	} else {
		match(KindTelephone, nil, nil)
	}

	if d.Emails != nil && len(d.Emails.EmailInfo) > 0 {
		var keys, contents []string
		for _, e := range d.Emails.EmailInfo {
			keys, contents = append(keys, norm(e.Email.Type)), append(contents, norm(e.Email.EmailAddress))
		}
		u.Emails = &PutEmails{}
		for i, j := range match(KindEmail, keys, contents) {
			m := d.Emails.EmailInfo[i].Email
			e := PutEmailInfo{Email: &m}
			if j >= 0 {
				e.ID, e.Type = c.Records[KindEmail][j].ID, c.Records[KindEmail][j].Type
			}
			u.Emails.EmailInfo = append(u.Emails.EmailInfo, e)
			sent(KindEmail, keys[i], contents[i])
		}
	} else {
		match(KindEmail, nil, nil)
	}

	if d.URLs != nil && len(d.URLs.URLInfo) > 0 {
		var keys, contents []string
		for _, x := range d.URLs.URLInfo {
			keys, contents = append(keys, norm(x.URL.Type)), append(contents, norm(x.URL.Value))
		}
		u.URLs = &PutURLs{}
		for i, j := range match(KindURL, keys, contents) {
			x := d.URLs.URLInfo[i].URL
			e := PutURLInfo{URL: &x}
			if j >= 0 {
				e.ID, e.Type = c.Records[KindURL][j].ID, c.Records[KindURL][j].Type
			}
			u.URLs.URLInfo = append(u.URLs.URLInfo, e)
			sent(KindURL, keys[i], contents[i])
		}
	} else {
		match(KindURL, nil, nil)
	}

	if d.Customer != nil {
		cu := d.Customer
		u.Customer = &PutCustomer{
			BirthDate: cu.BirthDate, BirthPlace: cu.BirthPlace, CompanyInfo: cu.CompanyInfo, Gender: cu.Gender,
			Language: cu.Language, Nationality: cu.Nationality, PersonName: cu.PersonName,
			Profession: cu.Profession, VipStatus: cu.VipStatus,
		}
		if n, ok := primaryName(cu.PersonName); ok {
			want.Surname, want.GivenName = n.Surname, n.GivenName
		}
		if cu.Identifications != nil && len(cu.Identifications.IdentificationInfo) > 0 {
			var keys, contents []string
			for _, x := range cu.Identifications.IdentificationInfo {
				keys, contents = append(keys, norm(x.Identification.IDType)), append(contents, norm(x.Identification.IDNumber))
			}
			u.Customer.Identifications = &PutIdentifications{}
			for i, j := range match(KindIdentification, keys, contents) {
				x := cu.Identifications.IdentificationInfo[i].Identification
				e := PutIdentificationInfo{Identification: &x}
				if j >= 0 {
					e.ID, e.Type = c.Records[KindIdentification][j].ID, c.Records[KindIdentification][j].Type
				}
				u.Customer.Identifications.IdentificationInfo = append(u.Customer.Identifications.IdentificationInfo, e)
				sent(KindIdentification, keys[i], contents[i])
			}
		} else {
			match(KindIdentification, nil, nil)
		}
	} else {
		match(KindIdentification, nil, nil)
	}

	// Memberships: only new types are added; an existing one is never sent again.
	var newMemberships []Membership
	if d.ProfileMemberships != nil {
		for i, m := range d.ProfileMemberships.ProfileMembership {
			field := fmt.Sprintf("Memberships/Membership[%d]", i+1)
			switch cm, how := findMembership(c.Records[KindMembership], m); how {
			case "same":
				if cm.Detail != membershipDetail(m) {
					pr.add(SeverityWarning, field, m.MembershipType, "membership "+m.MembershipType+" changed in V5 (level or expiry); memberships already in the cloud are not updated")
				}
			case "other number":
				pr.add(SeverityWarning, field, m.MembershipType, "membership "+m.MembershipType+" has another number in the cloud; putProfile cannot change a membership number (CRM00052), so it is not sent")
			default:
				newMemberships = append(newMemberships, m)
				want.Counts[KindMembership]++
				sent(KindMembership, norm(m.MembershipType), norm(m.MembershipID))
			}
		}
	}
	for _, cm := range c.Records[KindMembership] {
		if !hasMembershipType(d, cm.Key) {
			pr.add(SeverityWarning, KindMembership, "", "the cloud profile has a membership ("+cm.Key+") that the V5 export no longer has; it is left as it is")
		}
	}
	if len(newMemberships) > 0 {
		u.ProfileMemberships = &ProfileMemberships{ProfileMembership: newMemberships}
	}

	// Notes: same type + title and same text = not sent; new text = removed, then added again;
	// no cloud note of that type + title = added. Scope (phase 48): a local note (hotelId) is
	// paired with this hotel's local notes, a global one with the global notes; another hotel's
	// notes are never paired, removed or reported. A local note whose text is already there as a
	// global note (posted before 48) counts as there.
	var remove []PutCommentInfo
	var notes []PutCommentInfo
	var v5 []ProfileNote
	if d.Comments != nil {
		for _, n := range d.Comments.CommentInfo {
			v5 = append(v5, n.Comment)
		}
	}
	m, extra := pairNotes(v5, c.Records[KindComment], hotelID)
	for _, j := range extra {
		old := c.Records[KindComment][j]
		if duplicateNote(v5, c.Records[KindComment], extra, j, hotelID) {
			remove = append(remove, PutCommentInfo{ID: old.ID, Type: old.Type})
			want.Removed[KindComment] = append(want.Removed[KindComment], old.ID)
			want.Counts[KindComment]--
			pr.add(SeverityWarning, KindComment, "", fmt.Sprintf("the cloud profile has the same note (type %s) twice; the copy with cloud id %s is removed", old.Type, old.ID))
			continue
		}
		pr.add(SeverityWarning, KindComment, "", fmt.Sprintf("the cloud profile has a note (%s) that the V5 export no longer has; it is left as it is", describe(old)))
	}
	for i, j := range m {
		if j == noteThere {
			continue // the same note is in the cloud
		}
		if j >= 0 {
			old := c.Records[KindComment][j]
			remove = append(remove, PutCommentInfo{ID: old.ID, Type: old.Type})
			want.Removed[KindComment] = append(want.Removed[KindComment], old.ID)
			want.Counts[KindComment]--
		}
		note := v5[i]
		notes = append(notes, PutCommentInfo{Comment: &note})
		want.Counts[KindComment]++
		sent(KindComment, noteValueKey(note), norm(note.Text.Value))
	}
	if len(notes) > 0 {
		u.Comments = &PutComments{CommentInfo: notes}
	}
	if len(remove) > 0 {
		dupes.Comments = &PutComments{CommentInfo: remove}
	}
	if dupes.Comments != nil || dupes.Addresses != nil || dupes.Telephones != nil || dupes.Emails != nil {
		removals = &PutProfileBody{ProfileDetails: dupes, ProfileIDList: ids}
	}
	return removals, PutProfileBody{ProfileDetails: u, ProfileIDList: ids}, want, pr
}

// CheckUpdate compares the read-back with what the update must have left; it lists every
// difference (empty = stored as sent).
func CheckUpdate(want UpdateExpect, got CloudProfile) []string {
	var out []string
	for _, k := range subKinds {
		if n := len(got.Records[k]); n != want.Counts[k] {
			out = append(out, fmt.Sprintf("%d %s records in the cloud, %d expected", n, k, want.Counts[k]))
		}
		have := got.Records[k]
		if k == KindComment {
			have = notesByHotel(have) // a note is stored as sent only with its hotelId (phase 48)
		}
		for _, v := range want.Values[k] {
			key, content, _ := strings.Cut(v, "\x00")
			if !hasRecordBy(have, key, content, sameContentFor(k)) {
				out = append(out, fmt.Sprintf("%s %s not stored as sent", k, strings.TrimSpace(key)))
			}
		}
	}
	out = append(out, removedLeft(want.Removed, got)...)
	if want.Surname != "" && !strings.EqualFold(want.Surname, got.Surname) {
		out = append(out, "surname not stored as sent")
	}
	if want.GivenName != "" && !strings.EqualFold(want.GivenName, got.GivenName) {
		out = append(out, "given name not stored as sent")
	}
	if want.Company != "" && !strings.EqualFold(want.Company, got.CompanyName) {
		out = append(out, "company name not stored as sent")
	}
	for _, k := range sortedKeys(want.Fields) {
		if !strings.EqualFold(strings.TrimSpace(want.Fields[k]), cloudField(got, k)) {
			out = append(out, k+" not stored as sent")
		}
	}
	return out
}

// cloudField reads a single value of UpdateExpect.Fields from a cloud profile.
func cloudField(c CloudProfile, k string) string {
	switch {
	case strings.HasPrefix(k, "udf:"):
		return c.UDFs[strings.TrimPrefix(k, "udf:")]
	case strings.HasPrefix(k, "name:"):
		if c.PrimaryName == nil {
			return ""
		}
		return namePart(*c.PrimaryName, strings.TrimPrefix(k, "name:"))
	}
	return c.Fields[k]
}

// noteThere marks a V5 note that is in the cloud already (pairNotes).
const noteThere = -2

// noteScope names whose a note is: "own" (local to hotelID), "global" (no hotelId) or "other".
func noteScope(hotel, hotelID string) string {
	switch {
	case strings.TrimSpace(hotel) == "":
		return "global"
	case hotelID != "" && strings.EqualFold(strings.TrimSpace(hotel), hotelID):
		return "own"
	}
	return "other"
}

// pairNotes pairs the V5 notes with the cloud notes of the same scope (phase 48): a local V5
// note with this hotel's local notes, a global one with the global notes. Per V5 note: noteThere
// = the same note is in the cloud (for a local note also the same text as a global note, posted
// before 48); a cloud index = a note of that type and title with other text, to replace; -1 =
// to add. extra lists the cloud notes of this hotel and the global ones that no V5 note took;
// another hotel's notes are never in it.
func pairNotes(v5 []ProfileNote, cloud []CloudRecord, hotelID string) (m []int, extra []int) {
	m = make([]int, len(v5))
	taken := map[int]bool{}
	scope := func(n ProfileNote) string {
		if strings.TrimSpace(n.HotelID) == "" {
			return "global"
		}
		return "own"
	}
	find := func(want string, key, content string, exact bool) int {
		for j, r := range cloud {
			if taken[j] || noteScope(r.Hotel, hotelID) != want || r.Key != key || (exact && r.Content != content) {
				continue
			}
			return j
		}
		return -1
	}
	for i, n := range v5 {
		key, content := noteKey(n), norm(n.Text.Value)
		m[i] = -1
		j := find(scope(n), key, content, true)
		if j < 0 && scope(n) == "own" {
			j = find("global", key, content, true)
		}
		if j >= 0 {
			m[i], taken[j] = noteThere, true
		}
	}
	for i, n := range v5 {
		if m[i] != -1 {
			continue
		}
		if j := find(scope(n), noteKey(n), "", false); j >= 0 {
			m[i], taken[j] = j, true
		}
	}
	for j, r := range cloud {
		if !taken[j] && noteScope(r.Hotel, hotelID) != "other" {
			extra = append(extra, j)
		}
	}
	return m, extra
}

// noteValueKey is a sent note's read-back key: type, title and hotelId.
func noteValueKey(n ProfileNote) string { return noteKey(n) + "@" + norm(n.HotelID) }

// notesByHotel gives cloud notes the read-back key of noteValueKey.
func notesByHotel(rs []CloudRecord) []CloudRecord {
	out := make([]CloudRecord, len(rs))
	for i, r := range rs {
		r.Key += "@" + norm(r.Hotel)
		out[i] = r
	}
	return out
}

// RemovedGone checks the read-back after the removal PUT: every changed note and duplicate it
// removed (phase 59d: addresses, phones and e-mails too) is gone.
func RemovedGone(want UpdateExpect, got CloudProfile) []string {
	return removedLeft(want.Removed, got)
}

// removedLeft lists the removed records still in the cloud profile.
func removedLeft(removed map[string][]string, got CloudProfile) []string {
	var out []string
	for _, k := range subKinds {
		for _, id := range removed[k] {
			for _, r := range got.Records[k] {
				if r.ID == id {
					out = append(out, k+" "+id+" not removed")
				}
			}
		}
	}
	return out
}

// duplicateRecord tells whether unpaired cloud record i of a kind duplicates another record of the
// profile (phase 59d): the same key and content as a record paired with V5 (its content after
// the update, the V5 one), or as another unpaired record that is kept. Among unpaired copies the
// primary is kept, else the first.
func duplicateRecord(kind string, cloud []CloudRecord, i int, m, extra []int, keys, contents []string) bool {
	same := sameContentFor(kind)
	r := cloud[i]
	for v, j := range m {
		if j >= 0 && keys[v] == r.Key && same(r.Content, contents[v]) {
			return true
		}
	}
	var group []int
	for _, k := range extra {
		if cloud[k].Key == r.Key && same(r.Content, cloud[k].Content) {
			group = append(group, k)
		}
	}
	if len(group) < 2 {
		return false
	}
	keep := group[0]
	for _, k := range group {
		if cloud[k].Primary {
			keep = k
			break
		}
	}
	return i != keep
}

// duplicateNote tells whether unpaired cloud note j (of this hotel or global) duplicates a note
// that stays: a V5 note of the same scope, type, title and text (sent or already there), or an
// earlier unpaired note of the same scope with the same type, title and text (phase 59d).
func duplicateNote(v5 []ProfileNote, cloud []CloudRecord, extra []int, j int, hotelID string) bool {
	r := cloud[j]
	scope := noteScope(r.Hotel, hotelID)
	for _, n := range v5 {
		ns := "own"
		if strings.TrimSpace(n.HotelID) == "" {
			ns = "global"
		}
		if ns == scope && noteKey(n) == r.Key && norm(n.Text.Value) == r.Content {
			return true
		}
	}
	for _, k := range extra {
		if k == j {
			return false
		}
		if c := cloud[k]; noteScope(c.Hotel, hotelID) == scope && c.Key == r.Key && c.Content == r.Content {
			return true
		}
	}
	return false
}

// pair matches each V5 record to a cloud record with the same key: an identical one first,
// then the remaining ones in order. It returns the cloud index per V5 record (-1: none) and
// the cloud records no V5 record took.
func pair(keys, contents []string, cloud []CloudRecord) ([]int, []int) {
	return pairBy(keys, contents, cloud, sameContent)
}

// pairBy is pair with its own test of "identical" content (cloud content, sent content).
func pairBy(keys, contents []string, cloud []CloudRecord, same func(cloud, sent string) bool) ([]int, []int) {
	m := make([]int, len(keys))
	taken := make([]bool, len(cloud))
	for i := range m {
		m[i] = -1
		for j, r := range cloud {
			if !taken[j] && r.Key == keys[i] && same(r.Content, contents[i]) {
				m[i], taken[j] = j, true
				break
			}
		}
	}
	for i := range m {
		if m[i] >= 0 {
			continue
		}
		for j, r := range cloud {
			if !taken[j] && r.Key == keys[i] {
				m[i], taken[j] = j, true
				break
			}
		}
	}
	var extra []int
	for j := range cloud {
		if !taken[j] {
			extra = append(extra, j)
		}
	}
	return m, extra
}

func hasRecord(rs []CloudRecord, key, content string) bool {
	return hasRecordBy(rs, key, content, sameContent)
}

func hasRecordBy(rs []CloudRecord, key, content string, same func(cloud, sent string) bool) bool {
	for _, r := range rs {
		if r.Key == key && (content == "" || same(r.Content, content)) {
			return true
		}
	}
	return false
}

func sameContent(cloud, sent string) bool { return cloud == sent }

// sameContentFor is how a kind's cloud content is compared with what was sent.
func sameContentFor(kind string) func(cloud, sent string) bool {
	if kind == KindIdentification {
		return sameIDNumber
	}
	return sameContent
}

// sameIDNumber: the same document number, also when getProfile answers it masked. UAT
// PDXSIN 2026-11-23 (profiles 72778423, 72778445, 72781215): idNumber came back as
// "XXXXXXX0H", the same as idNumberMasked, where HRSSG (2026-11-02) answers it in full; every
// update read-back then failed with "ID document passport not stored as sent". A masked
// number is mask characters up front and the end of the real number, same length. Only ID
// documents get this: an address or note may well start with an x.
func sameIDNumber(cloud, sent string) bool {
	if cloud == sent {
		return true
	}
	if utf8.RuneCountInString(cloud) != utf8.RuneCountInString(sent) {
		return false
	}
	tail := strings.TrimLeft(cloud, "x*") // contents are normalised to lower case
	return len(tail) < len(cloud) && strings.HasSuffix(sent, tail)
}

// distinctAddresses leaves out a V5 address identical to an earlier one (type, lines, city,
// postal code, state, country). OPERA Cloud keeps one of them: UAT PDXSIN 2026-11-23, V5
// profile 2610047 had two HOME addresses holding only the country AD; create and update both
// left 2 of the 3 addresses, and the update read-back failed with "2 address records in the
// cloud, 3 expected". When the copy left out is the primary, the one kept becomes primary.
func distinctAddresses(in []AddressInfo) []Address {
	var out []Address
	same := func(a, b Address) bool {
		return addressKey(a) == addressKey(b) && addressContent(a) == addressContent(b) &&
			norm(a.State) == norm(b.State) && norm(countryCode(a)) == norm(countryCode(b))
	}
next:
	for _, ai := range in {
		a := ai.Address
		for k := range out {
			if same(out[k], a) {
				out[k].PrimaryInd = out[k].PrimaryInd || a.PrimaryInd
				continue next
			}
		}
		out = append(out, a)
	}
	return out
}

func countryCode(a Address) string {
	if a.Country == nil {
		return ""
	}
	return a.Country.Code
}

// findMembership: "same" (type and number in the cloud), "other number" (the type with
// another number) or "" (a new type).
func findMembership(cloud []CloudRecord, m Membership) (CloudRecord, string) {
	how := ""
	var hit CloudRecord
	for _, r := range cloud {
		if r.Key != norm(m.MembershipType) {
			continue
		}
		if r.Content == norm(m.MembershipID) {
			return r, "same"
		}
		hit, how = r, "other number"
	}
	return hit, how
}

func hasMembershipType(d *ProfileDetails, key string) bool {
	if d.ProfileMemberships == nil {
		return false
	}
	for _, m := range d.ProfileMemberships.ProfileMembership {
		if norm(m.MembershipType) == key {
			return true
		}
	}
	return false
}

func membershipDetail(m Membership) string {
	return norm(m.MembershipLevel) + "|" + norm(m.ExpireDate)
}

func primaryName(ns []PersonName) (PersonName, bool) {
	for _, n := range ns {
		if strings.EqualFold(n.NameType, "Primary") {
			return n, true
		}
	}
	if len(ns) > 0 {
		return ns[0], true
	}
	return PersonName{}, false
}

func addressKey(a Address) string { return norm(a.Type) }

// addressContent leaves the country out: the cloud may answer it as code or name.
func addressContent(a Address) string {
	var parts []string
	for _, l := range a.AddressLine {
		if s := norm(l); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(append(parts, norm(a.CityName), norm(a.PostalCode)), "|")
}

func phoneKey(t Telephone) string { return norm(t.PhoneTechType) + "|" + norm(t.PhoneUseType) }

func phoneContent(t Telephone) string { return strings.Join(strings.Fields(t.PhoneNumber), "") }

func noteKey(n ProfileNote) string { return norm(n.Type) + "|" + norm(n.CommentTitle) }

// describe names a cloud record in a warning without its content (it may be personal data).
func describe(r CloudRecord) string {
	if r.ID != "" {
		return "type " + strings.Trim(r.Key, "|") + ", cloud id " + r.ID
	}
	return "type " + strings.Trim(r.Key, "|")
}

// idType is the type sent with a cloud id: as getProfile answers it, else the record's own
// type. UAT 2026-11-02 (profile 7833322): getProfile answered an e-mail with "type": "" and
// putProfile refused the id without a type (OPERAWS-GEN00001 "Value ID Type cannot be empty");
// for addresses and phones OPERA answers the record's own type (BUSINESS, FAX, MOBILE).
func idType(answered string, own ...string) string {
	for _, t := range append([]string{answered}, own...) {
		if strings.TrimSpace(t) != "" {
			return t
		}
	}
	return ""
}

// norm compares text the way OPERA may give it back: case and runs of white space ignored.
func norm(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
