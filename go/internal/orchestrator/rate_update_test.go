package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// rateUpdateFake keeps rate plans as OPERA does: the header last sent and the schedules, each
// with its ratePlanScheduleId. Its helpers run with fakeCloud.mu held.
type rateUpdateFake struct {
	plans     map[string]transform.RatePlan
	scheds    map[string][]ohip.RatePlanScheduleRead
	nextID    int
	putPlans  []string // every putRatePlan body
	putScheds []string // every putRatePlanSchedules body
	reads     int
	putErr    func(n int) (err error, lost bool) // on putRatePlanSchedules
	keepOld   bool                               // accept putRatePlanSchedules but store nothing
	dropPrice string                             // a rateAmounts field OPERA accepts and does not keep (40e)
}

func (r *rateUpdateFake) setPlan(p transform.RatePlan) {
	if r.plans == nil {
		r.plans = map[string]transform.RatePlan{}
	}
	r.plans[p.RatePlanCode] = p
}

func weekdays(s transform.RateSchedule) map[string]bool {
	return map[string]bool{"monday": s.Monday, "tuesday": s.Tuesday, "wednesday": s.Wednesday, "thursday": s.Thursday,
		"friday": s.Friday, "saturday": s.Saturday, "sunday": s.Sunday}
}

// readOf is a schedule as getRatePlanSchedules returns it: the sub-objects as OPERA sends them.
func readOf(id string, s transform.RateSchedule) ohip.RatePlanScheduleRead {
	r := ohip.RatePlanScheduleRead{ID: id, Start: s.Start, End: s.End, RoomTypeList: s.RoomTypeList,
		AdvancedDailyBaseRatePlanCode: s.AdvancedDailyBaseRatePlanCode, Weekdays: weekdays(s)}
	if s.AdvancedBaseRateOffset != nil {
		r.AdvancedBaseRateOffset, _ = json.Marshal(map[string]any{"offset": s.AdvancedBaseRateOffset.Offset, "flatOrPercentage": s.AdvancedBaseRateOffset.FlatOrPercentage})
	}
	if p := s.RateSchedulePackages; p != nil {
		var pk []map[string]any
		for _, c := range p.Packages {
			pk = append(pk, map[string]any{"code": c.Code, "description": c.Code + " package"})
		}
		gr := []map[string]any{}
		for _, g := range p.PackageGroups {
			gr = append(gr, map[string]any{"code": g.Code})
		}
		r.RateSchedulePackages, _ = json.Marshal(map[string]any{"packages": pk, "packageGroups": gr})
	}
	return r
}

func (r *rateUpdateFake) addSchedules(code string, body []byte) error {
	var b transform.RateSchedulesBody
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	if r.scheds == nil {
		r.scheds = map[string][]ohip.RatePlanScheduleRead{}
	}
	for _, s := range b.RatePlanScheduleList {
		r.nextID++
		read := readOf(strconv.Itoa(199800+r.nextID), s)
		if s.RateAmounts != nil {
			// OPERA returns the prices it keeps; dropPrice is one it accepted and dropped, as
			// HRSSG-UAT did with extraChildRate (phase 40b).
			var a map[string]any
			raw, _ := json.Marshal(s.RateAmounts)
			_ = json.Unmarshal(raw, &a)
			delete(a, r.dropPrice)
			read.RateAmounts, _ = json.Marshal(a)
		}
		r.scheds[code] = append(r.scheds[code], read)
	}
	return nil
}

func (f *fakeCloud) UpdateRatePlan(_ context.Context, code string, body []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rateUpd.putPlans = append(f.rateUpd.putPlans, code+" "+string(body))
	var b transform.RatePlanBody
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	f.rateUpd.setPlan(b.RatePlan)
	return nil
}

