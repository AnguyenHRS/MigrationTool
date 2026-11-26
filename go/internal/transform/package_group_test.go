package transform

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/oxi"
)

// groupMapping is the VPIRH PackageProductMapping of the AI-BPV-OTA and BB-BPV-OTA members
// (2026-11-24): two V5 codes fold into one cloud code twice. groups maps the group codes.
func groupResolver(t *testing.T, groups map[string][]string) Resolver {
	t.Helper()
	dir := t.TempDir()
	write := func(name string, coll map[string][]string) {
		data, err := json.Marshal(map[string]any{"defaultValue": "", "migrateAsIs": false, "collection": coll})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("PackageProductMapping.json", map[string][]string{
		"BFBGCADN": {"BFBPVADOT"}, "BFBGCCHN": {"BFBPVCDOT"},
		"BVBGCADN": {"BVBPVADOT", "BVDPVADOT"}, "BVBGCCHN": {"BVBPVCDOT", "BVDPVCDOT"},
		"DNBGCADN": {"DIBPVADOT"}, "DNBGCCHN": {"DIBPVCDOT"},
	})
	write("PackageGroupsMapping.json", groups)
	set, err := mapping.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return Resolver{Mapping: set}
}

func groupSample(t *testing.T, label string) *oxi.Package {
	t.Helper()
	f, err := oxi.ParseFile(filepath.Join("testdata", "packagegroup", "vpirh.packages."+label+".xml"))
	if err != nil {
		t.Fatal(err)
	}
	return f.Package
}

// TestPackageGroupBody: AI-BPV-OTA (8 V5 members, 6 cloud codes) gives Oracle's sample shape.
func TestPackageGroupBody(t *testing.T) {
	b, ps := PackageGroup(groupSample(t, "31504201"), PackageGroupOptions{Resolver: groupResolver(t, nil), HotelID: "VPIRH"})
	if HasErrors(ps) || b == nil {
		t.Fatalf("%+v %+v", b, ps)
	}
	got, _ := json.Marshal(b)
	want := `{"packageGroups":{"hotelId":"VPIRH","packageGroup":[{"code":"AI-BPV-OTA","description":"All Inclusive - Beach Pool Villa OTA",` +
		`"membersList":[{"code":"BFBGCADN"},{"code":"BFBGCCHN"},{"code":"BVBGCADN"},{"code":"BVBGCCHN"},{"code":"DNBGCADN"},{"code":"DNBGCCHN"}],` +
		`"sellSeparate":true,"shortDescription":"BPV OTA AI"}]}}`
	if string(got) != want {
		t.Errorf("body\n%s\nwant\n%s", got, want)
	}
}

// TestPackageGroupMemberDescriptions (phase 39c): each member is sent with the description the
// cloud holds for its code (the tool's own member too); without one, or offline, it is left
// out, never sent empty.
func TestPackageGroupMemberDescriptions(t *testing.T) {
	asked := map[string]int{}
	opt := PackageGroupOptions{Resolver: groupResolver(t, nil), HotelID: "VPIRH",
		Created: func(v5 string) string { return map[string]string{"BFBPVADOT": "BFNEW"}[v5] },
		MemberDescription: func(c string) string {
			asked[c]++
			return map[string]string{"BFNEW": "New breakfast", "BFBGCCHN": "Child breakfast"}[c]
		}}
	b, ps := PackageGroup(groupSample(t, "31504225"), opt)
	if HasErrors(ps) || b == nil {
		t.Fatalf("%+v %+v", b, ps)
	}
	got, _ := json.Marshal(b.PackageGroups.PackageGroup[0].MembersList)
	if want := `[{"code":"BFNEW","description":"New breakfast"},{"code":"BFBGCCHN","description":"Child breakfast"}]`; string(got) != want {
		t.Errorf("members %s, want %s", got, want)
	}
	if len(asked) != 2 || asked["BFNEW"] != 1 || asked["BFBGCCHN"] != 1 {
		t.Errorf("asked %v", asked)
	}
	// The cloud holds no description: the member keeps its code only, no "".
	opt.MemberDescription = func(string) string { return "" }
	b, _ = PackageGroup(groupSample(t, "31504225"), opt)
	if got, _ := json.Marshal(b); strings.Contains(string(got), `"description":""`) {
		t.Errorf("empty description sent: %s", got)
	}
}

// TestPackageGroupRules: the group code mapping, the tool's own member, a group without a short
// description, and each error that keeps the group from being sent.
func TestPackageGroupRules(t *testing.T) {
	codes := func(b *PackageGroupBody) string {
		var out []string
		for _, m := range b.PackageGroups.PackageGroup[0].MembersList {
			out = append(out, m.Code)
		}
		return b.PackageGroups.PackageGroup[0].Code + ":" + strings.Join(out, ",")
	}
	// PackageGroupsMapping entry wins; else the V5 code.
	res := groupResolver(t, map[string][]string{"BB-POOL": {"BB-BPV-OTA"}})
	b, ps := PackageGroup(groupSample(t, "31504225"), PackageGroupOptions{Resolver: res})
	if HasErrors(ps) || codes(b) != "BB-POOL:BFBGCADN,BFBGCCHN" {
		t.Errorf("mapped code: %+v %+v", b, ps)
	}
	// A member the tool creates in this run keeps its own cloud code and is not asked about.
	opt := PackageGroupOptions{Resolver: groupResolver(t, nil),
		Created:      func(v5 string) string { return map[string]string{"BFBPVADOT": "BFNEW"}[v5] },
		MemberExists: func(c string) bool { return c != "BFNEW" }}
	if b, ps = PackageGroup(groupSample(t, "31504225"), opt); HasErrors(ps) || codes(b) != "BB-BPV-OTA:BFNEW,BFBGCCHN" {
		t.Errorf("own member: %+v %+v", b, ps)
	}
	// No short description in V5 (AI-LAG-OTA): left out, not sent empty.
	lag := groupSample(t, "31504215")
	lag.Members = []string{"BFBPVADOT"}
	if b, ps = PackageGroup(lag, PackageGroupOptions{Resolver: groupResolver(t, nil)}); HasErrors(ps) || b.PackageGroups.PackageGroup[0].ShortDescription != "" {
		t.Errorf("no short description: %+v %+v", b, ps)
	}
	for _, tc := range []struct {
		name, field string
		edit        func(*oxi.Package, *PackageGroupOptions)
	}{
		{"unmapped member", "packageList[1]", func(x *oxi.Package, _ *PackageGroupOptions) { x.Members[0] = "NOPE" }},
		{"member not in the cloud", "packageList[2]", func(_ *oxi.Package, o *PackageGroupOptions) {
			o.MemberExists = func(c string) bool { return c != "BFBGCCHN" }
		}},
		{"code over 20", "packageCode", func(x *oxi.Package, _ *PackageGroupOptions) { x.Code = strings.Repeat("G", 21) }},
		{"no member", "packageList", func(x *oxi.Package, _ *PackageGroupOptions) { x.Members = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := groupSample(t, "31504225")
			o := PackageGroupOptions{Resolver: groupResolver(t, nil)}
			tc.edit(x, &o)
			if b, ps := PackageGroup(x, o); b != nil || !hasProblem(ps, SeverityError, tc.field) {
				t.Errorf("body %+v problems %+v", b, ps)
			}
		})
	}
}

// TestRatePackageGroups (phase 40f, user 2026-11-26): a rate package code is a package first;
// one that is no package is a package group when the run or job store has it, when
// PackageGroupsMapping maps it, or (online) when OPERA Cloud has it. It then goes to
// packageGroups, and Map codes lists it under PackageGroupsMapping. Neither: one error that
// says no group was found either.
func TestRatePackageGroups(t *testing.T) {
	res := groupResolver(t, map[string][]string{"AI-BPV-GRP": {"AI-BPV-USD"}})
	seen := map[string]string{}
	res.Seen = func(file, v5 string) { seen[v5] = file }
	run := func(v5 string) string { return map[string]string{"AI-BPV-OTA": "AI-BPV-OTA"}[v5] }
	cloud := func(code string) bool { return code == "FB-WV-USD" }
	b := &builder{res: res}
	p := b.ratePackages("RateDetails/RateDetail[1]/packages",
		[]string{"BFBPVADOT", "AI-BPV-OTA", "AI-BPV-USD", "FB-WV-USD", "NOPE"},
		RateOptions{PackageGroup: run, PackageGroupExists: cloud})
	if p == nil {
		t.Fatal("no packages")
	}
	got, _ := json.Marshal(p)
	want := `{"packageGroups":[{"code":"AI-BPV-OTA"},{"code":"AI-BPV-GRP"},{"code":"FB-WV-USD"}],"packages":[{"code":"BFBGCADN"}]}`
	if string(got) != want {
		t.Errorf("packages\n got %s\nwant %s", got, want)
	}
	if len(b.ps) != 1 || b.ps[0].Code != "NOPE" || !strings.Contains(b.ps[0].Problem, "not a package group either") {
		t.Errorf("problems %+v", b.ps)
	}
	for v5, file := range map[string]string{"BFBPVADOT": mapPackage, "AI-BPV-OTA": mapPackageGroup, "AI-BPV-USD": mapPackageGroup,
		"FB-WV-USD": mapPackageGroup, "NOPE": mapPackage} {
		if seen[v5] != file {
			t.Errorf("Map codes lists %s under %q, want %q", v5, seen[v5], file)
		}
	}
	// Offline, with nothing known of a group, the code stays a package error, as before.
	b = &builder{res: res}
	if p := b.ratePackages("packages", []string{"AI-BPV-OTA"}, RateOptions{}); p != nil || len(b.ps) != 1 {
		t.Errorf("offline: %+v %+v", p, b.ps)
	}
}
