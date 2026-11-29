package transform

import (
	"fmt"
	"sort"
	"strings"
)

// Add-only profile update (phase 48, "first hotel wins", user 2026-11-28/29). A cloud profile
// this job store did not create (found by its V5 ID stamp or the strict identity match; made by
// another hotel of the chain or on another computer) is never overwritten: putProfile (a delta)
// gets only what OPERA Cloud does not have yet.
//   - A sub-record with no cloud counterpart is added without an id: an address of a type the
//     cloud has none of, a phone, e-mail or URL whose value is not there, an ID document of a new
//     type, a membership of a new type (as 19b), a note not there (pairNotes: this hotel's local
//     notes and the global ones).
//   - A single value (name parts, birth date, gender, language, nationality, VIP, each UDF) is
//     sent only when it is empty in OPERA Cloud.
//   - A value that differs is not written: a warning names the field, the cloud value and V5's.
//   - Nothing is removed or replaced. registeredProperty, requestForHotel, profileType,
//     statusCode, privacy, restriction and mailing actions are left out, so the profile's home
//     hotel and settings stay with the hotel that created it.

// ProfileAddOnly builds the add-only update of create body b against cloud profile c; update is
// nil when OPERA Cloud has everything already. hotelID is the run's OPERA Cloud hotel.
func ProfileAddOnly(b *ProfileBody, c CloudProfile, profileID, hotelID string) (update *PutProfileBody, want UpdateExpect, ps []Problem) {
	var pr problems
	d := b.ProfileDetails
	if b.CompanyDetails != nil {
		d = b.CompanyDetails
	}
	want = UpdateExpect{Counts: map[string]int{}, Values: map[string][]string{}, Fields: map[string]string{}}
	for _, k := range subKinds {
		want.Counts[k] = len(c.Records[k])
	}
	if d == nil {
		return nil, want, pr
	}
	differs := func(field, cloud, v5 string) {
		pr.add(SeverityWarning, field, "", fmt.Sprintf("%s differs in OPERA Cloud (%q, V5 %q): not changed, the profile was created by another hotel or job store", field, cloud, v5))
	}
	added := func(kind, key, content string) {
		want.Counts[kind]++
		want.Values[kind] = append(want.Values[kind], key+"\x00"+content)
	}
	hasValue := func(kind, content string) bool {
		same := sameContentFor(kind)
		for _, r := range c.Records[kind] {
			if same(r.Content, content) {
				return true
			}
		}
		return false
	}
	hasKey := func(kind, key string) (CloudRecord, bool) {
		for _, r := range c.Records[kind] {
			if r.Key == key {
				return r, true
			}
		}
		return CloudRecord{}, false
	}
	u := PutProfileDetails{}

	// Addresses: one per type; an address of a type the cloud has is kept as it is.
	if d.Addresses != nil {
		for _, a := range distinctAddresses(d.Addresses.AddressInfo) {
			key, content := addressKey(a), addressContent(a)
			if r, ok := hasKey(KindAddress, key); ok {
				if r.Content != content {
					differs("address "+a.Type, r.Content, content)
				}
				continue
			}
			a.PrimaryInd = a.PrimaryInd && len(c.Records[KindAddress]) == 0 // the cloud's primary stays primary
			if u.Addresses == nil {
				u.Addresses = &PutAddresses{}
			}
			u.Addresses.AddressInfo = append(u.Addresses.AddressInfo, PutAddressInfo{Address: &a})
			added(KindAddress, key, content)
		}
	}
	// Phones, e-mails, URLs: a value not in the cloud is added.
	if d.Telephones != nil {
		for _, ti := range d.Telephones.TelephoneInfo {
			t := ti.Telephone
			if content := phoneContent(t); !hasValue(KindTelephone, content) {
				t.PrimaryInd = t.PrimaryInd && len(c.Records[KindTelephone]) == 0
				if u.Telephones == nil {
					u.Telephones = &PutTelephones{}
				}
				u.Telephones.TelephoneInfo = append(u.Telephones.TelephoneInfo, PutTelephoneInfo{Telephone: &t})
				added(KindTelephone, phoneKey(t), content)
			}
		}
	}
	if d.Emails != nil {
		for _, ei := range d.Emails.EmailInfo {
			e := ei.Email
			if content := norm(e.EmailAddress); !hasValue(KindEmail, content) {
				e.PrimaryInd = e.PrimaryInd && len(c.Records[KindEmail]) == 0
				if u.Emails == nil {
					u.Emails = &PutEmails{}
				}
				u.Emails.EmailInfo = append(u.Emails.EmailInfo, PutEmailInfo{Email: &e})
				added(KindEmail, norm(e.Type), content)
			}
		}
	}
	if d.URLs != nil {
		for _, ui := range d.URLs.URLInfo {
			x := ui.URL
			if content := norm(x.Value); !hasValue(KindURL, content) {
				if u.URLs == nil {
					u.URLs = &PutURLs{}
				}
				u.URLs.URLInfo = append(u.URLs.URLInfo, PutURLInfo{URL: &x})
				added(KindURL, norm(x.Type), content)
			}
		}
	}

	// Customer: ID documents of a new type, and the single values only where the cloud is empty.
	if cu := d.Customer; cu != nil {
		pc := PutCustomer{}
		if cu.Identifications != nil {
			for _, ii := range cu.Identifications.IdentificationInfo {
				x := ii.Identification
				key, content := norm(x.IDType), norm(x.IDNumber)
				if r, ok := hasKey(KindIdentification, key); ok {
					if !sameIDNumber(r.Content, content) {
						differs("ID document "+x.IDType, maskedID(r.Content), maskedID(content))
					}
					continue
				}
				if pc.Identifications == nil {
					pc.Identifications = &PutIdentifications{}
				}
				pc.Identifications.IdentificationInfo = append(pc.Identifications.IdentificationInfo, PutIdentificationInfo{Identification: &x})
				added(KindIdentification, key, content)
			}
		}
		fill := func(field, v5 string, set func(string)) {
			v5 = strings.TrimSpace(v5)
			if v5 == "" {
				return
			}
			cloud := c.Fields[field]
			if field == "gender" {
				// Unknown is no value: OPERA's default (getProfile answers "U", UAT HRSSG
				// 8165748, 2026-11-29), and V5's "Unknown" adds nothing.
				if unknownGender(v5) {
					return
				}
				if unknownGender(cloud) {
					cloud = ""
				}
			}
			switch {
			case cloud == "":
				set(v5)
				want.Fields[field] = v5
			case !strings.EqualFold(cloud, v5):
				differs(field, cloud, v5)
			}
		}
		fill("birthDate", cu.BirthDate, func(v string) { pc.BirthDate = v })
		fill("gender", cu.Gender, func(v string) { pc.Gender = v })
		fill("language", cu.Language, func(v string) { pc.Language = v })
		fill("nationality", cu.Nationality, func(v string) { pc.Nationality = v })
		fill("vipStatus", cu.VipStatus, func(v string) { pc.VipStatus = v })
		if n, ok := primaryName(cu.PersonName); ok && c.PrimaryName != nil {
			if name, filled := fillName(*c.PrimaryName, n, differs); len(filled) > 0 {
				pc.PersonName = []PersonName{name}
				for _, part := range filled {
					want.Fields["name:"+part] = namePart(name, part)
				}
			}
		}
		if pc.Identifications != nil || len(pc.PersonName) > 0 || pc.BirthDate != "" || pc.Gender != "" ||
			pc.Language != "" || pc.Nationality != "" || pc.VipStatus != "" {
			u.Customer = &pc
		}
	} else if d.Company != nil && c.CompanyName != "" && !strings.EqualFold(c.CompanyName, d.Company.CompanyName) {
		differs("company name", c.CompanyName, d.Company.CompanyName)
	}

	// UDFs: a UDF empty in the cloud is sent; one with another value is kept.
	if d.UserDefinedFields != nil {
		var udfs []UDF
		for _, x := range d.UserDefinedFields.CharacterUDFs {
			name, v5 := strings.ToUpper(strings.TrimSpace(x.Name)), strings.TrimSpace(x.Value)
			switch cloud := c.UDFs[name]; {
			case v5 == "":
			case cloud == "":
				udfs = append(udfs, x)
				want.Fields["udf:"+name] = v5
			case cloud != v5:
				differs("UDF "+name, cloud, v5)
			}
		}
		if len(udfs) > 0 {
			u.UserDefinedFields = &UserDefinedFields{CharacterUDFs: udfs}
		}
	}

	// Memberships: a new type is added; one already there is never sent again (as 19b).
	if d.ProfileMemberships != nil {
		var ms []Membership
		for _, m := range d.ProfileMemberships.ProfileMembership {
			switch cm, how := findMembership(c.Records[KindMembership], m); how {
			case "same":
			case "other number":
				differs("membership "+m.MembershipType, cm.Content, norm(m.MembershipID))
			default:
				ms = append(ms, m)
				added(KindMembership, norm(m.MembershipType), norm(m.MembershipID))
			}
		}
		if len(ms) > 0 {
			u.ProfileMemberships = &ProfileMemberships{ProfileMembership: ms}
		}
	}

	// Notes: only a note not there; one of the same type and title with other text is kept.
	if d.Comments != nil {
		var v5 []ProfileNote
		for _, n := range d.Comments.CommentInfo {
			v5 = append(v5, n.Comment)
		}
		m, _ := pairNotes(v5, c.Records[KindComment], hotelID)
		var notes []PutCommentInfo
		for i, j := range m {
			switch {
			case j == noteThere:
			case j >= 0:
				r := c.Records[KindComment][j]
				differs("note "+strings.TrimSpace(v5[i].Type+" "+v5[i].CommentTitle), r.Content, norm(v5[i].Text.Value))
			default:
				n := v5[i]
				n.CreateDateTime, n.CreatorID = "", "" // as the user's note request: OPERA stamps them
				notes = append(notes, PutCommentInfo{Comment: &n})
				added(KindComment, noteValueKey(n), norm(n.Text.Value))
			}
		}
		if len(notes) > 0 {
			u.Comments = &PutComments{CommentInfo: notes}
		}
	}

	send := u.Addresses != nil || u.Telephones != nil || u.Emails != nil || u.URLs != nil || u.Customer != nil ||
		u.UserDefinedFields != nil || u.ProfileMemberships != nil || u.Comments != nil
	if !send {
		return nil, want, pr
	}
	return &PutProfileBody{ProfileDetails: u, ProfileIDList: []IDRef{{ID: profileID, Type: "Profile"}}}, want, pr
}

