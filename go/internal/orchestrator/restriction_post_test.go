package orchestrator

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// restrictionFake is the restriction part of fakeCloud: what OPERA Cloud holds and the calls.
type restrictionFake struct {
	hotel   []ohip.RestrictionHit
	block   map[string][]ohip.RestrictionHit // cloud block ID -> its restrictions
	gets    int
	posts   int
	paths   []string // "hotel" or the block ID, per post
	postErr func(n int) (err error, lost bool)
	// late: a post refused without "lost" is still stored, but only when stored() runs (OPERA
	// storing it after the run; phase 32k).
	late bool
	held []func()
}

var allDays = [7]bool{true, true, true, true, true, true, true}

func overlaps(h ohip.RestrictionHit, start, end string) bool { return h.Start <= end && h.End >= start }

func (f *fakeCloud) GetRestrictions(_ context.Context, start, end, rate string) ([]ohip.RestrictionHit, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.restr.gets++
	var out []ohip.RestrictionHit
	for _, h := range f.restr.hotel {
		if overlaps(h, start, end) && (rate == "" || h.RatePlanCode == rate) {
			out = append(out, h)
		}
	}
	return out, nil
}

func (f *fakeCloud) GetBlockRestrictions(_ context.Context, blockID, start, end string) ([]ohip.RestrictionHit, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.restr.gets++
	var out []ohip.RestrictionHit
	for _, h := range f.restr.block[blockID] {
		if overlaps(h, start, end) {
			out = append(out, h)
		}
	}
	return out, nil
}

// post decides the answer of the n-th create; it stores the restriction unless refused.
func (f *fakeCloud) restrictionPost(where string, store func()) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.restr.posts++
	f.restr.paths = append(f.restr.paths, where)
	if f.restr.postErr != nil {
		if err, lost := f.restr.postErr(f.restr.posts); err != nil {
			switch {
			case lost:
				store()
			case f.restr.late:
				f.restr.held = append(f.restr.held, store)
			}
			return err
		}
	}
	store()
	return nil
}

func (f *fakeCloud) CreateRestriction(_ context.Context, body []byte) error {
	var b transform.RestrictionBody
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	x := b.Restriction
	h := ohip.RestrictionHit{Code: x.RestrictionStatus.Code, Start: x.Start, End: x.End, Days: allDays, House: len(x.RatePlanCodes) == 0}
	if len(x.RatePlanCodes) > 0 {
		h.RatePlanCode = x.RatePlanCodes[0]
	}
	return f.restrictionPost("hotel", func() { f.restr.hotel = append(f.restr.hotel, h) })
}

func (f *fakeCloud) CreateBlockRestriction(_ context.Context, blockID string, body []byte) error {
	var b transform.BlockRestrictionBody
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	x := b.CreateBlockRestriction
	if x.BlockID.ID != blockID {
		return &ohip.HTTPError{Op: "postBlockRestriction", Status: http.StatusBadRequest, Detail: "block ID in body " + x.BlockID.ID}
	}
	h := ohip.RestrictionHit{Code: x.RestrictionStatus.Code, Start: x.Start, End: x.End, Days: allDays}
	return f.restrictionPost(blockID, func() {
		if f.restr.block == nil {
			f.restr.block = map[string][]ohip.RestrictionHit{}
		}
		f.restr.block[blockID] = append(f.restr.block[blockID], h)
	})
}

// restrictionPostOptions posts the synthetic closings (business date 2027-01-01) to the fake.
func restrictionPostOptions(t *testing.T, st *store.Store, cloud *fakeCloud) PostOptions {
	t.Helper()
	o := postOptions(t, st, cloud)
	o.Restriction = transform.RestrictionOptions{Resolver: o.Block.Resolver, HotelID: "EH", BusinessDate: "2027-01-01"}
	return o
}

