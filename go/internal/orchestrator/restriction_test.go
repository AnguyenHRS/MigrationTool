package orchestrator

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// ravrClosed holds the synthetic closings of phase 14a (see its README.md): with business
// date 2027-01-01 they give four hotel restrictions and one on block GRP1.
const ravrClosed = "../transform/testdata/ravr_closed"

func restrictionOpts(t *testing.T, st *store.Store) Options {
	t.Helper()
	o := options(t, 2, st)
	o.Restriction = transform.RestrictionOptions{Resolver: o.Block.Resolver, HotelID: "EH", BusinessDate: "2027-01-01"}
	return o
}

func ravrFiles(t *testing.T, dir string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.xml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no RAVR files in %s (%v)", dir, err)
	}
	return files
}

// doneJob records a job as posted with this cloud ID.
func doneJob(t *testing.T, st *store.Store, entity, srcID, cloudID string) {
	t.Helper()
	ctx := context.Background()
	j, err := st.Enqueue(ctx, entity, srcID, store.StepCreate, "x.xml", "h")
	if err == nil {
		j, err = st.Begin(ctx, j)
	}
	if err == nil {
		_, err = st.Done(ctx, j, cloudID)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// TestPlanRestrictions: acceptance check of phase 14b. The hotel closings are planned as a
// duplicate check and a create each; the block restriction waits for its block.
func TestPlanRestrictions(t *testing.T) {
	p, err := BuildPlan(context.Background(), ravrFiles(t, ravrClosed), restrictionOpts(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"getRestrictionsByDateRange hotel|*|Closed|2027-01-01..2027-01-01", "postRestriction hotel|*|Closed|2027-01-01..2027-01-01",
		"getRestrictionsByDateRange hotel|*|ClosedForArrival|2027-03-02..2027-03-02", "postRestriction hotel|*|ClosedForArrival|2027-03-02..2027-03-02",
		"getRestrictionsByDateRange hotel|AAC|Closed|2027-03-01..2027-03-01", "postRestriction hotel|AAC|Closed|2027-03-01..2027-03-01",
		"getRestrictionsByDateRange hotel|AAC|Closed|2027-03-03..2027-03-03", "postRestriction hotel|AAC|Closed|2027-03-03..2027-03-03",
	}
	if got := ops(p.Requests); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("requests\n%s", strings.Join(got, "\n"))
	}
	if r := p.Restrictions; r == nil || *r != (RestrictionCounts{Files: 6, NoEffect: 2, Planned: 4, Waiting: 1}) {
		t.Errorf("counts %+v", p.Restrictions)
	}
	if len(p.Waiting) != 1 || p.Waiting[0].SrcID != "block:GRP1|Closed|2027-03-10..2027-03-11" || p.Waiting[0].Missing[0] != "block:GRP1" ||
		!strings.HasSuffix(p.Waiting[0].File, "eh.ravr.903.xml") {
		t.Errorf("waiting %+v", p.Waiting)
	}
	get, post := p.Requests[4], p.Requests[5]
	if get.Path != "/par/v1/hotels/EH/restrictions?end=2027-03-01&ratePlanCode=AAC&restrictionSearchCriteriaStartDate=2027-03-01" ||
		post.Path != "/par/v1/hotels/EH/restrictions" || post.Method != "POST" || !strings.HasSuffix(post.File, "eh.ravr.900.xml") {
		t.Errorf("AAC requests %+v %+v", get, post)
	}
	if b, ok := post.Body.(transform.RestrictionBody); !ok || b.Restriction.RatePlanCodes[0] != "AAC" {
		t.Errorf("body %+v", post.Body)
	}
	for _, i := range p.Problems {
		if i.Severity == transform.SeverityError {
			t.Errorf("error %+v", i)
		}
	}
}

// TestPlanRestrictionBlockAndRerun: a block in the job store gets its restriction with the
// cloud block ID; once every closing is done, a re-run plans nothing.
func TestPlanRestrictionBlockAndRerun(t *testing.T) {
	ctx := context.Background()
	st := openStore(t, filepath.Join(t.TempDir(), "jobs.db"))
	doneJob(t, st, store.EntityBlock, "GRP1", "4711")
	files := ravrFiles(t, ravrClosed)
	p, err := BuildPlan(ctx, files, restrictionOpts(t, st))
	if err != nil {
		t.Fatal(err)
	}
	if r := p.Restrictions; r.Planned != 5 || r.Waiting != 0 || len(p.Requests) != 10 {
		t.Fatalf("counts %+v, %d requests", r, len(p.Requests))
	}
	get, post := p.Requests[8], p.Requests[9]
	if get.Operation != "getBlockRestrictions" || get.Path != "/blk/v1/blocks/4711/restrictions?endDate=2027-03-11&hotelId=EH&startDate=2027-03-10" ||
		post.Operation != "postBlockRestriction" || post.Path != "/blk/v1/blocks/4711/restrictions" {
		t.Errorf("block requests %+v %+v", get, post)
	}
	if b, ok := post.Body.(transform.BlockRestrictionBody); !ok || b.CreateBlockRestriction.BlockID.ID != "4711" {
		t.Errorf("body %+v", post.Body)
	}

	for _, r := range p.Requests {
		if r.Method == "POST" {
			doneJob(t, st, store.EntityRestriction, r.SrcID, r.SrcID)
		}
	}
	again, err := BuildPlan(ctx, files, restrictionOpts(t, st))
	if err != nil {
		t.Fatal(err)
	}
	if r := again.Restrictions; len(again.Requests) != 0 || r.Skipped != 5 || r.Planned != 0 {
		t.Errorf("re-run: counts %+v, requests %v", r, ops(again.Requests))
	}
}

// TestPlanRestrictionError: one unmapped code anywhere plans no restriction at all, and the
// problem names its file and label.
func TestPlanRestrictionError(t *testing.T) {
	dir := t.TempDir()
	for _, f := range ravrFiles(t, ravrClosed) {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Base(f) == "eh.ravr.902.xml" {
			data = []byte(strings.Replace(string(data), "<currentRestrictionCode>OPEN<", "<currentRestrictionCode>XYZ<", 1))
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.Base(f)), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	p, err := BuildPlan(context.Background(), ravrFiles(t, dir), restrictionOpts(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	if r := p.Restrictions; len(p.Requests) != 0 || r.Planned != 0 || r.Invalid == 0 {
		t.Errorf("counts %+v, requests %v", r, ops(p.Requests))
	}
	found := false
	for _, i := range p.Problems {
		if i.Severity == transform.SeverityError && i.Entity == store.EntityRestriction && i.Code == "XYZ" &&
			strings.HasSuffix(i.File, "eh.ravr.902.xml") && i.SrcID == "902" && i.Field == "currentRestrictionCode" {
			found = true
		}
	}
	if !found {
		t.Errorf("problems %+v", p.Problems)
	}
}

// TestPlanRestrictionRateFile: an unknown rate code is reported against the file it came from.
func TestPlanRestrictionRateFile(t *testing.T) {
	dir := t.TempDir()
	data, err := os.ReadFile(filepath.Join(ravrClosed, "eh.ravr.900.xml"))
	if err != nil {
		t.Fatal(err)
	}
	data = []byte(strings.Replace(string(data), "<rateCode>AAC<", "<rateCode>NOSUCHRATE<", 1))
	if err := os.WriteFile(filepath.Join(dir, "eh.ravr.900.xml"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := BuildPlan(context.Background(), ravrFiles(t, dir), restrictionOpts(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, i := range p.Problems {
		if i.Code == "NOSUCHRATE" && i.Field == "rateCode" && strings.HasSuffix(i.File, "eh.ravr.900.xml") && i.SrcID == "900" {
			found = true
		}
	}
	if !found {
		t.Errorf("problems %+v", p.Problems)
	}
}

// TestPlanRestrictionSamples: the EH samples hold no closing, so nothing is planned and every
// file has no effect.
func TestPlanRestrictionSamples(t *testing.T) {
	p, err := BuildPlan(context.Background(), ravrFiles(t, filepath.Join(testdata, "samples", "restriction")), restrictionOpts(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	if r := p.Restrictions; len(p.Requests) != 0 || *r != (RestrictionCounts{Files: 73, NoEffect: 73}) {
		t.Errorf("counts %+v, requests %v", r, ops(p.Requests))
	}
}

// TestPlanRestrictionOrder: restrictions come after the profiles and rates of the run.
func TestPlanRestrictionOrder(t *testing.T) {
	files := append(rateSamples(t), filepath.Join(testdata, "samples", "profile", "49463.xml"))
	files = append(files, ravrFiles(t, ravrClosed)...)
	o := rateOptions(t, nil, true)
	o.Restriction = restrictionOpts(t, nil).Restriction
	p, err := BuildPlan(context.Background(), files, o)
	if err != nil {
		t.Fatal(err)
	}
	var entities []string
	for _, r := range p.Requests {
		if n := len(entities); n == 0 || entities[n-1] != r.Entity {
			entities = append(entities, r.Entity)
		}
	}
	if got := strings.Join(entities, ","); got != "profile,rate,restriction" {
		t.Errorf("order %s", got)
	}
}

// TestCheckRestrictions: validate reports a block restriction whose block is not in the files,
// and not when the block file is part of the run.
func TestCheckRestrictions(t *testing.T) {
	files := collectRestrictions(context.Background(), ravrFiles(t, ravrClosed))
	opt := restrictionOpts(t, nil).Restriction
	waits := func(is []Issue) int {
		n := 0
		for _, i := range is {
			if i.Problem == RestrictionBlockWaits && i.Code == "GRP1" && strings.HasSuffix(i.File, "eh.ravr.903.xml") {
				n++
			}
		}
		return n
	}
	if n := waits(CheckRestrictions(files, opt, nil)); n != 1 {
		t.Errorf("%d block warnings without the block", n)
	}
	if n := waits(CheckRestrictions(files, opt, map[string]bool{"GRP1": true})); n != 0 {
		t.Errorf("%d block warnings with the block in the run", n)
	}
	if got := RestrictionBlocks(files, opt); len(got) != 1 || got["GRP1"][1] != "block:GRP1|Closed|2027-03-10..2027-03-11" {
		t.Errorf("blocks %v", got)
	}
}
