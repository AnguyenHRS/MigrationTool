package transform

import (
	"strconv"

	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/oxi"
)

// Package group transformer (phase 39, decisions.md 2026-11-24): a V5 package export with
// packageElement GROUP becomes one postPackageGroup body (rtp.json packageGroup), built from
// Oracle's sample "post Package Groups": code, descriptions, sellSeparate and the members'
// package codes with their descriptions. A group has no prices or dates of its own.

const mapPackageGroup = "PackageGroupsMapping"

// packageGroupMaxCode is packageGroupType.code maxLength (rtp.json).
const packageGroupMaxCode = 20

// PackageGroupNotMigrated lists the V5 group fields read but not sent, with the reason.
var PackageGroupNotMigrated = map[string]string{
	"@packageAction":          "always SYNCHRONIZE: the export event, not a group setting",
	"containsInactiveDetails": "V5 bookkeeping of the members' past details",
}

// PackageGroupOptions configure the package group transformer.
type PackageGroupOptions struct {
	Resolver Resolver
	HotelID  string
	// Created gives the cloud code of a member package the tool makes (this run or the job
	// store); "" lets the member resolve through PackageProductMapping (hard rule 4).
	Created func(v5 string) string
	// MemberExists reports whether OPERA Cloud has a package code (online). Nil = not known
	// (offline): members are only mapped. A member the tool makes is never asked about.
	MemberExists func(cloudCode string) bool
	// MemberDescription gives the description OPERA Cloud holds for a member package, asked for
	// every member (the tool's own too). Nil or "" = the member is sent without one (offline).
	MemberDescription func(cloudCode string) string
}

// PackageGroupBody is the postPackageGroup body.
type PackageGroupBody struct {
	PackageGroups PackageGroupsInfo `json:"packageGroups"`
}

type PackageGroupsInfo struct {
	HotelID      string             `json:"hotelId"`
	PackageGroup []PackageGroupInfo `json:"packageGroup"`
}

// PackageGroupInfo is packageGroupType; only the fields V5 fills.
type PackageGroupInfo struct {
	Code             string               `json:"code"`
	Description      string               `json:"description,omitempty"`
	MembersList      []PackageGroupMember `json:"membersList"`
	SellSeparate     *bool                `json:"sellSeparate,omitempty"`
	ShortDescription string               `json:"shortDescription,omitempty"`
}

// PackageGroupMember is one member (packageCodeType: code and description, as Oracle's
// sample). UAT refused members with the code only (phase 39c, decisions.md 2026-11-25). V5
// group exports carry no member descriptions, so it is the one OPERA Cloud holds.
type PackageGroupMember struct {
	Code        string `json:"code"`
	Description string `json:"description,omitempty"`
}

// PackageGroupTargetCode is the cloud code a V5 group is created under: its PackageGroupsMapping
// entry, else the V5 code unchanged (user, 2026-11-24, the package and rate plan rule).
func PackageGroupTargetCode(res Resolver, v5 string) (string, error) {
	v5 = trim(v5)
	if res.Seen != nil && v5 != "" {
		res.Seen(mapPackageGroup, v5)
	}
	f := res.Mapping.File(mapPackageGroup)
	if f == nil {
		f = &mapping.File{Name: mapPackageGroup + ".json"}
	}
	r, err := f.Resolve(v5, func(string) bool { return true }, false)
	return r.Code, err
}

// PackageGroupMapped is the cloud code of an explicit PackageGroupsMapping entry for a V5 code
// (phase 40f); false when the file has none for it (the same-code rule does not count here).
func PackageGroupMapped(res Resolver, v5 string) (string, bool) {
	f := res.Mapping.File(mapPackageGroup)
	if f == nil || trim(v5) == "" {
		return "", false
	}
	r, err := f.Resolve(trim(v5), func(string) bool { return false }, false)
	if err != nil || r.Code == "" || r.Rule != mapping.RuleExplicit { // migrateAsIs is no proof of a group
		return "", false
	}
	return r.Code, true
}

// PackageGroup builds the postPackageGroup body. A member that cannot be mapped, or that is not
// in OPERA Cloud and not made by the tool, is an error (user, 2026-11-24): the group is not
// sent with members missing. The body is nil when the group has errors.
func PackageGroup(x *oxi.Package, opt PackageGroupOptions) (*PackageGroupBody, []Problem) {
	b := &builder{res: opt.Resolver}
	v5 := PackageCode(x)
	if v5 == "" {
		b.ps.add(SeverityError, "packageCode", "", "package group has no code")
		return nil, b.ps
	}
	target, err := PackageGroupTargetCode(b.res, v5)
	if err != nil {
		b.ps.add(SeverityError, "packageCode", v5, err.Error())
		return nil, b.ps
	}
	if n := len([]rune(target)); n > packageGroupMaxCode {
		b.ps.add(SeverityError, "packageCode", target, "package group code longer than "+strconv.Itoa(packageGroupMaxCode)+" characters")
	}
	g := PackageGroupInfo{
		Code:             target,
		Description:      b.packageText("packageDescription", x.Description, packageMaxDescription),
		ShortDescription: b.packageText("shortDescription", x.ShortDescription, packageMaxShort),
		SellSeparate:     flag(x.SellSeparate),
		MembersList:      b.groupMembers(x.Members, opt),
	}
	if len(g.MembersList) == 0 && !HasErrors(b.ps) {
		b.ps.add(SeverityError, "packageList", "", "package group has no member package")
	}
	if HasErrors(b.ps) {
		return nil, b.ps
	}
	return &PackageGroupBody{PackageGroups: PackageGroupsInfo{HotelID: opt.HotelID, PackageGroup: []PackageGroupInfo{g}}}, b.ps
}

// groupMembers resolves each V5 member as a rate's packages do: the tool's own package first,
// else PackageProductMapping. Members that fold into one cloud code are sent once.
func (b *builder) groupMembers(v5 []string, opt PackageGroupOptions) []PackageGroupMember {
	var out []PackageGroupMember
	seen := map[string]bool{}
	for i, v := range v5 {
		v = trim(v)
		if v == "" {
			continue
		}
		field := "packageList[" + strconv.Itoa(i+1) + "]"
		c, ours := "", false
		if opt.Created != nil {
			c = opt.Created(v)
			ours = c != ""
		}
		if c == "" {
			c = b.code(mapPackage, field, v, SeverityError)
		}
		if c == "" || seen[c] {
			continue
		}
		if !ours && opt.MemberExists != nil && !opt.MemberExists(c) {
			b.ps.add(SeverityError, field, v, "member package "+c+" is not in OPERA Cloud and not created by this tool: the group is not sent")
			continue
		}
		seen[c] = true
		m := PackageGroupMember{Code: c}
		if opt.MemberDescription != nil {
			m.Description = opt.MemberDescription(c)
		}
		out = append(out, m)
	}
	return out
}