// TestPostRestrictions: acceptance check of phase 14c against a fake cloud. The four hotel
// closings and the one on block GRP1 (found in the cloud by code) are each read, then created;
// the two files whose events leave nothing are Success; a re-run sends nothing.
func TestPostRestrictions(t *testing.T) {
	ctx := context.Background()
	st := openStore(t, filepath.Join(t.TempDir(), "jobs.db"))
	cloud := &fakeCloud{blocks: map[string]string{"9001": "GRP1"}}
	files := ravrFiles(t, ravrClosed)
	res, err := Post(ctx, files, restrictionPostOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if r := res.Restrictions; r == nil || *r != (RestrictionPostCounts{Created: 5, NoEffect: 2}) {
		t.Fatalf("counts %+v, problems %+v", res.Restrictions, res.Problems)
	}
	if cloud.restr.posts != 5 || cloud.restr.gets != 5 || strings.Join(cloud.restr.paths, ",") != "hotel,hotel,hotel,hotel,9001" {
		t.Errorf("posts %d gets %d paths %v", cloud.restr.posts, cloud.restr.gets, cloud.restr.paths)
	}
	for _, f := range files {
		if res.Files[f] != FileSuccess {
			t.Errorf("%s: %s", filepath.Base(f), res.Files[f])
		}
	}
	for _, i := range res.Problems {
		if i.Severity == transform.SeverityError {
			t.Errorf("error %+v", i)
		}
	}

	again, err := Post(ctx, files, restrictionPostOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if r := again.Restrictions; *r != (RestrictionPostCounts{Skipped: 5, NoEffect: 2}) || cloud.restr.posts != 5 || cloud.restr.gets != 5 {
		t.Errorf("re-run: counts %+v, posts %d, gets %d", r, cloud.restr.posts, cloud.restr.gets)
	}
}

// TestPostRestrictionBlockWaits: a block in neither the store nor the cloud makes its
// restriction wait (file Pending); once the cloud has the block, the next post creates it.
func TestPostRestrictionBlockWaits(t *testing.T) {
	ctx := context.Background()
	st := openStore(t, filepath.Join(t.TempDir(), "jobs.db"))
	cloud := &fakeCloud{blocks: map[string]string{}}
	files := ravrFiles(t, ravrClosed)
	res, err := Post(ctx, files, restrictionPostOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if r := res.Restrictions; *r != (RestrictionPostCounts{Created: 4, Waiting: 1, NoEffect: 2}) {
		t.Fatalf("counts %+v", r)
	}
	for _, f := range files {
		want := FileSuccess
		if filepath.Base(f) == "eh.ravr.903.xml" {
			want = FilePending
		}
		if res.Files[f] != want {
			t.Errorf("%s: %s, want %s", filepath.Base(f), res.Files[f], want)
		}
	}
	j, ok, err := st.Get(ctx, store.EntityRestriction, "block:GRP1|Closed|2027-03-10..2027-03-11", store.StepCreate)
	if err != nil || !ok || j.Status != store.Waiting || j.WaitingOn != "block:GRP1" {
		t.Errorf("job %+v ok %v err %v", j, ok, err)
	}

	cloud.blocks["9001"] = "GRP1"
	again, err := Post(ctx, files, restrictionPostOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if r := again.Restrictions; *r != (RestrictionPostCounts{Created: 1, Skipped: 4, NoEffect: 2}) || cloud.restr.posts != 5 {
		t.Errorf("after the block: counts %+v, posts %d", r, cloud.restr.posts)
	}
}

// TestPostRestrictionMatched: a closing OPERA Cloud already holds is matched with a GET only
// and a warning; nothing is sent for it.
func TestPostRestrictionMatched(t *testing.T) {
	st := openStore(t, filepath.Join(t.TempDir(), "jobs.db"))
	cloud := &fakeCloud{blocks: map[string]string{"9001": "GRP1"}, restr: restrictionFake{hotel: []ohip.RestrictionHit{
		{Code: "Closed", RatePlanCode: "AAC", Start: "2027-02-01", End: "2027-03-31", Days: allDays},
	}}}
	res, err := Post(context.Background(), ravrFiles(t, ravrClosed), restrictionPostOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if r := res.Restrictions; *r != (RestrictionPostCounts{Created: 3, Matched: 2, NoEffect: 2}) || cloud.restr.posts != 3 {
		t.Errorf("counts %+v, posts %d", r, cloud.restr.posts)
	}
	matched := 0
	for _, i := range res.Problems {
		if i.Entity == store.EntityRestriction && strings.Contains(i.Problem, "matched, nothing sent") && strings.HasPrefix(i.SrcID, "hotel|AAC|Closed|") {
			matched++
		}
	}
	if matched != 2 {
		t.Errorf("problems %+v", res.Problems)
	}
}

// TestPostRestrictionLostAnswer: a create whose answer is lost (5xx) is found by the next read
// and counted as created; it is sent once.
func TestPostRestrictionLostAnswer(t *testing.T) {
	st := openStore(t, filepath.Join(t.TempDir(), "jobs.db"))
	cloud := &fakeCloud{blocks: map[string]string{"9001": "GRP1"}}
	cloud.restr.postErr = func(n int) (error, bool) {
		if n == 1 {
			return &ohip.HTTPError{Op: "postRestriction", Status: http.StatusBadGateway}, true
		}
		return nil, false
	}
	res, err := Post(context.Background(), ravrFiles(t, ravrClosed), restrictionPostOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if r := res.Restrictions; *r != (RestrictionPostCounts{Created: 5, NoEffect: 2}) || cloud.restr.posts != 5 || len(cloud.restr.hotel) != 4 {
		t.Errorf("counts %+v, posts %d, stored %d", r, cloud.restr.posts, len(cloud.restr.hotel))
	}
}

// TestPostRestrictionRefused: a definite refusal fails the job and its file.
func TestPostRestrictionRefused(t *testing.T) {
	st := openStore(t, filepath.Join(t.TempDir(), "jobs.db"))
	cloud := &fakeCloud{blocks: map[string]string{"9001": "GRP1"}}
	cloud.restr.postErr = func(int) (error, bool) {
		return &ohip.HTTPError{Op: "postRestriction", Status: http.StatusBadRequest, Detail: "INVALID_RATE"}, false
	}
	files := ravrFiles(t, ravrClosed)
	res, err := Post(context.Background(), files, restrictionPostOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if r := res.Restrictions; r.Failed != 5 || r.Created != 0 {
		t.Errorf("counts %+v", r)
	}
	if res.Files[files[0]] != FileFailed {
		t.Errorf("%s: %s", filepath.Base(files[0]), res.Files[files[0]])
	}
}

// TestPostRestrictionReplayError: one unmapped code sends nothing at all and leaves every
// restriction file Pending.
func TestPostRestrictionReplayError(t *testing.T) {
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
	st := openStore(t, filepath.Join(t.TempDir(), "jobs.db"))
	cloud := &fakeCloud{blocks: map[string]string{"9001": "GRP1"}}
	files := ravrFiles(t, dir)
	res, err := Post(context.Background(), files, restrictionPostOptions(t, st, cloud))
	if err != nil {
		t.Fatal(err)
	}
	if r := res.Restrictions; r.Invalid == 0 || r.Created != 0 || cloud.restr.gets+cloud.restr.posts != 0 {
		t.Errorf("counts %+v, gets %d, posts %d", r, cloud.restr.gets, cloud.restr.posts)
	}
	for _, f := range files {
		if res.Files[f] != FilePending {
			t.Errorf("%s: %s", filepath.Base(f), res.Files[f])
		}
	}
}

// TestMergeSpans: pieces of one restriction (same code and scope, touching dates) are joined;
// another rate or a gap keeps them apart.
func TestMergeSpans(t *testing.T) {
	h := func(rate, start, end string) ohip.RestrictionHit {
		return ohip.RestrictionHit{Code: "Closed", RatePlanCode: rate, Start: start, End: end, Days: allDays}
	}
	got := mergeSpans([]ohip.RestrictionHit{
		h("AAC", "2027-04-01", "2027-04-10"), h("AAC", "2027-03-01", "2027-03-31"), // touching: one span
		h("AAC", "2027-04-12", "2027-04-12"), // a gap after 04-10
		h("BAR", "2027-03-15", "2027-04-05"),
	})
	var spans []string
	for _, g := range got {
		spans = append(spans, g.RatePlanCode+" "+g.Start+".."+g.End)
	}
	if strings.Join(spans, ",") != "AAC 2027-03-01..2027-04-10,AAC 2027-04-12..2027-04-12,BAR 2027-03-15..2027-04-05" {
		t.Errorf("spans %v", spans)
	}
	if !covers(got[0], "Closed", "AAC", "2027-03-20", "2027-04-05", allDays) {
		t.Error("the joined span covers a closing across both pieces")
	}
}

func TestCovers(t *testing.T) {
	week := allDays
	for _, tc := range []struct {
		name string
		hit  ohip.RestrictionHit
		rate string
		want bool
	}{
		{"same", ohip.RestrictionHit{Code: "Closed", House: true, Start: "2027-03-01", End: "2027-03-03", Days: week}, "", true},
		{"wider", ohip.RestrictionHit{Code: "Closed", House: true, Start: "2027-02-01", End: "2027-04-01", Days: week}, "", true},
		{"other code", ohip.RestrictionHit{Code: "ClosedForArrival", House: true, Start: "2027-03-01", End: "2027-03-03", Days: week}, "", false},
		{"starts later", ohip.RestrictionHit{Code: "Closed", House: true, Start: "2027-03-02", End: "2027-03-03", Days: week}, "", false},
		{"ends earlier", ohip.RestrictionHit{Code: "Closed", House: true, Start: "2027-03-01", End: "2027-03-02", Days: week}, "", false},
		{"a weekday missing", ohip.RestrictionHit{Code: "Closed", House: true, Start: "2027-03-01", End: "2027-03-03", Days: [7]bool{true}}, "", false},
		{"other rate", ohip.RestrictionHit{Code: "Closed", RatePlanCode: "BAR", Start: "2027-03-01", End: "2027-03-03", Days: week}, "AAC", false},
		{"same rate", ohip.RestrictionHit{Code: "closed", RatePlanCode: "aac", Start: "2027-03-01", End: "2027-03-03", Days: week}, "AAC", true},
		{"rate for a house closing", ohip.RestrictionHit{Code: "Closed", RatePlanCode: "AAC", Start: "2027-03-01", End: "2027-03-03", Days: week}, "", false},
		{"room type", ohip.RestrictionHit{Code: "Closed", House: true, RoomType: "DLX", Start: "2027-03-01", End: "2027-03-03", Days: week}, "", false},
		{"no dates", ohip.RestrictionHit{Code: "Closed", House: true, Days: week}, "", false},
	} {
		if got := covers(tc.hit, "Closed", tc.rate, "2027-03-01", "2027-03-03", week); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
