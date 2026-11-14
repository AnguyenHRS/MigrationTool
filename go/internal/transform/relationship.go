package transform

import (
	"fmt"
	"strings"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/oxi"
)

// ProfileLink is one resolved V5 relationship of a profile (phase 17s): the V5 ID of the other
// profile and the postProfileRelationship body. Both cloud IDs go in the path, so the body holds
// neither and is built before the profiles exist.
type ProfileLink struct {
	TargetV5 string
	Body     RelationshipBody
}

// RelationshipBody is the postProfileRelationship body in the shape of the hotel's working
// request (docs/ohip-templates/postProfileRelationship.jsonc, received 2026-11-04): four fields,
// no descriptions (OPERA takes them from its configuration); primary as a string, as in
// Oracle's sample.
type RelationshipBody struct {
	Relationship RelationshipCriteria `json:"relationship"`
}

type RelationshipCriteria struct {
	Primary           string `json:"primary"`
	TargetProfileType string `json:"targetProfileType"`
	SourceRelation    string `json:"sourceRelation"`
	TargetRelation    string `json:"targetRelation"`
}

// relationSide is how one V5 profile type takes part in a relationship: the profile type of
// OPERA Cloud's link configuration (COMPANY, TRAVEL_AGENT, S = source, D = individual; UAT
// 2026-11-04) and the profileTypeType value of the request body.
type relationSide struct {
	linkType, bodyType string
}

// relationSides covers the V5 profile types (Profile/@profileType) and the names a V5
// relation uses for the other profile (relatedToObjectType: CORPORATE in profile exports,
// COMPANY and TRAVEL_AGENT in block exports). A group has no link in OPERA Cloud's
// configuration, so it is not listed.
var relationSides = map[string]relationSide{
	"GUEST": {"D", "Guest"}, "INDIVIDUAL": {"D", "Guest"}, "CONTACT": {"D", "Contact"},
	"CORPORATE": {"COMPANY", "Company"}, "COMPANY": {"COMPANY", "Company"},
	"TRAVEL": {"TRAVEL_AGENT", "Agent"}, "TRAVEL_AGENT": {"TRAVEL_AGENT", "Agent"}, "AGENT": {"TRAVEL_AGENT", "Agent"},
	"WHOLESALER": {"S", "Source"}, "SOURCE": {"S", "Source"},
}

// relationships resolves the V5 relationships of a profile, sent after all profiles with
// postProfileRelationship (phase 17s). The V5 relation is the source profile's own role
// (a contact's relation CONTACT reads "Employee"). It goes through ProfileRelationshipsMapping
// or the same code; OPERA Cloud keeps a relationship as a pair of codes, so the other side's
// code comes from the configured pair whose side types match the two
// profiles; the descriptions are not sent (the hotel's request has none). A relation that cannot be resolved is left out with a warning and the profile is
// still posted, as for keywords. relatedToObjectDestId is an ORS ID and is not used.
func (b *builder) relationships(p *oxi.Profile) []ProfileLink {
	var out []ProfileLink
	seen := map[[2]string]bool{}
	self := trim(p.ResortProfileID)
	n := 0
	for _, rs := range p.Relationships {
		for _, r := range rs.Relations {
			n++
			field := fmt.Sprintf("Relationships/Relation[%d]", n)
			link, ok := b.relationship(p, r, field)
			if !ok {
				continue
			}
			key := [2]string{link.TargetV5, link.Body.Relationship.SourceRelation}
			if link.TargetV5 == self || seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, link)
		}
	}
	return out
}

func (b *builder) relationship(p *oxi.Profile, r oxi.Relation, field string) (ProfileLink, bool) {
	v5 := trim(r.Relation)
	target := trim(r.RelatedSourceID)
	if v5 == "" {
		return ProfileLink{}, false
	}
	if target == "" {
		b.ps.add(SeverityWarning, field+"/relatedToObjectSourceId", v5, "relationship names no other profile: not migrated")
		return ProfileLink{}, false
	}
	src, ok := relationSides[strings.ToUpper(trim(p.ProfileType))]
	if !ok {
		b.ps.add(SeverityWarning, field, v5, fmt.Sprintf("a %s profile has no relationships in OPERA Cloud: not migrated", trim(p.ProfileType)))
		return ProfileLink{}, false
	}
	tgtType := trim(r.RelatedType)
	tgt, ok := relationSides[strings.ToUpper(tgtType)]
	if !ok {
		b.ps.add(SeverityWarning, field+"/relatedToObjectType", tgtType, "unknown profile type of the related profile: relationship not migrated")
		return ProfileLink{}, false
	}
	code := b.code(mapping.RelationshipFile, field+"/@relation", v5, SeverityWarning)
	if code == "" {
		return ProfileLink{}, false
	}
	if b.res.Catalogue == nil || len(b.res.Catalogue.RelationshipPairs()) == 0 {
		b.ps.add(SeverityWarning, field, code, "the cloud catalogue has no relationship pairs (crmcfg relationships): relationship not migrated")
		return ProfileLink{}, false
	}
	pair, found := findPair(b.res.Catalogue.RelationshipPairs(), code, src.linkType, tgt.linkType)
	if !found {
		b.ps.add(SeverityWarning, field, code, fmt.Sprintf("OPERA Cloud has no relationship %s from a %s profile to a %s profile: not migrated", code, trim(p.ProfileType), tgtType))
		return ProfileLink{}, false
	}
	primary := "false"
	if trim(r.Primary) == "1" {
		primary = "true"
	}
	return ProfileLink{TargetV5: target, Body: RelationshipBody{Relationship: RelationshipCriteria{
		Primary:           primary,
		TargetProfileType: tgt.bodyType,
		SourceRelation:    pair.FromCode,
		TargetRelation:    pair.ToCode,
	}}}, true
}

