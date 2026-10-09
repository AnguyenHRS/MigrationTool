package transform

import (
	"strings"

	"oxi2ohip/internal/oxi"
)

// AR account body for postAccount (ars.json accountCriteria / aRAccountType). Address,
// email and telephone reuse the profile types: ars.json declares the same shapes, and
// TestARAccountKeysInSpec checks them. Fields are in sorted JSON-key order.
type ARAccountBody struct {
	Criteria ARAccount `json:"criteria"`
}

type ARAccount struct {
	AccountName string          `json:"accountName"`
	AccountNo   string          `json:"accountNo"`
	Address     *ARAddress      `json:"address,omitempty"`
	Email       *EmailInfo      `json:"email,omitempty"`
	HotelID     string          `json:"hotelId"`
	Primary     bool            `json:"primary"`
	ProfileID   ARProfileID     `json:"profileId"`
	Telephones  []TelephoneInfo `json:"telephones,omitempty"`
	Type        string          `json:"type"`
}

// ARAddress references the profile's address by its cloud ID, as existing UAT accounts
// show it ({"id": ..., "type": "Address"}).
type ARAddress struct {
	ID   string `json:"id"`
	Type string `json:"type"`
}

// ARProfileID references the profile. UAT answered "A valid profile is required"
// (FOF00290) until idContext OPERA was sent, as existing accounts carry it.
type ARProfileID struct {
	ID        string `json:"id"`
	IDContext string `json:"idContext"`
	Type      string `json:"type"`
}

// Limits from ars.json aRAccountType.
const (
	arAccountNoMax   = 20
	arAccountNameMax = 200
)

// ARNumber is the profile's AR account number for the hotel: mfARNumber, else the ResortARs
// entry of the hotel's resort. "" when the profile has none.
func ARNumber(p *oxi.Profile) string {
	if n := trim(p.ARNumber); n != "" {
		return n
	}
	for _, ar := range p.ResortARs {
		if n := trim(ar.ARNumber); n != "" && (trim(ar.Resort) == "" || strings.EqualFold(trim(ar.Resort), trim(p.Resort))) {
			return n
		}
	}
	return ""
}

// ARAccountOptions are the inputs of ARAccountFromProfile besides the profile.
type ARAccountOptions struct {
	HotelID   string
	Type      string // settings arAccountType (the original's ARDefaultType, DFT)
	ProfileID string // cloud ID of the profile the account belongs to
	// AddressID is the cloud ID of the profile's primary address; "" leaves it out.
	AddressID string
}

// ARAccountFromProfile builds the AR account of a profile from the profile's own data, as
// already converted for the profile create (so codes are cloud codes): its name, primary
// email and telephones, and a reference to its primary address in the cloud
// (opt.AddressID). It returns nil and a problem when the account cannot be built.
func ARAccountFromProfile(accountNo string, d *ProfileDetails, opt ARAccountOptions) (*ARAccountBody, []Problem) {
	var ps problems
	accountNo = trim(accountNo)
	name := accountName(d)
	switch {
	case accountNo == "":
		ps.add(SeverityError, "mfARNumber", "", "no AR account number")
	case len([]rune(accountNo)) > arAccountNoMax:
		ps.add(SeverityError, "mfARNumber", accountNo, "AR account number longer than 20 characters")
	case name == "":
		ps.add(SeverityError, "mfARNumber", accountNo, "AR account needs the profile's name")
	case opt.Type == "" || opt.ProfileID == "" || opt.HotelID == "":
		ps.add(SeverityError, "mfARNumber", accountNo, "AR account needs a type, the cloud profile ID and the hotel")
	}
	if len(ps) > 0 {
		return nil, ps
	}
	if r := []rune(name); len(r) > arAccountNameMax {
		name = string(r[:arAccountNameMax])
	}
	a := ARAccount{
		AccountName: name, AccountNo: accountNo, HotelID: opt.HotelID, Primary: true,
		ProfileID: ARProfileID{ID: opt.ProfileID, IDContext: "OPERA", Type: "Profile"}, Type: opt.Type,
	}
	if opt.AddressID != "" {
		a.Address = &ARAddress{ID: opt.AddressID, Type: "Address"}
	}
	if d.Emails != nil {
		if i := PrimaryIndex(len(d.Emails.EmailInfo), func(i int) bool { return d.Emails.EmailInfo[i].Email.PrimaryInd }); i >= 0 {
			e := d.Emails.EmailInfo[i]
			a.Email = &e
		}
	}
	if d.Telephones != nil {
		a.Telephones = append([]TelephoneInfo(nil), d.Telephones.TelephoneInfo...)
	}
	return &ARAccountBody{Criteria: a}, ps
}

// accountName: the company name, or "Surname, Given" for a guest.
func accountName(d *ProfileDetails) string {
	if d.Company != nil {
		return trim(d.Company.CompanyName)
	}
	if d.Customer != nil && len(d.Customer.PersonName) > 0 {
		n := d.Customer.PersonName[0]
		if trim(n.GivenName) == "" {
			return trim(n.Surname)
		}
		return trim(n.Surname) + ", " + trim(n.GivenName)
	}
	return ""
}

// PrimaryIndex returns the first entry flagged primary, else 0; -1 for an empty list.
func PrimaryIndex(n int, primary func(int) bool) int {
	for i := 0; i < n; i++ {
		if primary(i) {
			return i
		}
	}
	if n == 0 {
		return -1
	}
	return 0
}
