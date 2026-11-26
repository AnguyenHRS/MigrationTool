package ohip

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"oxi2ohip/internal/ohip/gen/rtp"
)

// Packages (phase 15): a V5 package code is created with postPackage (header and schedules in
// one body). Operations in docs/ohip-operations.md; spec rtp.json.

// GetPackage tells whether the hotel has a package with this code. A 404, or an answer without
// that exact code, is "not found" (no error), as getRatePlan behaves on UAT.
func (c *Client) GetPackage(ctx context.Context, code string) (bool, error) {
	p, err := c.readPackage(ctx, code, []rtp.GetPackageParamsFetchInstructions{"Header"})
	return p != nil, err
}

// PackageDescription reads a package's header once: found as GetPackage, and the description
// OPERA holds (header.primaryDetails.description, "" when it has none). A package group member
// is sent with it, as in Oracle's "post Package Groups" sample: UAT refused members with the
// code only ("Value Package Codes cannot be empty", HRSSG 2026-11-25, phase 39c).
func (c *Client) PackageDescription(ctx context.Context, code string) (desc string, found bool, err error) {
	p, err := c.readPackage(ctx, code, []rtp.GetPackageParamsFetchInstructions{"Header"})
	if p == nil || err != nil {
		return "", false, err
	}
	if h := p.Header; h != nil && h.PrimaryDetails != nil && h.PrimaryDetails.Description != nil {
		desc = strings.TrimSpace(*h.PrimaryDetails.Description)
	}
	return desc, true, nil
}

// ReadPackage reads a package with its header, posting rules and schedules as OPERA returns
// them (`package show`). Nil when the hotel has no such package. Read only.
func (c *Client) ReadPackage(ctx context.Context, code string) (json.RawMessage, error) {
	p, err := c.readPackage(ctx, code, []rtp.GetPackageParamsFetchInstructions{"Header", "PostingRules", "Details"})
	if p == nil || err != nil {
		return nil, err
	}
	return json.Marshal(p)
}

func (c *Client) readPackage(ctx context.Context, code string, fetch []rtp.GetPackageParamsFetchInstructions) (*rtp.PackageCodeType, error) {
	const op = "getPackage"
	var body rtp.PackageInfo
	err := decode(op, &body)(c.rtp.GetPackage(ctx, c.cfg.HotelID, code, &rtp.GetPackageParams{FetchInstructions: &fetch}))
	var he *HTTPError
	if errors.As(err, &he) && he.Status == http.StatusNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if p := body.PackageCode; p != nil && p.Code != nil && strings.EqualFold(*p.Code, code) {
		return p, nil
	}
	return nil, nil
}

// CreatePackage posts a package. The cloud key of a package is its code (in the path), so no
// ID is read from the answer.
func (c *Client) CreatePackage(ctx context.Context, code string, body []byte) error {
	ctx = tagged(ctx, "postPackage", body, code)
	return noContent("postPackage")(c.rtp.PostPackageWithBody(ctx, c.cfg.HotelID, code, "application/json", bytes.NewReader(body)))
}

// forecastGroupsLimit is the most getHotelPackageForecastGroups returns per call: UAT refuses
// more (2026-10-25: "The maximum limit for this API is 1000", OPERAWS-ODE09998).
const forecastGroupsLimit = 1000

// GetPackageForecastGroups returns the hotel's active package forecast group codes. Package
// forecast groups have no mapping file, so this list decides whether a V5 group can be sent.
func (c *Client) GetPackageForecastGroups(ctx context.Context) (map[string]bool, error) {
	const op = "getHotelPackageForecastGroups"
	params := &rtp.GetHotelPackageForecastGroupsParams{Limit: ptr(forecastGroupsLimit)}
	var body rtp.HotelPackageForecastGroups
	if err := decode(op, &body)(c.rtp.GetHotelPackageForecastGroups(ctx, c.cfg.HotelID, params)); err != nil {
		return nil, err
	}
	if body.HasMore != nil && *body.HasMore {
		return nil, fmt.Errorf("%s: more than %d forecast groups; the list would be incomplete", op, forecastGroupsLimit)
	}
	out := map[string]bool{}
	if body.HotelPackageForecastGroups != nil {
		for _, g := range *body.HotelPackageForecastGroups {
			if g.Code != nil && *g.Code != "" && (g.Inactive == nil || !*g.Inactive) {
				out[*g.Code] = true
			}
		}
	}
	return out, nil
}
