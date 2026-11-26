package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// groupFake keeps package groups as OPERA does: code -> members.
type groupFake struct {
	groups map[string][]string
	bodies []string // every postPackageGroup body
	gets   int
	err    func(n int) (err error, lost bool)
	drop   string         // a member OPERA leaves out on create
	reads  map[string]int // member package reads (PackageDescription) by code
}

// PackageDescription answers as getPackage's header: the fake's package description is
// "<code> package".
func (f *fakeCloud) PackageDescription(_ context.Context, code string) (string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.groups.reads == nil {
		f.groups.reads = map[string]int{}
	}
	f.groups.reads[code]++
	if !f.packages[code] {
		return "", false, nil
	}
	return code + " package", true, nil
}

func (f *fakeCloud) GetPackageGroup(_ context.Context, code string) ([]string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.groups.gets++
	m, ok := f.groups.groups[code]
	return m, ok, nil
}

func (f *fakeCloud) CreatePackageGroup(_ context.Context, code string, body []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.groups.bodies = append(f.groups.bodies, string(body))
	var err error
	lost := false
	if f.groups.err != nil {
		err, lost = f.groups.err(len(f.groups.bodies))
	}
	if err != nil && !lost {
		return err
	}
	var b transform.PackageGroupBody
	if e := json.Unmarshal(body, &b); e != nil || b.PackageGroups.PackageGroup[0].Code != code {
		return errors.New("body does not hold the group code")
	}
	var members []string
	for _, m := range b.PackageGroups.PackageGroup[0].MembersList {
		if m.Description == "" { // as HRSSG-UAT answered members with their code only (39c)
			return &ohip.HTTPError{Op: "postPackageGroup", Status: 400, Detail: "Value Package Codes cannot be empty"}
		}
		if m.Code != f.groups.drop {
			members = append(members, m.Code)
		}
	}
	sort.Strings(members)
	if f.groups.groups == nil {
		f.groups.groups = map[string][]string{}
	}
	f.groups.groups[code] = members
	return err
}

