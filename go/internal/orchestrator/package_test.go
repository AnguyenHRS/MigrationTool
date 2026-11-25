package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

func (f *fakeCloud) GetPackage(_ context.Context, code string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pkgGets++
	return f.packages[code], nil
}

func (f *fakeCloud) CreatePackage(_ context.Context, code string, body []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pkgBodies = append(f.pkgBodies, code+" "+string(body))
	var err error
	lost := false
	if f.pkgErr != nil {
		err, lost = f.pkgErr(len(f.pkgBodies))
	}
	if err != nil && !lost {
		return err
	}
	var b transform.PackageBody
	if e := json.Unmarshal(body, &b); e != nil || b.PackageCode.Code != code {
		return errors.New("body does not hold the package code of the path")
	}
	if f.packages == nil {
		f.packages = map[string]bool{}
	}
	f.packages[code] = true
	f.pkgUpd.set(code, b.PackageCode)
	return err
}

// packageResolver: the shared catalogue with the KIBKK1 rate lists and the EH transaction codes
// of the package samples, leaving out the rate-list codes in drop.
func packageResolver(t *testing.T, drop ...string) transform.Resolver {
	t.Helper()
	d := map[string]bool{}
	for _, c := range drop {
		d[c] = true
	}
	return mergedResolver(t, d, "rate-catalogue", "package-catalogue")
}

func packagePlanOptions(t *testing.T, drop ...string) Options {
	o := options(t, 2, nil)
	res := packageResolver(t, drop...)
	o.Package = transform.PackageOptions{Resolver: res, HotelID: "EH"}
	o.Rate = transform.RateOptions{Resolver: res, HotelID: "KIBKK1"}
	return o
}

func packagePostOptions(t *testing.T, st *store.Store, cloud Cloud, drop ...string) PostOptions {
	o := postOptions(t, st, cloud)
	res := packageResolver(t, drop...)
	o.Package = transform.PackageOptions{Resolver: res, HotelID: "EH"}
	o.Rate = transform.RateOptions{Resolver: res, HotelID: "KIBKK1"}
	return o
}

func packageSamples(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(testdata, "samples", "package", "*.xml"))
	if err != nil || len(files) != 4 {
		t.Fatalf("package samples: %v %v", files, err)
	}
	return files
}

