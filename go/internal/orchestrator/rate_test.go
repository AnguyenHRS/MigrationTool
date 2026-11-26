package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

func (f *fakeCloud) GetRatePlan(_ context.Context, code string) (ohip.RatePlanHit, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rateGets++
	sched, ok := f.ratePlans[code]
	return ohip.RatePlanHit{Found: ok, SchedulesDefined: sched}, nil
}

func (f *fakeCloud) CreateRatePlan(_ context.Context, body []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rateBodies = append(f.rateBodies, string(body))
	var err error
	lost := false
	if f.rateErr != nil {
		err, lost = f.rateErr(len(f.rateBodies))
	}
	if err != nil && !lost {
		return err
	}
	var b transform.RatePlanBody
	if e := json.Unmarshal(body, &b); e != nil {
		return e
	}
	if f.ratePlans == nil {
		f.ratePlans = map[string]bool{}
	}
	f.ratePlans[b.RatePlan.RatePlanCode] = false
	f.rateUpd.setPlan(b.RatePlan)
	return err
}

func (f *fakeCloud) CreateRatePlanSchedules(_ context.Context, code string, body []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.schedBodies = append(f.schedBodies, code+" "+string(body))
	if f.schedMax > 0 && len(body) > f.schedMax {
		return &ohip.HTTPError{Op: "postRatePlanSchedules", Status: 413, Detail: "answer: Request content length " + strconv.Itoa(len(body)) + " bytes exceeds max allowed"}
	}
	var err error
	lost := false
	if f.schedErr != nil {
		err, lost = f.schedErr(len(f.schedBodies))
	}
	if err != nil && !lost {
		return err
	}
	if _, ok := f.ratePlans[code]; ok {
		f.ratePlans[code] = true
	}
	if e := f.rateUpd.addSchedules(code, body); e != nil {
		return e
	}
	return err
}

// rateResolver resolves the KIBKK1 rate codes: the shared catalogue with the test-only lists
// of the transform package merged in (see transform/testdata/rate-catalogue/README.md).
// withDaily=false leaves the base rate DAILY out of the cloud.
func rateResolver(t *testing.T, withDaily bool) transform.Resolver {
	t.Helper()
	drop := map[string]bool{}
	if !withDaily {
		drop["DAILY"] = true
	}
	return mergedResolver(t, drop, "rate-catalogue")
}

