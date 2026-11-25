package ohip

import (
	"bytes"
	"context"
	"sort"
	"strings"

	"oxi2ohip/internal/ohip/gen/rtp"
)

// Package groups (phase 39, decisions.md 2026-11-24): the duplicate check and the read-back are
// one getPackageGroups by code; postPackageGroup creates one group per call.

// packageGroupsLimit is the most getPackageGroups returns (rtp.json: limit 1000). A code
// search answers few groups, so one page is enough.
const packageGroupsLimit = 1000

// GetPackageGroup reads a package group by its exact code: found, and its member package
// codes (sorted). The code query may also answer other groups (a search); only the exact code
// counts. HTTP 204 = the hotel has no such group. Read only.
func (c *Client) GetPackageGroup(ctx context.Context, code string) (members []string, found bool, err error) {
	const op = "getPackageGroups"
	params := &rtp.GetPackageGroupsParams{Code: &code, Limit: ptr(packageGroupsLimit)}
	var body rtp.PackageGroupsInfo
	ok, err := decodeOptional(op, &body)(c.rtp.GetPackageGroups(ctx, c.cfg.HotelID, params))
	if err != nil || !ok || body.PackageGroupList == nil || body.PackageGroupList.PackageGroups == nil {
		return nil, false, err
	}
	for _, h := range *body.PackageGroupList.PackageGroups {
		if h.PackageGroup == nil {
			continue
		}
		for _, g := range *h.PackageGroup {
			if g.Code == nil || !strings.EqualFold(*g.Code, code) {
				continue
			}
			if g.MembersList != nil {
				for _, m := range *g.MembersList {
					if m.Code != nil && *m.Code != "" {
						members = append(members, *m.Code)
					}
				}
			}
			sort.Strings(members)
			return members, true, nil
		}
	}
	return nil, false, nil
}

// CreatePackageGroup posts one package group (the body holds its code).
func (c *Client) CreatePackageGroup(ctx context.Context, code string, body []byte) error {
	ctx = tagged(ctx, "postPackageGroup", body, code)
	return noContent("postPackageGroup")(c.rtp.PostPackageGroupWithBody(ctx, c.cfg.HotelID, "application/json", bytes.NewReader(body)))
}