func (f *fakeCloud) UpdateRatePlanSchedules(_ context.Context, code string, body []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := &f.rateUpd
	r.putScheds = append(r.putScheds, code+" "+string(body))
	var err error
	lost := false
	if r.putErr != nil {
		err, lost = r.putErr(len(r.putScheds))
	}
	if err != nil && !lost {
		return err
	}
	var b transform.PutRateSchedulesBody
	if e := json.Unmarshal(body, &b); e != nil {
		return e
	}
	if r.keepOld {
		return err
	}
	for _, c := range b.RatePlanScheduleList {
		found := false
		for i, s := range r.scheds[code] {
			if s.ID == c.RatePlanScheduleID.ID {
				// OPERA stores the schedule as sent: no packages (UAT drops them anyway).
				r.scheds[code][i], found = readOf(s.ID, c.RatePlanScheduleDetail), true
			}
		}
		if !found {
			return &ohip.HTTPError{Op: "putRatePlanSchedules", Status: 400, Detail: "unknown schedule " + c.RatePlanScheduleID.ID}
		}
	}
	return err
}

func (f *fakeCloud) ReadRatePlan(_ context.Context, code string) (*ohip.RatePlanDetails, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rateUpd.reads++
	p, ok := f.rateUpd.plans[code]
	if !ok {
		return nil, nil
	}
	d := &ohip.RatePlanDetails{Code: code, BaseType: p.PrimaryDetails.BaseType, StartSell: p.PrimaryDetails.StartSellDate,
		EndSell: p.PrimaryDetails.EndSellDate, Schedules: append([]ohip.RatePlanScheduleRead{}, f.rateUpd.scheds[code]...)}
	if t := p.TransactionDetails; t != nil {
		d.CurrencyCode, d.ExchangePosting = t.CurrencyCode, t.ExchangePosting
	}
	return d, nil
}

// changedBNB: the offset of the BNB detail becomes 150, Sundays are no longer sold, and a
// second season 2027 is added.
func changedBNB(s string) string {
	s = strings.Replace(s, "<advBaseAmount>0</advBaseAmount>", "<advBaseAmount>150</advBaseAmount>", 1)
	s = strings.Replace(s, "<sunday>1</sunday>", "<sunday>0</sunday>", 1)
	i := strings.Index(s, "<RateDetail>")
	j := strings.Index(s, "</RateDetail>") + len("</RateDetail>")
	second := strings.NewReplacer("<startDate>2022-11-01</startDate>", "<startDate>2027-01-01</startDate>",
		"<endDate>2026-12-31</endDate>", "<endDate>2027-12-31</endDate>").Replace(s[i:j])
	return s[:j] + second + s[j:]
}

// rateUpdateRun posts the BNB sample, then returns the options (updates on) and the path of a
// changed export.
func rateUpdateRun(t *testing.T) (context.Context, *store.Store, *fakeCloud, PostOptions, string) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	st := openStore(t, filepath.Join(dir, "store.db"))
	cloud := newFakeCloud()
	opt := ratePostOptions(t, st, cloud, true)
	v1 := rateFile(t, t.TempDir(), "bnb.xml", func(s string) string { return s })
	res, err := Post(ctx, []string{v1}, opt)
	if err != nil || res.Rates.Created != 1 {
		t.Fatalf("create: %v %+v %+v", err, res.Rates, res.Problems)
	}
	opt.UpdateChanged = true
	return ctx, st, cloud, opt, rateFile(t, t.TempDir(), "bnb.xml", changedBNB)
}

