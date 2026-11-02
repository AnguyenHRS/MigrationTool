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
}

// searchLimit: the search filters on every identity field, so more than a handful of hits
// means the values are too thin to tell profiles apart; the caller then sees all of them and
// reports a multiple match rather than picking one.
const searchLimit = 20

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
	var body struct {
		ProfileSummaries *struct {
			ProfileInfo []struct {
				ProfileIDList []idEntry `json:"profileIdList"`
			} `json:"profileInfo"`
		} `json:"profileSummaries"`
	}
	resp, err := c.crm.GetProfiles(ctx, p, editors...)
	if resp != nil && resp.StatusCode == http.StatusNoContent {
		resp.Body.Close()
		return nil, nil // nothing found
	}
	if err := decode(op, &body)(resp, err); err != nil {
		return nil, err
	}
	var ids []string
	if body.ProfileSummaries != nil {
		for _, pi := range body.ProfileSummaries.ProfileInfo {
			if id := profileID(pi.ProfileIDList); id != "" {
				ids = append(ids, id)
			}
		}
	}
	return ids, nil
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