// fillName fills the empty given name, middle name and title of the cloud's primary name from
// V5 (the whole entry is sent: putProfile takes the name as one record); a part that differs is
// reported, the surname never changes. filled names the parts filled.
func fillName(cloud, v5 PersonName, differs func(field, cloud, v5 string)) (PersonName, []string) {
	out := cloud
	out.NameType = "Primary"
	var filled []string
	for _, part := range []string{"givenName", "middleName", "nameTitle"} {
		c, v := strings.TrimSpace(namePart(cloud, part)), strings.TrimSpace(namePart(v5, part))
		switch {
		case v == "":
		case c == "":
			setNamePart(&out, part, v)
			filled = append(filled, part)
		case !strings.EqualFold(c, v):
			differs(part, c, v)
		}
	}
	if c, v := strings.TrimSpace(cloud.Surname), strings.TrimSpace(v5.Surname); c != "" && v != "" && !strings.EqualFold(c, v) {
		differs("surname", c, v)
	}
	return out, filled
}

func unknownGender(g string) bool {
	return strings.EqualFold(g, "Unknown") || strings.EqualFold(g, "U")
}

func namePart(n PersonName, part string) string {
	switch part {
	case "givenName":
		return n.GivenName
	case "middleName":
		return n.MiddleName
	case "nameTitle":
		return n.NameTitle
	}
	return ""
}

func setNamePart(n *PersonName, part, v string) {
	switch part {
	case "givenName":
		n.GivenName = v
	case "middleName":
		n.MiddleName = v
	case "nameTitle":
		n.NameTitle = v
	}
}

// maskedID shows the last 4 characters of an ID number only (warnings go to logs and reports).
func maskedID(s string) string {
	if r := []rune(s); len(r) > 4 {
		return strings.Repeat("*", len(r)-4) + string(r[len(r)-4:])
	}
	return s
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
