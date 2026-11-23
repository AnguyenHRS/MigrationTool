package ohip

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"

	"oxi2ohip/internal/ohip/gen/crm"
)

// ProfileQuery holds the identity values of the duplicate search (decisions.md 2026-10-09).
// Empty fields are not sent.
type ProfileQuery struct {
	ProfileType string // Guest, Company, Agent, Group
	Name        string // surname or company name
	GivenName   string
	Email       string
	Phone       string
	BirthDate   string // YYYY-MM-DD
	Street      string
	City        string
	PostalCode  string
	Country     string
	Membership  string
	IDNumber    string
	Keyword     string // a keyword value of the profile (the V5 ID stamp, phase 22b)
}

// searchLimit is the page size of the searches. profileSearchPages bounds the profile
// duplicate search (phase 22a): the comparison needs every hit, so the following pages are
// read, up to 200 profiles. A name with more hits than that cannot be compared safely; the
// search is then an error, so the caller never creates a profile without having compared.
const (
	searchLimit        = 20
	profileSearchPages = 10
)

// SearchProfileIDs returns the IDs of the profiles matching q. Values are sent through the
// generated client, which URL-encodes them (known bug 6: names with * and / gave HTTP 413);
// the * wildcard is stripped so a name cannot widen the search.
// Operation getProfiles in docs/ohip-specs/property/v1/crm.json.
func (c *Client) SearchProfileIDs(ctx context.Context, q ProfileQuery) ([]string, error) {
	const op = "getProfiles"
	hotel, limit := c.cfg.HotelID, searchLimit
	p := &crm.GetProfilesParams{HotelId: &hotel, Limit: &limit}
	if q.ProfileType != "" {
		p.ProfileType = &[]crm.GetProfilesParamsProfileType{crm.GetProfilesParamsProfileType(q.ProfileType)}
	}
	p.ProfileName = queryValue(q.Name)
	p.GivenName = queryValue(q.GivenName)
	p.Email = queryValue(q.Email)
	p.Phone = queryValue(q.Phone)
	p.StreetAddress = queryValue(q.Street)
	p.City = queryValue(q.City)
	p.PostalCode = queryValue(q.PostalCode)
	p.CountryCode = queryValue(q.Country)
	p.Membership = queryValue(q.Membership)
	p.IdentificationNo = queryValue(q.IDNumber)
	p.Keyword = queryValue(q.Keyword)
	var editors []crm.RequestEditorFn
	if q.BirthDate != "" {
		// The generated parameter is a Date; adding the raw value avoids a parse round trip.
		bd := q.BirthDate
		editors = append(editors, func(_ context.Context, req *http.Request) error {
			v := req.URL.Query()
			v.Set("birthDate", bd)
			req.URL.RawQuery = v.Encode()
			return nil
		})
	}
	var ids []string
	for page := 0; ; page++ {
		if page == profileSearchPages {
			return nil, fmt.Errorf("%s: more than %d profiles match this name; too many to compare", op, profileSearchPages*searchLimit)
		}
		offset := page * searchLimit
		if page > 0 {
			p.Offset = &offset
		}
		var body struct {
			ProfileSummaries *struct {
				ProfileInfo []struct {
					ProfileIDList []idEntry `json:"profileIdList"`
				} `json:"profileInfo"`
				HasMore bool `json:"hasMore"`
			} `json:"profileSummaries"`
		}
		resp, err := c.crm.GetProfiles(ctx, p, editors...)
		if resp != nil && resp.StatusCode == http.StatusNoContent {
			resp.Body.Close()
			return ids, nil // nothing (more) found
		}
		if err := decode(op, &body)(resp, err); err != nil {
			return nil, err
		}
		if body.ProfileSummaries == nil {
			return ids, nil
		}
		for _, pi := range body.ProfileSummaries.ProfileInfo {
			if id := profileID(pi.ProfileIDList); id != "" {
				ids = append(ids, id)
			}
		}
		if !body.ProfileSummaries.HasMore || len(body.ProfileSummaries.ProfileInfo) == 0 {
			return ids, nil
		}
	}
}

func queryValue(v string) *string {
	v = strings.TrimSpace(strings.ReplaceAll(v, "*", ""))
	if v == "" {
		return nil
	}
	return &v
}

type idEntry struct {
	ID   string `json:"id"`
	Type string `json:"type"`
}

// profileID picks the OPERA profile ID (type "Profile") from a profileIdList.
func profileID(ids []idEntry) string {
	for _, e := range ids {
		if strings.EqualFold(e.Type, "Profile") && e.ID != "" {
			return e.ID
		}
	}
	return ""
}

// GetProfileDetails returns the profileDetails object of a profile (addresses,
// communication, memberships and the customer or company part), raw, for the caller to
// decode into its own types. Operation getProfile in crm.json.
func (c *Client) GetProfileDetails(ctx context.Context, id string) (json.RawMessage, error) {
	const op = "getProfile"
	hotel := c.cfg.HotelID
	fetch := []crm.GetProfileParamsFetchInstructions{
		crm.GetProfileParamsFetchInstructionsAddress, crm.GetProfileParamsFetchInstructionsCommunication,
		crm.GetProfileParamsFetchInstructionsMembership, crm.GetProfileParamsFetchInstructionsProfile,
	}
	var body struct {
		ProfileDetails json.RawMessage `json:"profileDetails"`
	}
	if err := decode(op, &body)(c.crm.GetProfile(ctx, id, &crm.GetProfileParams{HotelId: &hotel, FetchInstructions: &fetch})); err != nil {
		return nil, err
	}
	if len(body.ProfileDetails) == 0 {
		return nil, fmt.Errorf("%s %s: no profileDetails in the response", op, id)
	}
	return body.ProfileDetails, nil
}

