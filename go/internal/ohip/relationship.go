package ohip

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
)

// RelationshipPairKey joins the four parts of one configured profile link into the code the
// catalogue stores: "FROMTYPE|FROMCODE|TOTYPE|TOCODE" (e.g. COMPANY|ACCOUNT|D|CONTACT).
func RelationshipPairKey(fromType, fromCode, toType, toCode string) string {
	return fromType + "|" + fromCode + "|" + toType + "|" + toCode
}

// GetRelationshipPairs returns the hotel's configured profile links (crmcfg
// getProfileRelationships, no filter). OPERA Cloud keeps a relationship as a pair of codes, one
// per side (Employer ACCOUNT on the company, Employee CONTACT on the person), so each item is
// one pair: Code = RelationshipPairKey, Description = "fromDescription|toDescription".
// Types seen on UAT 2026-11-04: COMPANY, TRAVEL_AGENT, S (source), D (individual).
func (c *Client) GetRelationshipPairs(ctx context.Context) ([]ListItem, error) {
	var body struct {
		ProfileLinks []struct {
			FromType        string `json:"fromType"`
			FromCode        string `json:"fromCode"`
			FromDescription string `json:"fromDescription"`
			ToType          string `json:"toType"`
			ToCode          string `json:"toCode"`
			ToDescription   string `json:"toDescription"`
		} `json:"profileLinks"`
	}
	if err := decode("getProfileRelationships (config)", &body)(c.crmcfg.GetProfileRelationships(ctx, nil)); err != nil {
		return nil, err
	}
	var out []ListItem
	for _, l := range body.ProfileLinks {
		if l.FromType == "" || l.FromCode == "" || l.ToType == "" || l.ToCode == "" {
			continue
		}
		desc := strings.ReplaceAll(l.FromDescription, "|", "/") + "|" + strings.ReplaceAll(l.ToDescription, "|", "/")
		out = append(out, ListItem{Code: RelationshipPairKey(l.FromType, l.FromCode, l.ToType, l.ToCode), Description: desc})
	}
	return out, nil
}

// RelationshipKey is one relationship of a cloud profile: the other profile's cloud ID and the
// two codes as OPERA returns them for the profile that was read.
type RelationshipKey struct {
	ProfileID      string
	SourceRelation string
	TargetRelation string
}

// ProfileRelationships reads a cloud profile's relationships (crm getProfileRelationships), for
// the duplicate check before postProfileRelationship and the read-back after it. HTTP 204 is
// taken as none.
func (c *Client) ProfileRelationships(ctx context.Context, profileID string) ([]RelationshipKey, error) {
	const op = "getProfileRelationships"
	var body struct {
		Relationships struct {
			Relationship []struct {
				RelationshipProfile struct {
					ProfileIDList []struct {
						ID   string `json:"id"`
						Type string `json:"type"`
					} `json:"profileIdList"`
				} `json:"relationshipProfile"`
				SourceRelation string `json:"sourceRelation"`
				TargetRelation string `json:"targetRelation"`
			} `json:"relationship"`
		} `json:"relationships"`
	}
	if _, err := decodeOptional(op, &body)(c.crm.GetProfileRelationships(ctx, profileID, nil)); err != nil {
		return nil, err
	}
	var out []RelationshipKey
	for _, r := range body.Relationships.Relationship {
		for _, id := range r.RelationshipProfile.ProfileIDList {
			if id.ID != "" && (id.Type == "" || strings.EqualFold(id.Type, "Profile")) {
				out = append(out, RelationshipKey{ProfileID: id.ID, SourceRelation: r.SourceRelation, TargetRelation: r.TargetRelation})
			}
		}
	}
	return out, nil
}

// AddProfileRelationship sends one postProfileRelationship body (transform.RelationshipBody)
// linking cloud profile sourceID to targetID.
func (c *Client) AddProfileRelationship(ctx context.Context, sourceID, targetID string, body []byte) error {
	ctx = tagged(ctx, "postProfileRelationship", body, sourceID)
	const op = "postProfileRelationship"
	resp, err := c.crm.PostProfileRelationshipWithBody(ctx, sourceID, targetID, "application/json", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &HTTPError{Op: op, Status: resp.StatusCode, Detail: problemText(b)}
	}
	return nil
}