// groupFile writes package group GRP (EH) with the given V5 members into dir.
func groupFile(t *testing.T, dir string, members ...string) string {
	t.Helper()
	var list strings.Builder
	for _, m := range members {
		list.WriteString("   <packageList>" + m + "</packageList>\n")
	}
	src := "<?xml version = '1.0' encoding = 'UTF-8'?><?Label EH|PACKAGES|1900|SUCCESS?>\n" +
		`<Package xmlns="packages.fidelio.3.0" packageAction="SYNCHRONIZE" packageElement="GROUP">` + "\n" +
		"   <hotelCode>EH</hotelCode>\n   <packageCode>GRP</packageCode>\n" +
		"   <packageDescription>Test group</packageDescription>\n   <shortDescription>Test group</shortDescription>\n" +
		list.String() +
		"   <sellSeparate>1</sellSeparate>\n   <containsInactiveDetails>1</containsInactiveDetails>\n</Package>"
	path := filepath.Join(dir, "eh.packages.1900.xml")
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// groupRun: the BENARAS and BF4$ package files plus group GRP of BF4$, BENARAS and the hotel's
// own ITSBE (in the catalogue and the cloud).
func groupRun(t *testing.T) (files []string, cloud *fakeCloud, opt PostOptions, st *store.Store) {
	t.Helper()
	dir := t.TempDir()
	bf := packageFile(t, dir, "eh.packages.1533.xml", func(s string) string { return s })
	ben := filepath.Join(dir, "eh.packages.1521.xml")
	raw, err := os.ReadFile(filepath.Join(testdata, "samples", "package", "eh.packages.1521.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ben, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	st = openStore(t, filepath.Join(t.TempDir(), "store.db"))
	cloud = newFakeCloud()
	cloud.packages = map[string]bool{"ITSBE": true}
	return []string{ben, bf, groupFile(t, dir, "BF4$", "BENARAS", "ITSBE")}, cloud, packagePostOptions(t, st, cloud), st
}

// TestPostPackageGroup: created after its member packages, with their cloud codes once each,
// read back; files Success; a re-run sends nothing.
func TestPostPackageGroup(t *testing.T) {
	ctx := context.Background()
	files, cloud, opt, st := groupRun(t)
	res, err := Post(ctx, files, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Packages.Created != 2 || res.PackageGroups == nil || res.PackageGroups.Created != 1 || len(cloud.groups.bodies) != 1 {
		t.Fatalf("packages %+v groups %+v bodies %d problems %+v", res.Packages, res.PackageGroups, len(cloud.groups.bodies), res.Problems)
	}
	// Each member with the description OPERA holds (phase 39c), the tool's own packages too.
	if b := cloud.groups.bodies[0]; !strings.Contains(b, `"membersList":[{"code":"BF4$","description":"BF4$ package"},{"code":"BENARAS","description":"BENARAS package"},{"code":"ITSBE","description":"ITSBE package"}]`) || !strings.Contains(b, `"hotelId":"EH"`) {
		t.Errorf("body %s", b)
	}
	// One read per member code answers both the member check and the description.
	if r := cloud.groups.reads; len(r) != 3 || r["BF4$"] != 1 || r["BENARAS"] != 1 || r["ITSBE"] != 1 {
		t.Errorf("member reads %v", r)
	}
	if res.Files[files[2]] != FileSuccess {
		t.Errorf("group file %s", res.Files[files[2]])
	}
	if j, ok, _ := st.Get(ctx, store.EntityPackageGroup, "GRP", store.StepCreate); !ok || j.Status != store.Done || j.DstID != "GRP" {
		t.Errorf("job %+v", j)
	}
	if res, _ = Post(ctx, files, opt); res.PackageGroups.Skipped != 1 || len(cloud.groups.bodies) != 1 {
		t.Errorf("re-run %+v bodies %d", res.PackageGroups, len(cloud.groups.bodies))
	}
}

// TestPostPackageGroupMatched: a group code the hotel has is matched with one read; never sent.
func TestPostPackageGroupMatched(t *testing.T) {
	files, cloud, opt, _ := groupRun(t)
	cloud.groups.groups = map[string][]string{"GRP": {"OTHER"}}
	res, err := Post(context.Background(), files, opt)
	if err != nil || res.PackageGroups.Matched != 1 || len(cloud.groups.bodies) != 0 {
		t.Errorf("%v %+v bodies %d", err, res.PackageGroups, len(cloud.groups.bodies))
	}
}

// TestPostPackageGroupWaits: a member package of the run that is refused makes the group wait;
// once it is posted, the group goes.
func TestPostPackageGroupWaits(t *testing.T) {
	ctx := context.Background()
	files, cloud, opt, _ := groupRun(t)
	cloud.pkgErr = func(n int) (error, bool) {
		if n == 2 { // BF4$, the second package posted
			return &ohip.HTTPError{Op: "postPackage", Status: 400, Detail: "INVALID"}, false
		}
		return nil, false
	}
	res, err := Post(ctx, files, opt)
	if err != nil || res.PackageGroups.Waiting != 1 || len(cloud.groups.bodies) != 0 || res.Files[files[2]] != FilePending {
		t.Fatalf("%v %+v bodies %d file %s", err, res.PackageGroups, len(cloud.groups.bodies), res.Files[files[2]])
	}
	cloud.pkgErr = nil
	if res, _ = Post(ctx, files, opt); res.PackageGroups.Created != 1 || len(cloud.groups.bodies) != 1 {
		t.Errorf("second run %+v bodies %d problems %+v", res.PackageGroups, len(cloud.groups.bodies), res.Problems)
	}
}

// TestPostPackageGroupInvalid: an unmapped member, or one OPERA Cloud does not have, keeps the
// group from being sent (user, 2026-11-24).
func TestPostPackageGroupInvalid(t *testing.T) {
	for _, tc := range []struct {
		name    string
		members []string
		cloud   map[string]bool
	}{
		{"unmapped member", []string{"BF4$", "NOPE"}, map[string]bool{"ITSBE": true}},
		{"member not in the cloud", []string{"BF4$", "ITSBE"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files, cloud, opt, _ := groupRun(t)
			files[2] = groupFile(t, t.TempDir(), tc.members...)
			cloud.packages = tc.cloud
			res, err := Post(context.Background(), files, opt)
			if err != nil || res.PackageGroups.Invalid != 1 || len(cloud.groups.bodies) != 0 || res.Files[files[2]] != FileFailed {
				t.Errorf("%v %+v bodies %d file %s problems %+v", err, res.PackageGroups, len(cloud.groups.bodies), res.Files[files[2]], res.Problems)
			}
		})
	}
}

// TestPostPackageGroupAnswers: a lost create answer is found by reading (one create only); a
// member OPERA left out fails the job.
func TestPostPackageGroupAnswers(t *testing.T) {
	files, cloud, opt, _ := groupRun(t)
	cloud.groups.err = func(int) (error, bool) { return errors.New("timeout"), true }
	res, err := Post(context.Background(), files, opt)
	if err != nil || res.PackageGroups.Created != 1 || len(cloud.groups.bodies) != 1 {
		t.Errorf("lost answer: %v %+v bodies %d", err, res.PackageGroups, len(cloud.groups.bodies))
	}

	files, cloud, opt, st := groupRun(t)
	cloud.groups.drop = "ITSBE"
	res, err = Post(context.Background(), files, opt)
	j, _, _ := st.Get(context.Background(), store.EntityPackageGroup, "GRP", store.StepCreate)
	if err != nil || res.PackageGroups.Failed != 1 || j.Status != store.Failed || !strings.Contains(j.LastError, "without member(s) ITSBE") {
		t.Errorf("read-back: %v %+v job %+v", err, res.PackageGroups, j)
	}
}

// TestPlanPackageGroup: the dry run plans getPackageGroups and postPackageGroup after the
// packages; members the same post creates first count as created.
func TestPlanPackageGroup(t *testing.T) {
	files, _, _, _ := groupRun(t)
	p, err := BuildPlan(context.Background(), files, packagePlanOptions(t))
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(ops(p.Requests), ",")
	if p.PackageGroups == nil || p.PackageGroups.Planned != 1 || !strings.HasSuffix(got, "getPackageGroups GRP,postPackageGroup GRP") {
		t.Errorf("requests %s groups %+v problems %+v", got, p.PackageGroups, p.Problems)
	}
	// Phase 39f: the members the run creates carry their planned create body's description; a
	// member already in the cloud (ITSBE) the placeholder the live post fills in.
	descs := map[string]string{}
	for _, r := range p.Requests {
		if r.Operation == "postPackage" {
			descs[r.Body.(*transform.PackageBody).PackageCode.Code] = r.Body.(*transform.PackageBody).PackageCode.Header.PrimaryDetails.Description
		}
	}
	body := p.Requests[len(p.Requests)-1].Body.(*transform.PackageGroupBody)
	members := body.PackageGroups.PackageGroup[0].MembersList
	want := []transform.PackageGroupMember{{Code: "BF4$", Description: descs["BF4$"]}, {Code: "BENARAS", Description: descs["BENARAS"]},
		{Code: "ITSBE", Description: "{{packageDescription:ITSBE}}"}}
	if len(descs) != 2 || descs["BF4$"] == "" || descs["BENARAS"] == "" || !slices.Equal(members, want) {
		t.Errorf("members %+v, want %+v", members, want)
	}
}

// TestRateWaitsForGroup (phase 40f): a rate naming a package group of the run waits for it
// (packageGroup:<code>) until the group is ready: planned in a dry run, or done in the job
// store; a group not of the run never makes a rate wait.
func TestRateWaitsForGroup(t *testing.T) {
	ctx := context.Background()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res := packagePostOptions(t, st, newFakeCloud()).Package.Resolver
	run := newPackageRun(nil)
	run.addGroups([]packageSource{{code: "AI-BPV-OTA"}}, res)
	if got := run.missingCodes([]string{"AI-BPV-OTA", "OTHER-GRP"}, st, res); len(got) != 1 || got[0] != "packageGroup:AI-BPV-OTA" {
		t.Errorf("missing %v", got)
	}
	if run.groupLookup(st)("AI-BPV-OTA") != "" {
		t.Error("a group not posted yet is ready")
	}
	// Done in the job store: ready, nothing missing.
	j, err := st.Enqueue(ctx, store.EntityPackageGroup, "AI-BPV-OTA", store.StepCreate, "g.xml", "h")
	if err == nil {
		j, err = st.Begin(ctx, j)
	}
	if err == nil {
		_, err = st.Done(ctx, j, "AI-BPV-OTA")
	}
	if err != nil {
		t.Fatal(err)
	}
	if got := run.missingCodes([]string{"AI-BPV-OTA"}, st, res); len(got) != 0 || run.groupLookup(st)("AI-BPV-OTA") != "AI-BPV-OTA" {
		t.Errorf("after the group is done: missing %v", got)
	}
	// Validate: every group of the files counts, as their packages do.
	dir := t.TempDir()
	gf := groupFile(t, dir, "BF4$", "BENARAS")
	p, err := oxi.ParseFile(gf)
	if err != nil {
		t.Fatal(err)
	}
	if c := PackageGroupCodes([]oxi.PackageFile{{Path: gf, Package: p.Package}}, res, nil)(p.Package.Code); c == "" {
		t.Errorf("validate does not see the group %s", p.Package.Code)
	}
}