// ProfileStayCount returns how many past and future reservations OPERA Cloud lists for a
// profile at this hotel (getProfile with fetchInstructions HistoryReservation and
// FutureReservation). It is the tie-break between cloud profiles that are equal in every
// identity field (phase 22a): the one that holds the stay history is used.
func (c *Client) ProfileStayCount(ctx context.Context, id string) (int, error) {
	const op = "getProfile"
	hotel := c.cfg.HotelID
	fetch := []crm.GetProfileParamsFetchInstructions{
		crm.GetProfileParamsFetchInstructionsProfile,
		crm.GetProfileParamsFetchInstructionsHistoryReservation, crm.GetProfileParamsFetchInstructionsFutureReservation,
	}
	type list struct {
		ReservationInfo []json.RawMessage `json:"reservationInfo"`
		TotalResults    int               `json:"totalResults"`
	}
	var body struct {
		ProfileDetails struct {
			StayReservationInfoList struct {
				HistoryList list `json:"historyList"`
				FutureList  list `json:"futureList"`
			} `json:"stayReservationInfoList"`
		} `json:"profileDetails"`
	}
	if err := decode(op, &body)(c.crm.GetProfile(ctx, id, &crm.GetProfileParams{HotelId: &hotel, FetchInstructions: &fetch})); err != nil {
		return 0, err
	}
	// totalResults counts every reservation; the list itself may be one page of them.
	count := func(l list) int { return max(l.TotalResults, len(l.ReservationInfo)) }
	s := body.ProfileDetails.StayReservationInfoList
	return count(s.HistoryList) + count(s.FutureList), nil
}

// ProfileForUpdate returns the profileDetails a profile update needs (phase 19b): the
// sub-records with their cloud ids (addresses, phones, e-mails, URLs, IDs, memberships and
// notes) and the names. The duplicate search keeps the lighter GetProfileDetails.
func (c *Client) ProfileForUpdate(ctx context.Context, id string) (json.RawMessage, error) {
	const op = "getProfile"
	hotel := c.cfg.HotelID
	fetch := []crm.GetProfileParamsFetchInstructions{
		crm.GetProfileParamsFetchInstructionsAddress, crm.GetProfileParamsFetchInstructionsComment,
		crm.GetProfileParamsFetchInstructionsCommunication, crm.GetProfileParamsFetchInstructionsMembership,
		crm.GetProfileParamsFetchInstructionsProfile,
	}
	var body struct {
		ProfileDetails json.RawMessage `json:"profileDetails"`
	}
	if err := decode(op, &body)(c.crm.GetProfile(ctx, id, &crm.GetProfileParams{HotelId: &hotel, FetchInstructions: &fetch})); err != nil {
		return nil, err
	}
	if len(body.ProfileDetails) == 0 {
		return nil, fmt.Errorf("%s %s: no profileDetails in the response", op, id)
	}
	return body.ProfileDetails, nil
}

// CreateProfile posts a create body (operation postProfile for guests, postCompanyProfile
// for companies, agents and groups) and returns the new profile ID from the Location header.
// The body is already JSON; it is never logged.
func (c *Client) CreateProfile(ctx context.Context, op string, body []byte) (string, error) {
	ctx = tagged(ctx, op, body, "")
	switch op {
	case "postProfile":
		return created(op)(c.crm.PostProfileWithBody(ctx, "application/json", bytes.NewReader(body)))
	case "postCompanyProfile":
		return created(op)(c.crm.PostCompanyProfileWithBody(ctx, "application/json", bytes.NewReader(body)))
	}
	return "", fmt.Errorf("unknown profile operation %q", op)
}

// created reads a 201 answer: the new record's ID is the last segment of the Location
// header (the spec's 201 body holds only links and warnings).
func created(op string) func(*http.Response, error) (string, error) {
	return func(resp *http.Response, err error) (string, error) {
		if err != nil {
			return "", fmt.Errorf("%s: %w", op, err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			return "", &HTTPError{Op: op, Status: resp.StatusCode, Detail: problemText(body)}
		}
		id := idFromLocation(resp.Header.Get("Location"))
		if id == "" {
			// Created but unreadable: the caller must treat the outcome as unknown and verify.
			return "", fmt.Errorf("%s: HTTP %d without a usable Location header", op, resp.StatusCode)
		}
		return id, nil
	}
}

func idFromLocation(loc string) string {
	if loc == "" {
		return ""
	}
	if u, err := url.Parse(loc); err == nil {
		loc = u.Path
	}
	id := path.Base(strings.TrimRight(loc, "/"))
	if id == "." || id == "/" {
		return ""
	}
	return id
}

// AddressIDOfType returns the cloud ID of the first address of this type (any case) in a
// getProfile profileDetails answer (GetProfileDetails); "" when the profile has none. An AR
// account references it: OPERA refuses an account without one (FOF00291).
func AddressIDOfType(profileDetails json.RawMessage, addressType string) (string, error) {
	var d struct {
		Addresses *struct {
			AddressInfo []struct {
				ID      string `json:"id"`
				Address struct {
					Type string `json:"type"`
				} `json:"address"`
			} `json:"addressInfo"`
		} `json:"addresses"`
	}
	if err := json.Unmarshal(profileDetails, &d); err != nil || d.Addresses == nil {
		return "", err
	}
	for _, ai := range d.Addresses.AddressInfo {
		if ai.ID != "" && strings.EqualFold(ai.Address.Type, addressType) {
			return ai.ID, nil
		}
	}
	return "", nil
}