// mergedResolver resolves against the shared catalogue with the test-only lists of the named
// transform/testdata folders merged in, leaving out their codes in drop.
func mergedResolver(t *testing.T, drop map[string]bool, extraDirs ...string) transform.Resolver {
	t.Helper()
	set, err := mapping.Load("../../../mapping")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	files, err := filepath.Glob(filepath.Join(testdata, "catalogue", "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no catalogue (%v)", err)
	}
	type list struct {
		Items  []catalogue.Item `json:"items"`
		List   string           `json:"list"`
		Source string           `json:"source"`
	}
	read := func(path string, l *list) {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, l); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range files {
		var l list
		read(path, &l)
		for _, d := range extraDirs {
			extra := filepath.Join("..", "transform", "testdata", d, filepath.Base(path))
			if _, err := os.Stat(extra); err == nil {
				var x list
				read(extra, &x)
				for _, it := range x.Items {
					if !drop[it.Code] {
						l.Items = append(l.Items, it)
					}
				}
			}
		}
		data, _ := json.Marshal(l)
		if err := os.WriteFile(filepath.Join(dir, filepath.Base(path)), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cat, err := catalogue.Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	return transform.Resolver{Mapping: set, Catalogue: cat}
}

func rateSamples(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(testdata, "samples", "rate", "*.xml"))
	if err != nil || len(files) != 3 {
		t.Fatalf("rate samples: %v %v", files, err)
	}
	return files
}

// rateFile writes a variant of the newest BNB sample into dir: edit changes its text.
func rateFile(t *testing.T, dir, name string, edit func(string) string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(testdata, "samples", "rate", "kibkk1.rate.197384125.xml"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(edit(string(raw))), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// dailyRate turns the BNB sample into its base rate DAILY (no base of its own).
func dailyRate(s string) string {
	s = strings.ReplaceAll(s, "<rateCode>BNB</rateCode>", "<rateCode>DAILY</rateCode>")
	s = strings.Replace(s, "<advBaseRateCode>DAILY</advBaseRateCode>", "", 1)
	return strings.Replace(s, "|RATE|197384125|", "|RATE|5|", 1)
}

func rateOptions(t *testing.T, st *store.Store, withDaily bool) Options {
	o := options(t, 2, st)
	o.Rate = transform.RateOptions{Resolver: rateResolver(t, withDaily), HotelID: "KIBKK1"}
	return o
}

func ratePostOptions(t *testing.T, st *store.Store, cloud Cloud, withDaily bool) PostOptions {
	o := postOptions(t, st, cloud)
	o.Rate = transform.RateOptions{Resolver: rateResolver(t, withDaily), HotelID: "KIBKK1"}
	return o
}

func ops(rs []Request) []string {
	var out []string
	for _, r := range rs {
		out = append(out, r.Operation+" "+r.SrcID)
	}
	return out
}

// TestPlanRates: acceptance check of phase 13b. The dry run plans getRatePlan, postRatePlan
// and postRatePlanSchedules of the newest BNB version, after the profiles and before the
// reservations; the two older versions are superseded.
func TestPlanRates(t *testing.T) {
	files := append(rateSamples(t), filepath.Join(testdata, "samples", "profile", "49463.xml"))
	p, err := BuildPlan(context.Background(), files, rateOptions(t, nil, true))
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(ops(p.Requests), ",")
	if got != "postProfile 49463,getRatePlan BNB,postRatePlan BNB,postRatePlanSchedules BNB" {
		t.Errorf("requests %s", got)
	}
	if r := p.Rates; r == nil || r.Planned != 1 || r.Superseded != 2 || r.Invalid+r.Waiting+r.Failed+r.Skipped != 0 {
		t.Errorf("counts %+v", p.Rates)
	}
	for _, r := range p.Requests[1:] {
		if !strings.HasSuffix(r.File, "kibkk1.rate.197384125.xml") {
			t.Errorf("%s from %s, want the newest version", r.Operation, r.File)
		}
	}
	if p.Requests[2].Path != "/rtp/v1/hotels/KIBKK1/ratePlans" || p.Requests[3].Path != "/rtp/v1/hotels/KIBKK1/ratePlans/BNB/schedules" {
		t.Errorf("paths %s %s", p.Requests[2].Path, p.Requests[3].Path)
	}
	superseded := 0
	for _, i := range p.Problems {
		if i.Entity == store.EntityRate && strings.Contains(i.Problem, "older version") {
			superseded++
		}
		if i.Severity == transform.SeverityError {
			t.Errorf("error %+v", i)
		}
	}
	if superseded != 2 {
		t.Errorf("superseded warnings %d: %+v", superseded, p.Problems)
	}
}

// TestPlanRateBase: a rate whose base rate is neither in the cloud nor in the run waits; a
// base in the run is planned first and the rate is based on its code.
func TestPlanRateBase(t *testing.T) {
	ctx := context.Background()
	p, err := BuildPlan(ctx, rateSamples(t), rateOptions(t, nil, false))
	if err != nil {
		t.Fatal(err)
	}
	if p.Rates.Waiting != 1 || len(p.Requests) != 0 || len(p.Waiting) != 1 || strings.Join(p.Waiting[0].Missing, ",") != "rate:DAILY" {
		t.Errorf("counts %+v requests %v waiting %+v", p.Rates, ops(p.Requests), p.Waiting)
	}
	daily := rateFile(t, t.TempDir(), "kibkk1.rate.5.xml", dailyRate)
	p, err = BuildPlan(ctx, append(rateSamples(t), daily), rateOptions(t, nil, false))
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(ops(p.Requests), ",")
	if got != "getRatePlan DAILY,postRatePlan DAILY,postRatePlanSchedules DAILY,getRatePlan BNB,postRatePlan BNB,postRatePlanSchedules BNB" {
		t.Errorf("requests %s", got)
	}
	body := p.Requests[4].Body.(*transform.RatePlanBody)
	if body.RatePlan.RatePlanBasedOnRates[0].AdvancedDynamicBaseRate.BasedOnRatePlan != "DAILY" {
		t.Errorf("based on %+v", body.RatePlan.RatePlanBasedOnRates)
	}
}

func TestPlanRateInactive(t *testing.T) {
	f := rateFile(t, t.TempDir(), "kibkk1.rate.9.xml", func(s string) string {
		return strings.Replace(s, `rateStatus="ACTIVE"`, `rateStatus="INACTIVE"`, 1)
	})
	p, err := BuildPlan(context.Background(), []string{f}, rateOptions(t, nil, true))
	if err != nil {
		t.Fatal(err)
	}
	if p.Rates.Failed != 1 || len(p.Requests) != 0 || len(p.Problems) != 1 || p.Problems[0].Field != rateStatusField {
		t.Errorf("counts %+v problems %+v", p.Rates, p.Problems)
	}
}

func TestRateOrder(t *testing.T) {
	src := func(code, base string) rateSource {
		return rateSource{code: code, rate: &oxi.RateHeader{Code: code, AdvBaseRateCode: base}}
	}
	got := rateOrder([]rateSource{src("C", "B"), src("B", "A"), src("A", ""), src("X", "OUTSIDE"), src("P", "Q"), src("Q", "P")})
	var codes []string
	for _, r := range got {
		codes = append(codes, r.code)
	}
	if strings.Join(codes, ",") != "A,X,B,C,P,Q" {
		t.Errorf("order %v", codes)
	}
}

// TestPostRates: created (plan, then schedules), superseded files share the outcome, and a
// re-run sends nothing.
func TestPostRates(t *testing.T) {
	ctx := context.Background()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	cloud := newFakeCloud()
	opt := ratePostOptions(t, st, cloud, true)
	res, err := Post(ctx, rateSamples(t), opt)
	if err != nil {
		t.Fatal(err)
	}
	if r := res.Rates; r == nil || r.Created != 1 || r.Superseded != 2 || r.Failed+r.Invalid+r.Unfinished+r.Waiting != 0 {
		t.Fatalf("counts %+v problems %+v", res.Rates, res.Problems)
	}
	if len(cloud.rateBodies) != 1 || len(cloud.schedBodies) != 1 || !cloud.ratePlans["BNB"] || !strings.HasPrefix(cloud.schedBodies[0], "BNB ") {
		t.Errorf("plans %d schedules %v cloud %v", len(cloud.rateBodies), len(cloud.schedBodies), cloud.ratePlans)
	}
	for f, o := range res.Files {
		if o != FileSuccess {
			t.Errorf("%s: %s", f, o)
		}
	}
	for _, step := range []string{store.StepCreate, store.StepRateSchedules} {
		if j, ok, _ := st.Get(ctx, store.EntityRate, "BNB", step); !ok || j.Status != store.Done || j.DstID != "BNB" {
			t.Errorf("%s job %+v", step, j)
		}
	}
	gets := cloud.rateGets
	res, err = Post(ctx, rateSamples(t), opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Rates.Skipped != 1 || len(cloud.rateBodies) != 1 || len(cloud.schedBodies) != 1 || cloud.rateGets != gets {
		t.Errorf("re-run: counts %+v plans %d schedules %d gets %d->%d", res.Rates, len(cloud.rateBodies), len(cloud.schedBodies), gets, cloud.rateGets)
	}
}

// TestPostRateMatched: a rate code the cloud has is matched; nothing is sent (decisions.md
// 2026-10-25).
func TestPostRateMatched(t *testing.T) {
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	cloud := newFakeCloud()
	cloud.ratePlans = map[string]bool{"BNB": false}
	res, err := Post(context.Background(), rateSamples(t), ratePostOptions(t, st, cloud, true))
	if err != nil {
		t.Fatal(err)
	}
	if res.Rates.Matched != 1 || len(cloud.rateBodies)+len(cloud.schedBodies) != 0 {
		t.Errorf("counts %+v plans %d schedules %d", res.Rates, len(cloud.rateBodies), len(cloud.schedBodies))
	}
	if _, ok, _ := st.Get(context.Background(), store.EntityRate, "BNB", store.StepRateSchedules); ok {
		t.Error("a schedules job for a matched rate")
	}
}

// TestPostRateLostAnswers: a lost create answer is verified by reading (no second create) and
// the schedules still go; a lost schedules answer is unfinished and verified next run by
// schedulesDefined (no second schedules post).
func TestPostRateLostAnswers(t *testing.T) {
	ctx := context.Background()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	cloud := newFakeCloud()
	cloud.rateErr = func(n int) (error, bool) { return errors.New("timeout"), n == 1 }
	cloud.schedErr = func(n int) (error, bool) { return errors.New("timeout"), n == 1 }
	opt := ratePostOptions(t, st, cloud, true)
	res, err := Post(ctx, rateSamples(t), opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Rates.Unfinished != 1 || len(cloud.rateBodies) != 1 || len(cloud.schedBodies) != 1 {
		t.Fatalf("counts %+v plans %d schedules %d", res.Rates, len(cloud.rateBodies), len(cloud.schedBodies))
	}
	for f, o := range res.Files {
		if o != FilePending {
			t.Errorf("%s: %s, want Pending while the schedules are unfinished", f, o)
		}
	}
	res, err = Post(ctx, rateSamples(t), opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Rates.Skipped != 1 || len(cloud.rateBodies) != 1 || len(cloud.schedBodies) != 1 {
		t.Errorf("re-run: counts %+v plans %d schedules %d", res.Rates, len(cloud.rateBodies), len(cloud.schedBodies))
	}
	if j, _, _ := st.Get(ctx, store.EntityRate, "BNB", store.StepRateSchedules); j.Status != store.Done {
		t.Errorf("schedules job %+v", j)
	}
}

// TestPostRateLostCreateThenSchedules: the create answer is lost and the verify finds the rate
// plan: it is ours (the schedules job was made before the create), so the schedules are sent.
func TestPostRateLostCreateThenSchedules(t *testing.T) {
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	cloud := newFakeCloud()
	cloud.rateErr = func(n int) (error, bool) { return errors.New("timeout"), true }
	res, err := Post(context.Background(), rateSamples(t), ratePostOptions(t, st, cloud, true))
	if err != nil {
		t.Fatal(err)
	}
	if res.Rates.Created != 1 || len(cloud.rateBodies) != 1 || len(cloud.schedBodies) != 1 {
		t.Errorf("counts %+v plans %d schedules %d", res.Rates, len(cloud.rateBodies), len(cloud.schedBodies))
	}
}

// TestPostRateFailures: an inactive rate is Failed without a call (user, 2026-10-25); OPERA
// refusing the create is Failed; a missing base waits.
func TestPostRateFailures(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	inactive := rateFile(t, dir, "kibkk1.rate.9.xml", func(s string) string {
		return strings.Replace(s, `rateStatus="ACTIVE"`, `rateStatus="INACTIVE"`, 1)
	})
	st := openStore(t, filepath.Join(dir, "store.db"))
	cloud := newFakeCloud()
	res, err := Post(ctx, []string{inactive}, ratePostOptions(t, st, cloud, true))
	if err != nil {
		t.Fatal(err)
	}
	j, _, _ := st.Get(ctx, store.EntityRate, "BNB", store.StepCreate)
	if res.Rates.Failed != 1 || res.Files[inactive] != FileFailed || cloud.rateGets+len(cloud.rateBodies) != 0 ||
		j.Status != store.Failed || j.Attempt != 0 || !strings.Contains(j.LastError, "not ACTIVE") {
		t.Errorf("inactive: counts %+v files %v job %+v", res.Rates, res.Files, j)
	}

	st = openStore(t, filepath.Join(t.TempDir(), "store.db"))
	cloud = newFakeCloud()
	cloud.rateErr = func(int) (error, bool) {
		return &ohip.HTTPError{Op: "postRatePlan", Status: 400, Detail: "RTP01234 invalid"}, false
	}
	res, err = Post(ctx, rateSamples(t), ratePostOptions(t, st, cloud, true))
	if err != nil {
		t.Fatal(err)
	}
	if res.Rates.Failed != 1 || len(cloud.schedBodies) != 0 {
		t.Errorf("refused: counts %+v schedules %d", res.Rates, len(cloud.schedBodies))
	}
	for f, o := range res.Files {
		if o != FileFailed && o != FilePending {
			t.Errorf("refused: %s %s", f, o)
		}
	}

	st = openStore(t, filepath.Join(t.TempDir(), "store.db"))
	cloud = newFakeCloud()
	res, err = Post(ctx, rateSamples(t), ratePostOptions(t, st, cloud, false))
	if err != nil {
		t.Fatal(err)
	}
	j, _, _ = st.Get(ctx, store.EntityRate, "BNB", store.StepCreate)
	if res.Rates.Waiting != 1 || cloud.rateGets != 0 || j.Status != store.Waiting || j.WaitingOn != "rate:DAILY" {
		t.Errorf("no base: counts %+v job %+v", res.Rates, j)
	}
}

// TestPostRateBaseInRun: the base rate of the run is posted first, then the rate on it.
func TestPostRateBaseInRun(t *testing.T) {
	dir := t.TempDir()
	daily := rateFile(t, dir, "kibkk1.rate.5.xml", dailyRate)
	st := openStore(t, filepath.Join(dir, "store.db"))
	cloud := newFakeCloud()
	res, err := Post(context.Background(), append(rateSamples(t), daily), ratePostOptions(t, st, cloud, false))
	if err != nil {
		t.Fatal(err)
	}
	if res.Rates.Created != 2 || len(cloud.rateBodies) != 2 || !strings.Contains(cloud.rateBodies[0], `"ratePlanCode":"DAILY"`) ||
		!strings.Contains(cloud.rateBodies[1], `"basedOnRatePlan":"DAILY"`) {
		t.Errorf("counts %+v bodies %d problems %+v", res.Rates, len(cloud.rateBodies), res.Problems)
	}
}

// TestCheckRates: the rate part of validate.
func TestCheckRates(t *testing.T) {
	var files []oxi.RateFile
	for _, path := range rateSamples(t) {
		f, err := oxi.ParseFile(path)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, oxi.RateFile{Path: path, Rate: f.Rate})
	}
	opt := transform.RateOptions{Resolver: rateResolver(t, false), HotelID: "KIBKK1"}
	is := CheckRates(files, opt)
	var older, base, errs int
	for _, i := range is {
		switch {
		case strings.Contains(i.Problem, "older version"):
			older++
		case i.Field == "advBaseRateCode" && i.Severity == transform.SeverityPending:
			base++
		case i.Severity == transform.SeverityError:
			errs++
		}
	}
	if older != 2 || base != 1 || errs != 0 {
		t.Errorf("older %d base %d errors %d: %+v", older, base, errs, is)
	}
	files[2].Rate.Status = "INACTIVE" // the newest version
	is = CheckRates(files, opt)
	found := false
	for _, i := range is {
		found = found || (i.Field == rateStatusField && i.Severity == transform.SeverityError && strings.Contains(i.Problem, "Failed"))
	}
	if !found {
		t.Errorf("inactive not reported: %+v", is)
	}
	// Unmapped codes are errors (no KIBKK1 lists in the shared catalogue).
	cat, err := catalogue.Read(filepath.Join(testdata, "catalogue"))
	if err != nil {
		t.Fatal(err)
	}
	opt.Resolver.Catalogue = cat
	files[2].Rate.Status = "ACTIVE"
	fields := map[string]bool{}
	for _, i := range CheckRates(files, opt) {
		if i.Severity == transform.SeverityError {
			fields[i.Field] = true
		}
	}
	for _, f := range []string{"marketCode", "packages", "roomTypeList", "RateDetails/RateDetail[1]/packages"} {
		if !fields[f] {
			t.Errorf("no error on %s (%v)", f, fields)
		}
	}
}

// TestPostRateScheduleReadBack (phase 40e, user 2026-11-26): after a create the schedules are
// read back, prices included. A price OPERA accepted and did not keep fails the schedules step
// with what is missing; the next run sends nothing again and fails it again while OPERA still
// lacks it. With every price kept, the rate is created.
func TestPostRateScheduleReadBack(t *testing.T) {
	ctx := context.Background()
	withPrices := func(s string) string {
		return strings.ReplaceAll(s, "<freeChildren>", "<rate1>100</rate1><rate2>120</rate2><child>25</child><freeChildren>")
	}
	for _, tc := range []struct {
		name, drop string
		created    bool
	}{
		{"all kept", "", true},
		{"price dropped", "twoPersonRate", false},
	} {
		dir := t.TempDir()
		files := []string{rateFile(t, dir, "kibkk1.rate.197384125.xml", withPrices)}
		st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
		cloud := newFakeCloud()
		cloud.rateUpd.dropPrice = tc.drop
		opt := ratePostOptions(t, st, cloud, true)
		opt.Rate.ChildBuckets = [][]int{{0, 6}, {7, 12}}
		res, err := Post(ctx, files, opt)
		if err != nil {
			t.Fatal(err)
		}
		if len(cloud.schedBodies) != 1 || !strings.Contains(cloud.schedBodies[0], `"onePersonRate":100`) ||
			!strings.Contains(cloud.schedBodies[0], `"rateByAgeBuckets":[{"maximumAge":6,"minimumAge":0,"rateAmount":25}`) {
			t.Fatalf("%s: schedules sent %v", tc.name, cloud.schedBodies)
		}
		j, _, _ := st.Get(ctx, store.EntityRate, "BNB", store.StepRateSchedules)
		if tc.created {
			if res.Rates.Created != 1 || j.Status != store.Done || res.Files[files[0]] != FileSuccess {
				t.Errorf("%s: counts %+v job %+v problems %+v", tc.name, res.Rates, j, res.Problems)
			}
			continue
		}
		if res.Rates.Failed != 1 || j.Status != store.Failed || !strings.Contains(j.LastError, "twoPersonRate none, sent 120") || res.Files[files[0]] != FileFailed {
			t.Errorf("%s: counts %+v job %+v problems %+v", tc.name, res.Rates, j, res.Problems)
		}
		// The next run finds the schedules defined, sends nothing and checks again.
		res, err = Post(ctx, files, opt)
		if err != nil {
			t.Fatal(err)
		}
		j, _, _ = st.Get(ctx, store.EntityRate, "BNB", store.StepRateSchedules)
		if len(cloud.schedBodies) != 1 || res.Rates.Failed != 1 || j.Status != store.Failed {
			t.Errorf("%s re-run: schedules %d counts %+v job %+v", tc.name, len(cloud.schedBodies), res.Rates, j)
		}
	}
}

// manyDetails gives the newest BNB sample n details, one per week from 2026-01-05, so its
// schedules body is far above OPERA's 102,400 bytes (VPIRH BAR-AI: 12,814 schedules).
func manyDetails(n int) func(string) string {
	return func(s string) string {
		i := strings.Index(s, "<RateDetail>")
		j := strings.Index(s, "</RateDetail>") + len("</RateDetail>")
		one := s[i:j]
		start := strings.Index(one, "<startDate>")
		end := strings.Index(one, "</endDate>") + len("</endDate>")
		var b strings.Builder
		day := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
		for k := 0; k < n; k++ {
			d0, d1 := day.AddDate(0, 0, 7*k), day.AddDate(0, 0, 7*k+6)
			b.WriteString(one[:start] + "<startDate>" + d0.Format("2006-01-02") + "</startDate><endDate>" + d1.Format("2006-01-02") + "</endDate>" + one[end:])
		}
		return s[:i] + b.String() + s[j:]
	}
}

// TestPostRateScheduleBatches (phase 40k, user 2026-11-26): the schedules go in batches under
// 102,400 bytes, one call after another; a batch still answered 413 is split in two; a post that
// stops between batches sends only the schedules OPERA does not hold on the next run, so none
// is created twice; the read-back checks them all.
func TestPostRateScheduleBatches(t *testing.T) {
	ctx := context.Background()
	const n = 600
	files := []string{rateFile(t, t.TempDir(), "kibkk1.rate.197384125.xml", manyDetails(n))}
	stored := func(c *fakeCloud) int { return len(c.rateUpd.scheds["BNB"]) }

	// All in one run, OPERA's real limit and a smaller one that forces a split.
	for _, limit := range []int{102_400, 60_000} {
		st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
		cloud := newFakeCloud()
		cloud.schedMax = limit
		opt := ratePostOptions(t, st, cloud, true)
		res, err := Post(ctx, files, opt)
		if err != nil {
			t.Fatal(err)
		}
		if res.Rates.Created != 1 || stored(cloud) != n || len(cloud.schedBodies) < 3 {
			t.Fatalf("limit %d: counts %+v, %d schedules stored in %d calls, problems %+v", limit, res.Rates, stored(cloud), len(cloud.schedBodies), res.Problems)
		}
		for _, b := range cloud.schedBodies {
			if len(b) > 102_400 {
				t.Errorf("limit %d: a call of %d bytes", limit, len(b))
			}
		}
	}

	// The second batch has no answer: the run stops there; the next sends only what is missing.
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	cloud := newFakeCloud()
	cloud.schedMax = 102_400
	cloud.schedErr = func(k int) (error, bool) {
		if k == 2 {
			return &ohip.HTTPError{Op: "postRatePlanSchedules", Status: 502}, false
		}
		return nil, false
	}
	opt := ratePostOptions(t, st, cloud, true)
	res, err := Post(ctx, files, opt)
	if err != nil {
		t.Fatal(err)
	}
	first := stored(cloud)
	if res.Rates.Unfinished != 1 || first == 0 || first >= n {
		t.Fatalf("stopped run: counts %+v, %d stored", res.Rates, first)
	}
	cloud.schedErr = nil
	res, err = Post(ctx, files, opt)
	if err != nil {
		t.Fatal(err)
	}
	if stored(cloud) != n || res.Rates.Failed+res.Rates.Unfinished != 0 {
		t.Errorf("next run: %d stored (want %d, none twice), counts %+v, problems %+v", stored(cloud), n, res.Rates, res.Problems)
	}
	if j, _, _ := st.Get(ctx, store.EntityRate, "BNB", store.StepRateSchedules); j.Status != store.Done {
		t.Errorf("schedules job %+v", j)
	}
}