// TestPostRateVersionSeeded: the create records the rate as the version in the cloud, so the
// same export posted again with updates on sends nothing.
func TestPostRateVersionSeeded(t *testing.T) {
	ctx, st, cloud, opt, _ := rateUpdateRun(t)
	if u, ok, _ := st.Get(ctx, store.EntityRate, "BNB", store.StepUpdate); !ok || u.Status != store.Done || u.FileHash == "" {
		t.Fatalf("version job %+v", u)
	}
	// Same content, other OXI label: file hash differs, version does not.
	same := rateFile(t, t.TempDir(), "bnb.xml", func(s string) string { return strings.Replace(s, "|RATE|197384125|", "|RATE|197384999|", 1) })
	res, err := Post(ctx, []string{same}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Rates.Skipped != 1 || res.Rates.Updated != 0 || len(cloud.rateUpd.putPlans)+len(cloud.rateUpd.putScheds) != 0 {
		t.Errorf("counts %+v puts %v %v", res.Rates, cloud.rateUpd.putPlans, cloud.rateUpd.putScheds)
	}
}

// TestPostRateUpdated: acceptance check of phase 19d. The header is sent whole, the changed
// detail goes to its cloud schedule by id (offset and weekday changed), the new season is
// added, the read-back matches, and a re-post sends nothing.
func TestPostRateUpdated(t *testing.T) {
	ctx, _, cloud, opt, v2 := rateUpdateRun(t)
	firstID := cloud.rateUpd.scheds["BNB"][0].ID
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Rates.Updated != 1 || res.Rates.Failed+res.Rates.Unfinished != 0 {
		t.Fatalf("counts %+v problems %+v", res.Rates, res.Problems)
	}
	u := cloud.rateUpd
	if len(u.putPlans) != 1 || len(u.putScheds) != 1 || len(cloud.schedBodies) != 2 {
		t.Fatalf("putRatePlan %d putRatePlanSchedules %d postRatePlanSchedules %d", len(u.putPlans), len(u.putScheds), len(cloud.schedBodies))
	}
	var put transform.PutRateSchedulesBody
	if err := json.Unmarshal([]byte(strings.TrimPrefix(u.putScheds[0], "BNB ")), &put); err != nil {
		t.Fatal(err)
	}
	if len(put.RatePlanScheduleList) != 1 {
		t.Fatalf("put %+v", put)
	}
	c := put.RatePlanScheduleList[0]
	if c.RatePlanScheduleID != (transform.RateScheduleID{ID: firstID, Type: "RateSetId"}) || c.RatePlanScheduleDetail.Sunday ||
		c.RatePlanScheduleDetail.AdvancedBaseRateOffset == nil || *c.RatePlanScheduleDetail.AdvancedBaseRateOffset.Offset != 150 {
		t.Errorf("changed schedule %+v", c)
	}
	if !strings.Contains(cloud.schedBodies[1], `"start":"2027-01-01"`) {
		t.Errorf("added season %s", cloud.schedBodies[1])
	}
	if n := len(u.scheds["BNB"]); n != 2 {
		t.Errorf("schedules in the cloud %d", n)
	}
	res, err = Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Rates.Skipped != 1 || len(cloud.rateUpd.putPlans) != 1 || len(cloud.schedBodies) != 2 {
		t.Errorf("re-post: counts %+v puts %d posts %d", res.Rates, len(cloud.rateUpd.putPlans), len(cloud.schedBodies))
	}
}

// TestPostRateUpdateOff: with updates off the changed export is set aside, nothing sent.
func TestPostRateUpdateOff(t *testing.T) {
	ctx, _, cloud, opt, v2 := rateUpdateRun(t)
	opt.UpdateChanged = false
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	// The changed file is set aside before the rates run (UpdateYN No, phase 19a).
	if len(cloud.rateUpd.putPlans)+len(cloud.rateUpd.putScheds) != 0 || (res.Rates != nil && res.Rates.Updated != 0) {
		t.Errorf("counts %+v puts %v", res.Rates, cloud.rateUpd.putPlans)
	}
}

// TestPostRateUpdateLostAnswer: the new season arrives but the answer of its
// postRatePlanSchedules is lost; the next run reads the cloud again, pairs that season by its
// dates (putRatePlanSchedules) and adds nothing twice.
func TestPostRateUpdateLostAnswer(t *testing.T) {
	ctx, st, cloud, opt, v2 := rateUpdateRun(t)
	cloud.schedErr = func(n int) (error, bool) {
		if n == 2 { // n 1 was the create
			return errors.New("timeout"), true
		}
		return nil, false
	}
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Rates.Unfinished != 1 {
		t.Fatalf("first run %+v %+v", res.Rates, res.Problems)
	}
	if j, _, _ := st.Get(ctx, store.EntityRate, "BNB", store.StepUpdate); j.Status != store.Inflight {
		t.Errorf("update job %+v", j)
	}
	posts := len(cloud.schedBodies)
	res, err = Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Rates.Updated != 1 || len(cloud.schedBodies) != posts || len(cloud.rateUpd.scheds["BNB"]) != 2 {
		t.Errorf("second run %+v posts %d->%d schedules %d", res.Rates, posts, len(cloud.schedBodies), len(cloud.rateUpd.scheds["BNB"]))
	}
}

// TestPostRateUpdateReadBackFails: OPERA accepts the schedules PUT but keeps the old values:
// the update fails (definite), and the next post tries it again.
func TestPostRateUpdateReadBackFails(t *testing.T) {
	ctx, st, cloud, opt, v2 := rateUpdateRun(t)
	cloud.rateUpd.keepOld = true
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Rates.Failed != 1 {
		t.Fatalf("counts %+v", res.Rates)
	}
	j, _, _ := st.Get(ctx, store.EntityRate, "BNB", store.StepUpdate)
	if j.Status != store.Failed || !strings.Contains(j.LastError, "read-back differs") || !strings.Contains(j.LastError, "sunday") {
		t.Errorf("update job %+v", j)
	}
	cloud.rateUpd.keepOld = false
	if res, _ = Post(ctx, []string{v2}, opt); res.Rates.Updated != 1 {
		t.Errorf("retry %+v %+v", res.Rates, res.Problems)
	}
}

// TestPostRateUpdateRefused: a definite refusal of the schedules PUT fails the update.
func TestPostRateUpdateRefused(t *testing.T) {
	ctx, st, cloud, opt, v2 := rateUpdateRun(t)
	cloud.rateUpd.putErr = func(int) (error, bool) {
		return &ohip.HTTPError{Op: "putRatePlanSchedules", Status: 400, Detail: "overlapping schedule"}, false
	}
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	j, _, _ := st.Get(ctx, store.EntityRate, "BNB", store.StepUpdate)
	if res.Rates.Failed != 1 || j.Status != store.Failed || !strings.Contains(j.LastError, "putRatePlanSchedules") || res.Files[v2] != FilePending { // phase 39b
		t.Errorf("counts %+v job %+v file %s", res.Rates, j, res.Files[v2])
	}
}

// TestPlanRateUpdate: the dry run plans putRatePlan and putRatePlanSchedules for a changed
// rate, and nothing for the version already in the cloud.
func TestPlanRateUpdate(t *testing.T) {
	ctx, st, _, _, v2 := rateUpdateRun(t)
	o := rateOptions(t, st, true)
	o.UpdateChanged = true
	p, err := BuildPlan(ctx, []string{v2}, o)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(ops(p.Requests), ","); got != "putRatePlan BNB,putRatePlanSchedules BNB" {
		t.Errorf("requests %s", got)
	}
	if p.Rates.Updates != 1 || p.Requests[0].Path != "/rtp/v1/hotels/KIBKK1/ratePlans/BNB" {
		t.Errorf("counts %+v path %s", p.Rates, p.Requests[0].Path)
	}
}

// TestPostRateUpdateLeavesPackages: the schedule PUT carries no packages; the update is done
// although V5 has packages, and the next changed export warns that the cloud schedule has none.
func TestPostRateUpdateLeavesPackages(t *testing.T) {
	ctx, _, cloud, opt, v2 := rateUpdateRun(t)
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	if res.Rates.Updated != 1 || strings.Contains(cloud.rateUpd.putScheds[0], "rateSchedulePackages") {
		t.Fatalf("counts %+v problems %+v body %s", res.Rates, res.Problems, cloud.rateUpd.putScheds)
	}
	v3 := rateFile(t, t.TempDir(), "bnb.xml", func(s string) string {
		return strings.Replace(changedBNB(s), "<advBaseAmount>150</advBaseAmount>", "<advBaseAmount>200</advBaseAmount>", 1)
	})
	res, err = Post(ctx, []string{v3}, opt)
	if err != nil {
		t.Fatal(err)
	}
	warned := false
	for _, p := range res.Problems {
		warned = warned || strings.Contains(p.Problem, "packages in OPERA Cloud none")
	}
	if res.Rates.Updated != 1 || !warned {
		t.Errorf("second update %+v problems %+v", res.Rates, res.Problems)
	}
}

// TestPostRateResentWhenCloudDiffers: a version recorded as sent whose schedule no longer
// holds it in OPERA Cloud is sent again (warning), and once it matches nothing more is sent.
func TestPostRateResentWhenCloudDiffers(t *testing.T) {
	ctx, _, cloud, opt, v2 := rateUpdateRun(t)
	if res, _ := Post(ctx, []string{v2}, opt); res.Rates.Updated != 1 {
		t.Fatalf("first update %+v", res.Rates)
	}
	// Someone sets the offset back in OPERA Cloud.
	cloud.mu.Lock()
	cloud.rateUpd.scheds["BNB"][0].AdvancedBaseRateOffset = json.RawMessage(`{"offset":0,"flatOrPercentage":"F"}`)
	cloud.mu.Unlock()
	res, err := Post(ctx, []string{v2}, opt)
	if err != nil {
		t.Fatal(err)
	}
	warned := false
	for _, p := range res.Problems {
		warned = warned || strings.Contains(p.Problem, "OPERA Cloud differs") && strings.Contains(p.Problem, "offset 0, sent 150")
	}
	if res.Rates.Updated != 1 || len(cloud.rateUpd.putScheds) != 2 || !warned {
		t.Fatalf("resend %+v puts %d problems %+v", res.Rates, len(cloud.rateUpd.putScheds), res.Problems)
	}
	if res, _ = Post(ctx, []string{v2}, opt); res.Rates.Skipped != 1 || len(cloud.rateUpd.putScheds) != 2 {
		t.Errorf("third run %+v puts %d", res.Rates, len(cloud.rateUpd.putScheds))
	}
}

// TestCloudAmounts (phase 40a): the read-back takes OPERA Cloud's rateAmounts as numbers or
// strings (Oracle's samples send strings), age buckets by their ages.
func TestCloudAmounts(t *testing.T) {
	got := cloudAmounts(json.RawMessage(`{"onePersonRate":3125.6,"twoPersonRate":"3213.2","extraChildRate":214.1,` +
		`"rateByAgeBuckets":[{"minimumAge":"2","maximumAge":12,"rateAmount":"167"},{"minimumAge":0,"maximumAge":1}],"overrideFloorAmount":true}`))
	want := map[string]float64{"onePersonRate": 3125.6, "twoPersonRate": 3213.2, "extraChildRate": 214.1, "bucket 2-12": 167}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
	if cloudAmounts(nil) != nil || cloudAmounts(json.RawMessage(`[1]`)) != nil {
		t.Errorf("unreadable amounts should be nil")
	}
}

// TestRoomTransactionDiff (phase 40c): the read-back names a room type whose transaction code
// OPERA does not hold as sent, or holds none for.
func TestRoomTransactionDiff(t *testing.T) {
	sent := []transform.RateRoomTransactionCode{{RoomType: "OS", TransactionCode: "1106001"}, {RoomType: "WV", TransactionCode: "1103001"}}
	got := []json.RawMessage{json.RawMessage(`{"roomType":"OS","transactionCode":"1106001"}`), json.RawMessage(`{"roomType":"PM","transactionCode":"1101001"}`)}
	d := roomTransactionDiff(sent, got)
	if len(d) != 1 || d[0] != "room type WV transaction code none, sent 1103001" {
		t.Errorf("diff %v", d)
	}
	got = append(got, json.RawMessage(`{"roomType":"wv","transactionCode":"1103001"}`))
	if d := roomTransactionDiff(sent, got); len(d) != 0 {
		t.Errorf("all held: %v", d)
	}
}