// findPair returns the configured pair with code on the source's side, turned so that From is
// the source: a contact's CONTACT is the "to" side of COMPANY ACCOUNT ↔ D CONTACT.
func findPair(pairs []catalogue.RelationshipPair, code, srcType, tgtType string) (catalogue.RelationshipPair, bool) {
	for _, p := range pairs {
		if p.FromCode == code && p.FromType == srcType && p.ToType == tgtType {
			return p, true
		}
		if p.ToCode == code && p.ToType == srcType && p.FromType == tgtType {
			return catalogue.RelationshipPair{
				FromType: p.ToType, FromCode: p.ToCode, FromDescription: p.ToDescription,
				ToType: p.FromType, ToCode: p.FromCode, ToDescription: p.FromDescription,
			}, true
		}
	}
	return catalogue.RelationshipPair{}, false
}

// ProfileRelationships resolves a profile's relationships for the step after all profiles.
func ProfileRelationships(p *oxi.Profile, opt ProfileOptions) ([]ProfileLink, []Problem) {
	b := &builder{res: opt.Resolver, loc: opt.Location}
	links := b.relationships(p)
	return links, b.ps
}

// cloudSides are OPERA Cloud's profile types (getProfile profileDetails.profileType) as they
// take part in a relationship: the configuration's side type and the body's targetProfileType.
var cloudSides = map[string]relationSide{
	"GUEST": {"D", "Guest"}, "CONTACT": {"D", "Contact"}, "COMPANY": {"COMPANY", "Company"},
	"AGENT": {"TRAVEL_AGENT", "Agent"}, "TRAVELAGENT": {"TRAVEL_AGENT", "Agent"}, "SOURCE": {"S", "Source"},
}

// ResolveRelationship builds a relationship between two cloud profiles of the given OPERA Cloud
// types (Update missing data, phase 24f): sourceCode is the source profile's own role, resolved
// already; the pair comes from OPERA Cloud's configuration as for the migration (findPair), and
// targetCode, when given, must be the pair's other side. primary is sent as "true"/"false".
func ResolveRelationship(res Resolver, srcType, tgtType, sourceCode, targetCode string, primary bool) (RelationshipBody, error) {
	src, ok := cloudSides[strings.ToUpper(strings.ReplaceAll(srcType, " ", ""))]
	if !ok {
		return RelationshipBody{}, fmt.Errorf("a %s profile has no relationships in OPERA Cloud", srcType)
	}
	tgt, ok := cloudSides[strings.ToUpper(strings.ReplaceAll(tgtType, " ", ""))]
	if !ok {
		return RelationshipBody{}, fmt.Errorf("the other profile is a %s profile: it has no relationships in OPERA Cloud", tgtType)
	}
	if res.Catalogue == nil || len(res.Catalogue.RelationshipPairs()) == 0 {
		return RelationshipBody{}, fmt.Errorf("the cloud catalogue has no relationship pairs (crmcfg relationships): load the lists from OPERA Cloud")
	}
	pair, found := findPair(res.Catalogue.RelationshipPairs(), sourceCode, src.linkType, tgt.linkType)
	if !found {
		return RelationshipBody{}, fmt.Errorf("OPERA Cloud has no relationship %s from a %s profile to a %s profile", sourceCode, srcType, tgtType)
	}
	if targetCode != "" && targetCode != pair.ToCode {
		return RelationshipBody{}, fmt.Errorf("the other side of %s is %s in OPERA Cloud, not %s", sourceCode, pair.ToCode, targetCode)
	}
	p := "false"
	if primary {
		p = "true"
	}
	return RelationshipBody{Relationship: RelationshipCriteria{Primary: p, TargetProfileType: tgt.bodyType, SourceRelation: pair.FromCode, TargetRelation: pair.ToCode}}, nil
}