// packageFile writes a variant of the BF4$ sample (two details, transaction code 2006) into
// dir: edit changes its text.
func packageFile(t *testing.T, dir, name string, edit func(string) string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(testdata, "samples", "package", "eh.packages.1533.xml"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(edit(string(raw))), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// bfPackage turns the BF4$ sample into package BF (the code the BNB rate sample uses) with
// OXI label n; bad = an unmapped transaction code, so the package cannot be posted.
func bfPackage(n string, bad bool) func(string) string {
	return func(s string) string {
		s = strings.Replace(s, "<packageCode>BF4$</packageCode>", "<packageCode>BF</packageCode>", 1)
		s = strings.Replace(s, "|PACKAGES|1533|", "|PACKAGES|"+n+"|", 1)
		if bad {
			s = strings.Replace(s, "<departmentCode>2006</departmentCode>", "<departmentCode>NOPE</departmentCode>", 1)
		}
		return s
	}
}

// TestPlanPackages: acceptance check of phase 15b. The dry run plans getPackage and
// postPackage of every package after the profiles; the body is the transformer's.
func TestPlanPackages(t *testing.T) {
	files := append(packageSamples(t), filepath.Join(testdata, "samples", "profile", "49463.xml"))
	p, err := BuildPlan(context.Background(), files, packagePlanOptions(t))
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(ops(p.Requests), ",")
	want := "postProfile 49463,getPackage BENARAS,postPackage BENARAS,getPackage BF4$,postPackage BF4$," +
		"getPackage BFADV,postPackage BFADV,getPackage MINIBAR,postPackage MINIBAR"
	if got != want {
		t.Errorf("requests %s", got)
	}
	if c := p.Packages; c == nil || c.Planned != 4 || c.Invalid+c.Skipped+c.Superseded != 0 {
		t.Errorf("counts %+v", p.Packages)
	}
	if r := p.Requests[6]; r.Path != "/rtp/v1/hotels/EH/packages/BFADV" || r.Body.(*transform.PackageBody).PackageCode.Code != "BFADV" {
		t.Errorf("request %+v", r)
	}
	for _, i := range p.Problems {
		if i.Severity == transform.SeverityError {
			t.Errorf("error %+v", i)
		}
	}
}

// TestPlanPackageSuperseded: of two files with one package code the higher OXI label is planned.
func TestPlanPackageSuperseded(t *testing.T) {
	newer := packageFile(t, t.TempDir(), "eh.packages.1600.xml", func(s string) string {
		return strings.Replace(s, "|PACKAGES|1533|", "|PACKAGES|1600|", 1)
	})
	p, err := BuildPlan(context.Background(), append(packageSamples(t), newer), packagePlanOptions(t))
	if err != nil {
		t.Fatal(err)
	}
	if p.Packages.Planned != 4 || p.Packages.Superseded != 1 {
		t.Errorf("counts %+v", p.Packages)
	}
	for _, r := range p.Requests {
		if r.SrcID == "BF4$" && r.File != newer {
			t.Errorf("%s from %s, want the newer file", r.Operation, r.File)
		}
	}
}

// TestPlanRateWaitsForPackage: a rate whose package is in the run is planned after it and uses
// its code; when that package cannot be posted, the rate waits for it, unless the hotel has the
// package already.
func TestPlanRateWaitsForPackage(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	good := packageFile(t, dir, "eh.packages.1700.xml", bfPackage("1700", false))
	rates := rateSamples(t)

	p, err := BuildPlan(ctx, append([]string{good}, rates...), packagePlanOptions(t, "BF"))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(ops(p.Requests), ","); got != "getPackage BF,postPackage BF,getRatePlan BNB,postRatePlan BNB,postRatePlanSchedules BNB" {
		t.Errorf("requests %s", got)
	}

	bad := packageFile(t, t.TempDir(), "eh.packages.1700.xml", bfPackage("1700", true))
	p, err = BuildPlan(ctx, append([]string{bad}, rates...), packagePlanOptions(t, "BF"))
	if err != nil {
		t.Fatal(err)
	}
	if p.Packages.Invalid != 1 || p.Rates.Waiting != 1 || len(p.Requests) != 0 || len(p.Waiting) != 1 ||
		strings.Join(p.Waiting[0].Missing, ",") != "package:BF" {
		t.Errorf("packages %+v rates %+v requests %v waiting %+v", p.Packages, p.Rates, ops(p.Requests), p.Waiting)
	}

	// The hotel has BF: the rate does not wait for the run's copy.
	p, err = BuildPlan(ctx, append([]string{bad}, rates...), packagePlanOptions(t))
	if err != nil {
		t.Fatal(err)
	}
	if p.Rates.Planned != 1 || p.Rates.Waiting != 0 {
		t.Errorf("rates %+v waiting %+v", p.Rates, p.Waiting)
	}
}

// TestPostPackages: created after a read, files Success, jobs done; a re-run sends nothing.
func TestPostPackages(t *testing.T) {
	ctx := context.Background()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	cloud := newFakeCloud()
	opt := packagePostOptions(t, st, cloud)
	res, err := Post(ctx, packageSamples(t), opt)
	if err != nil {
		t.Fatal(err)
	}
	if c := res.Packages; c == nil || c.Created != 4 || c.Failed+c.Invalid+c.Matched+c.Past+c.Unfinished != 0 {
		t.Fatalf("counts %+v problems %+v", res.Packages, res.Problems)
	}
	if len(cloud.pkgBodies) != 4 || cloud.pkgGets != 4 {
		t.Errorf("bodies %d gets %d", len(cloud.pkgBodies), cloud.pkgGets)
	}
	for f, o := range res.Files {
		if o != FileSuccess {
			t.Errorf("%s: %s", f, o)
		}
	}
	if j, ok, _ := st.Get(ctx, store.EntityPackage, "BFADV", store.StepCreate); !ok || j.Status != store.Done || j.DstID != "BFADV" {
		t.Errorf("job %+v", j)
	}
	res, err = Post(ctx, packageSamples(t), opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Packages.Skipped != 4 || len(cloud.pkgBodies) != 4 || cloud.pkgGets != 4 {
		t.Errorf("re-run: counts %+v bodies %d gets %d", res.Packages, len(cloud.pkgBodies), cloud.pkgGets)
	}
}

// TestPostPackageMatched: a package code the cloud has is matched; nothing is sent for it.
func TestPostPackageMatched(t *testing.T) {
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	cloud := newFakeCloud()
	cloud.packages = map[string]bool{"BFADV": true}
	res, err := Post(context.Background(), packageSamples(t), packagePostOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if res.Packages.Matched != 1 || res.Packages.Created != 3 || len(cloud.pkgBodies) != 3 {
		t.Errorf("counts %+v bodies %d", res.Packages, len(cloud.pkgBodies))
	}
	for _, b := range cloud.pkgBodies {
		if strings.HasPrefix(b, "BFADV ") {
			t.Error("BFADV posted although the cloud has it")
		}
	}
}

// TestPostPackageAnswers: a lost create answer is verified by reading (no second create); a
// definite refusal fails the job and the file; the next run tries it again.
func TestPostPackageAnswers(t *testing.T) {
	ctx := context.Background()
	f := []string{packageSamples(t)[0]} // BENARAS
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	cloud := newFakeCloud()
	cloud.pkgErr = func(n int) (error, bool) { return errors.New("timeout"), n == 1 }
	res, err := Post(ctx, f, packagePostOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if res.Packages.Created != 1 || len(cloud.pkgBodies) != 1 || cloud.pkgGets != 2 {
		t.Errorf("lost answer: counts %+v bodies %d gets %d", res.Packages, len(cloud.pkgBodies), cloud.pkgGets)
	}

	st = openStore(t, filepath.Join(t.TempDir(), "store.db"))
	cloud = newFakeCloud()
	cloud.pkgErr = func(n int) (error, bool) {
		if n == 1 {
			return &ohip.HTTPError{Op: "postPackage", Status: 400, Detail: "INVALID"}, false
		}
		return nil, false
	}
	opt := packagePostOptions(t, st, cloud)
	res, err = Post(ctx, f, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Packages.Failed != 1 || res.Files[f[0]] != FileFailed {
		t.Errorf("refused: counts %+v files %v", res.Packages, res.Files)
	}
	if j, _, _ := st.Get(ctx, store.EntityPackage, "BENARAS", store.StepCreate); j.Status != store.Failed {
		t.Errorf("job %+v", j)
	}
	if res, err = Post(ctx, f, opt); err != nil || res.Packages.Created != 1 || len(cloud.pkgBodies) != 2 {
		t.Errorf("retry: %v counts %+v bodies %d", err, res.Packages, len(cloud.pkgBodies))
	}
}

// TestPostPackageAllDetails: every V5 detail is posted with its own dates, past ones included
// (decisions.md 2026-11-24): BF4$ keeps its 2020 detail.
func TestPostPackageAllDetails(t *testing.T) {
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	cloud := newFakeCloud()
	f := packageFile(t, t.TempDir(), "eh.packages.1533.xml", func(s string) string { return s })
	res, err := Post(context.Background(), []string{f}, packagePostOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if res.Packages.Created != 1 || res.Packages.Past != 0 || len(cloud.pkgBodies) != 1 {
		t.Fatalf("counts %+v bodies %d", res.Packages, len(cloud.pkgBodies))
	}
	if s := cloud.pkgUpd.pkgs["BF4$"].Schedules; len(s) < 2 || s[0].NewTimeSpan.StartDate >= "2021-01-01" {
		t.Errorf("schedules %+v", s)
	}
}

// TestPostPackageResend (phase 38b): post --resend-packages reads back an unchanged package the
// tool created and sends it whole when the cloud lacks a V5 detail; a second run sends nothing;
// without the flag nothing is read; a package matched to the hotel's own is never sent.
func TestPostPackageResend(t *testing.T) {
	ctx := context.Background()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	cloud := newFakeCloud()
	opt := packagePostOptions(t, st, cloud)
	f := packageFile(t, t.TempDir(), "eh.packages.1533.xml", func(s string) string { return s })
	if res, err := Post(ctx, []string{f}, opt); err != nil || res.Packages.Created != 1 {
		t.Fatalf("create: %v %+v", err, res.Packages)
	}
	// As the old rule left it: only the last detail in the cloud.
	p := cloud.pkgUpd.pkgs["BF4$"]
	all := len(p.Schedules)
	p.Schedules = p.Schedules[all-1:]
	cloud.pkgUpd.set("BF4$", p)

	if res, _ := Post(ctx, []string{f}, opt); res.Packages.Skipped != 1 || len(cloud.pkgUpd.puts) != 0 {
		t.Fatalf("without the flag: %+v puts %d", res.Packages, len(cloud.pkgUpd.puts))
	}
	opt.ResendPackages = true
	res, err := Post(ctx, []string{f}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Packages.Updated != 1 || len(cloud.pkgUpd.puts) != 1 || len(cloud.pkgUpd.pkgs["BF4$"].Schedules) != all {
		t.Fatalf("resend: %+v puts %d problems %+v", res.Packages, len(cloud.pkgUpd.puts), res.Problems)
	}
	if !strings.Contains(cloud.pkgUpd.puts[0], `"adjustOverlappingRange":true`) {
		t.Errorf("putPackage %s", cloud.pkgUpd.puts[0])
	}
	if res, _ = Post(ctx, []string{f}, opt); res.Packages.Skipped != 1 || len(cloud.pkgUpd.puts) != 1 {
		t.Errorf("second resend: %+v puts %d", res.Packages, len(cloud.pkgUpd.puts))
	}

	// Matched: the hotel's package, never sent.
	st2 := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	cloud2 := newFakeCloud()
	cloud2.packages = map[string]bool{"BF4$": true}
	opt2 := packagePostOptions(t, st2, cloud2)
	opt2.ResendPackages = true
	for range 2 {
		if res, _ := Post(ctx, []string{f}, opt2); len(cloud2.pkgBodies)+len(cloud2.pkgUpd.puts) != 0 {
			t.Fatalf("matched: %+v bodies %d puts %d", res.Packages, len(cloud2.pkgBodies), len(cloud2.pkgUpd.puts))
		}
	}
}

// TestPlanPackageResend: the dry run plans getPackage and putPackage for a package the tool
// created, export unchanged, only with --resend-packages.
func TestPlanPackageResend(t *testing.T) {
	ctx := context.Background()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	f := packageFile(t, t.TempDir(), "eh.packages.1533.xml", func(s string) string { return s })
	if res, err := Post(ctx, []string{f}, packagePostOptions(t, st, newFakeCloud())); err != nil || res.Packages.Created != 1 {
		t.Fatalf("create: %v %+v", err, res.Packages)
	}
	o := packagePlanOptions(t)
	o.Store = st
	p, err := BuildPlan(ctx, []string{f}, o)
	if err != nil || len(p.Requests) != 0 {
		t.Fatalf("without the flag: %v %v", err, ops(p.Requests))
	}
	o.ResendPackages = true
	if p, err = BuildPlan(ctx, []string{f}, o); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(ops(p.Requests), ","); got != "getPackage BF4$,putPackage BF4$" || p.Packages.Updates != 1 {
		t.Errorf("requests %s counts %+v", got, p.Packages)
	}
}

// TestPostRateWaitsForPackage: a rate whose run package could not be posted waits on it; once
// the package is posted, the rate goes with the package's code.
func TestPostRateWaitsForPackage(t *testing.T) {
	ctx := context.Background()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	cloud := newFakeCloud()
	opt := packagePostOptions(t, st, cloud, "BF")
	bad := packageFile(t, t.TempDir(), "eh.packages.1700.xml", bfPackage("1700", true))
	res, err := Post(ctx, append([]string{bad}, rateSamples(t)...), opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Packages.Invalid != 1 || res.Rates.Waiting != 1 || len(cloud.rateBodies) != 0 {
		t.Fatalf("packages %+v rates %+v", res.Packages, res.Rates)
	}
	if j, _, _ := st.Get(ctx, store.EntityRate, "BNB", store.StepCreate); j.Status != store.Waiting || j.WaitingOn != "package:BF" {
		t.Errorf("rate job %+v", j)
	}
	good := packageFile(t, t.TempDir(), "eh.packages.1700.xml", bfPackage("1700", false))
	if res, err = Post(ctx, append([]string{good}, rateSamples(t)...), opt); err != nil {
		t.Fatal(err)
	}
	// BF is a detail package of BNB, so it is in the schedules.
	if res.Packages.Created != 1 || res.Rates.Created != 1 || len(cloud.schedBodies) != 1 || !strings.Contains(cloud.schedBodies[0], `{"code":"BF"}`) {
		t.Errorf("packages %+v rates %+v schedules %v", res.Packages, res.Rates, cloud.schedBodies)
	}
}

// TestPostPackageResendBuckets (phase 38d): a package in the cloud without its Bucket2 price
// (posted before the tool read bucket prices) is resent whole and read back with it.
func TestPostPackageResendBuckets(t *testing.T) {
	ctx := context.Background()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	cloud := newFakeCloud()
	opt := packagePostOptions(t, st, cloud)
	f := packageFile(t, t.TempDir(), "eh.packages.1533.xml", func(s string) string {
		return strings.Replace(s, "<price>92520</price>", "<price>0</price><bucket2Price>30.8</bucket2Price>", 1)
	})
	if res, err := Post(ctx, []string{f}, opt); err != nil || res.Packages.Created != 1 {
		t.Fatalf("create: %v %+v", err, res.Packages)
	}
	if !strings.Contains(cloud.pkgBodies[0], `{"bucket":"Bucket2","unitPrice":30.8}`) {
		t.Fatalf("postPackage %s", cloud.pkgBodies[0])
	}
	// As a post before phase 38d left it: the base price only.
	p := cloud.pkgUpd.pkgs["BF4$"]
	for i := range p.Schedules {
		p.Schedules[i].SchedulePrices = p.Schedules[i].SchedulePrices[:1]
	}
	cloud.pkgUpd.set("BF4$", p)
	opt.ResendPackages = true
	res, err := Post(ctx, []string{f}, opt)
	if err != nil || res.Packages.Updated != 1 || len(cloud.pkgUpd.puts) != 1 {
		t.Fatalf("resend: %v %+v puts %d problems %+v", err, res.Packages, len(cloud.pkgUpd.puts), res.Problems)
	}
	if got := cloud.pkgUpd.pkgs["BF4$"].Schedules[0].SchedulePrices; len(got) != 2 || got[1].Bucket != "Bucket2" {
		t.Errorf("cloud prices %+v", got)
	}
	if res, _ = Post(ctx, []string{f}, opt); res.Packages.Skipped != 1 || len(cloud.pkgUpd.puts) != 1 {
		t.Errorf("second resend: %+v puts %d", res.Packages, len(cloud.pkgUpd.puts))
	}
}
