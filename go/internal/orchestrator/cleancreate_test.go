package orchestrator

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
)

// countingCloud counts the reads and writes of the extra steps per step and cloud ID (phase 32o).
type countingCloud struct {
	Cloud
	mu     sync.Mutex
	reads  map[string]int // "<step> <cloud ID>"
	writes map[string]int // "<step> <cloud ID>" ("<step> " when the call names no ID)
}

func countCalls(c Cloud) *countingCloud {
	return &countingCloud{Cloud: c, reads: map[string]int{}, writes: map[string]int{}}
}

func (c *countingCloud) read(step, id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reads[step+" "+id]++
}

func (c *countingCloud) write(step, id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.writes[step+" "+id]++
}

func (c *countingCloud) count(m map[string]int, key string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return m[key]
}

func (c *countingCloud) ProfileKeywords(ctx context.Context, id string) ([]ohip.KeywordKey, error) {
	c.read("keywords", id)
	return c.Cloud.ProfileKeywords(ctx, id)
}

func (c *countingCloud) AddProfileKeywords(ctx context.Context, id string, body []byte) error {
	c.write("keywords", id)
	return c.Cloud.AddProfileKeywords(ctx, id, body)
}

func (c *countingCloud) ProfilePreferences(ctx context.Context, id string) ([]ohip.ProfilePreference, error) {
	c.read("preferences", id)
	return c.Cloud.ProfilePreferences(ctx, id)
}

func (c *countingCloud) AddProfilePreferences(ctx context.Context, id string, body []byte) error {
	c.write("preferences", id)
	return c.Cloud.AddProfilePreferences(ctx, id, body)
}

func (c *countingCloud) ProfileNegotiatedRates(ctx context.Context, id string) ([]ohip.NegotiatedKey, error) {
	c.read("negotiated", id)
	return c.Cloud.ProfileNegotiatedRates(ctx, id)
}

func (c *countingCloud) CreateNegotiatedRates(ctx context.Context, body []byte) error {
	c.write("negotiated", "")
	return c.Cloud.CreateNegotiatedRates(ctx, body)
}

func (c *countingCloud) ProfileCommissionAccounts(ctx context.Context, id string) ([]ohip.CommissionAccountKey, error) {
	c.read("commission", id)
	return c.Cloud.ProfileCommissionAccounts(ctx, id)
}

func (c *countingCloud) AddProfileCommissionAccount(ctx context.Context, id string, body []byte) error {
	c.write("commission", id)
	return c.Cloud.AddProfileCommissionAccount(ctx, id, body)
}

func (c *countingCloud) SetProfileCommissionAccount(ctx context.Context, id string, body []byte) error {
	c.write("commission", id)
	return c.Cloud.SetProfileCommissionAccount(ctx, id, body)
}

func (c *countingCloud) ProfileCashiering(ctx context.Context, id string) ([]ohip.CashieringDetail, error) {
	c.read("profile routing", id)
	return c.Cloud.ProfileCashiering(ctx, id)
}

func (c *countingCloud) ChangeProfileCashiering(ctx context.Context, id string, body []byte) error {
	c.write("profile routing", id)
	return c.Cloud.ChangeProfileCashiering(ctx, id, body)
}

func (c *countingCloud) ReservationRouting(ctx context.Context, id string) ([]ohip.RoutedFolio, error) {
	c.read("routing", id)
	return c.Cloud.ReservationRouting(ctx, id)
}

func (c *countingCloud) CreateRouting(ctx context.Context, id string, body []byte) error {
	c.write("routing", id)
	return c.Cloud.CreateRouting(ctx, id, body)
}

func (c *countingCloud) ReservationFixedCharges(ctx context.Context, id string) ([]ohip.FixedChargeKey, error) {
	c.read("fixed", id)
	return c.Cloud.ReservationFixedCharges(ctx, id)
}

func (c *countingCloud) CreateFixedCharge(ctx context.Context, id string, body []byte) error {
	c.write("fixed", id)
	return c.Cloud.CreateFixedCharge(ctx, id, body)
}

// stepCase is one extra step of TestCleanCreateSkipsReadBefore and TestMatchedProfileReadsFirst.
type stepCase struct {
	name   string
	step   string // the countingCloud key
	entity string // whose cloud ID the step reads
	v5     string
	files  func(t *testing.T, dir string) []string
	opts   func(t *testing.T, st *store.Store, c Cloud) PostOptions
	counts func(r *PostResult) *ARCounts
	// noID: the write names no cloud ID (postNegotiatedRates).
	noID bool
}

func stepCases() []stepCase {
	res := func(ids ...string) func(t *testing.T, _ string) []string {
		return func(t *testing.T, _ string) []string { return copyReservations(t, ids...) }
	}
	return []stepCase{
		{name: "keywords", step: "keywords", entity: store.EntityProfile, v5: "12963", files: res("28486651"),
			opts: func(t *testing.T, st *store.Store, c Cloud) PostOptions {
				return withKeywordMapping(t, postOptions(t, st, c))
			},
			counts: func(r *PostResult) *ARCounts { return r.Keywords }},
		{name: "preferences", step: "preferences", entity: store.EntityProfile, v5: "27576967", files: res("29999901"),
			opts: postOptions, counts: func(r *PostResult) *ARCounts { return r.Preferences }},
		{name: "negotiated rates", step: "negotiated", entity: store.EntityProfile, v5: "12963", noID: true,
			files:  func(t *testing.T, _ string) []string { return withNegotiatedRate(t) },
			opts:   postOptions,
			counts: func(r *PostResult) *ARCounts { return r.Negotiated }},
		{name: "commission", step: "commission", entity: store.EntityProfile, v5: "55501",
			files:  func(t *testing.T, dir string) []string { return []string{agentFile(t, dir)} },
			opts:   commissionOptions,
			counts: func(r *PostResult) *ARCounts { return r.Commissions }},
		{name: "profile routing", step: "profile routing", entity: store.EntityProfile, v5: "66601",
			files:  func(t *testing.T, dir string) []string { return []string{routedGuestFile(t, dir, routingRB)} },
			opts:   postOptions,
			counts: func(r *PostResult) *ARCounts { return r.ProfileRouting }},
		{name: "folio routing", step: "routing", entity: store.EntityReservation, v5: "29525401", files: res("29525401"),
			opts: postOptions, counts: func(r *PostResult) *ARCounts { return &r.Routing }},
		{name: "fixed charges", step: "fixed", entity: store.EntityReservation, v5: "29525401",
			files:  func(t *testing.T, _ string) []string { return withFixedCharge(t) },
			opts:   postOptions,
			counts: func(r *PostResult) *ARCounts { return r.FixedCharges }},
	}
}

// TestCleanCreateSkipsReadBefore (phase 32o): after our own clean create each extra step makes
// one read (the read-back) and its write; a re-run sends and reads nothing (the step is done).
func TestCleanCreateSkipsReadBefore(t *testing.T) {
	for _, c := range stepCases() {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			cloud := countCalls(newFakeCloud())
			st := openStore(t, filepath.Join(dir, "store.db"))
			files := c.files(t, dir)
			res, err := Post(ctx, files, c.opts(t, st, cloud))
			if err != nil {
				t.Fatal(err)
			}
			id, _, _ := st.DstID(ctx, c.entity, c.v5)
			wkey := c.step + " " + id
			if c.noID {
				wkey = c.step + " "
			}
			got := c.counts(res)
			if got == nil || *got != (ARCounts{Created: 1}) {
				t.Fatalf("outcome %+v; %v", got, errorsOf(res.Problems))
			}
			if r, w := cloud.count(cloud.reads, c.step+" "+id), cloud.count(cloud.writes, wkey); r != 1 || w != 1 {
				t.Errorf("clean create: %d reads, %d writes; want 1 read (the read-back), 1 write", r, w)
			}
			again, _ := Post(ctx, files, c.opts(t, st, cloud))
			if got := c.counts(again); got == nil || *got != (ARCounts{Existing: 1}) {
				t.Errorf("re-run outcome %+v", got)
			}
			if r, w := cloud.count(cloud.reads, c.step+" "+id), cloud.count(cloud.writes, wkey); r != 1 || w != 1 {
				t.Errorf("re-run: %d reads, %d writes in all; want nothing more", r, w)
			}
		})
	}
}

// TestMatchedProfileReadsFirst (phase 32o): a record found in the cloud (a fresh store matches
// it) is not ours from a clean create: each step reads before it writes, finds its data and
// sends nothing.
func TestMatchedProfileReadsFirst(t *testing.T) {
	for _, c := range stepCases() {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			cloud := countCalls(newFakeCloud())
			files := c.files(t, dir)
			if _, err := Post(ctx, files, c.opts(t, openStore(t, filepath.Join(dir, "first.db")), cloud)); err != nil {
				t.Fatal(err)
			}
			st := openStore(t, filepath.Join(dir, "fresh.db"))
			res, _ := Post(ctx, files, c.opts(t, st, cloud))
			id, _, _ := st.DstID(ctx, c.entity, c.v5)
			wkey := c.step + " " + id
			if c.noID {
				wkey = c.step + " "
			}
			if got := c.counts(res); got == nil || *got != (ARCounts{Existing: 1}) {
				t.Fatalf("outcome %+v; %v", got, errorsOf(res.Problems))
			}
			if r, w := cloud.count(cloud.reads, c.step+" "+id), cloud.count(cloud.writes, wkey); r != 2 || w != 1 {
				t.Errorf("%d reads, %d writes in both runs; want 2 reads (read-back, then the read first), 1 write", r, w)
			}
		})
	}
}

// TestVerifiedCreateReadsFirst (phase 32o): a create answered 504 and then found by the verify
// search is ours but not clean (OPERA may have stored it at any time): the read before stays.
func TestVerifiedCreateReadsFirst(t *testing.T) {
	timeout := &ohip.HTTPError{Op: "create", Status: http.StatusGatewayTimeout}
	t.Run("profile", func(t *testing.T) {
		ctx := context.Background()
		dir := t.TempDir()
		fake := newFakeCloud()
		fake.createErr = func(n int) (error, bool) {
			if n == 1 {
				return timeout, true // stored, answer lost
			}
			return nil, false
		}
		cloud := countCalls(fake)
		st := openStore(t, filepath.Join(dir, "store.db"))
		res, _ := Post(ctx, []string{routedGuestFile(t, dir, routingRB)}, postOptions(t, st, cloud))
		id, _, _ := st.DstID(ctx, store.EntityProfile, "66601")
		if res.Profiles.Created != 1 || fake.creates != 1 || res.ProfileRouting == nil || *res.ProfileRouting != (ARCounts{Created: 1}) {
			t.Fatalf("%+v, %d creates, routing %+v; %v", res.Profiles, fake.creates, res.ProfileRouting, errorsOf(res.Problems))
		}
		if r := cloud.count(cloud.reads, "profile routing "+id); r != 2 {
			t.Errorf("%d reads, want 2 (read first, read-back)", r)
		}
	})
	t.Run("reservation", func(t *testing.T) {
		ctx := context.Background()
		fake := newFakeCloud()
		fake.resErr = func(n int) (error, bool) {
			if n == 1 {
				return timeout, true
			}
			return nil, false
		}
		cloud := countCalls(fake)
		st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
		res, _ := Post(ctx, withFixedCharge(t), postOptions(t, st, cloud))
		id, _, _ := st.DstID(ctx, store.EntityReservation, "29525401")
		if res.Reservations.Created != 1 || fake.resCreates != 1 || res.FixedCharges == nil || *res.FixedCharges != (ARCounts{Created: 1}) {
			t.Fatalf("%+v, %d creates, fixed %+v; %v", res.Reservations, fake.resCreates, res.FixedCharges, errorsOf(res.Problems))
		}
		for _, step := range []string{"fixed", "routing"} {
			if r := cloud.count(cloud.reads, step+" "+id); r != 2 {
				t.Errorf("%s: %d reads, want 2 (read first, read-back)", step, r)
			}
		}
	})
}

// TestCleanCreateStepRetriedReadsFirst (phase 32o): a step job begun in an earlier run may have
// sent its write, so it reads first even right after a clean create.
func TestCleanCreateStepRetriedReadsFirst(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	cloud := countCalls(newFakeCloud())
	st := openStore(t, filepath.Join(dir, "store.db"))
	file := routedGuestFile(t, dir, routingRB)
	j, err := st.Enqueue(ctx, store.EntityProfile, "66601", store.StepProfileRouting, file, "earlier")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Begin(ctx, j); err != nil {
		t.Fatal(err)
	}
	res, _ := Post(ctx, []string{file}, postOptions(t, st, cloud))
	id, _, _ := st.DstID(ctx, store.EntityProfile, "66601")
	if res.Profiles.Created != 1 || res.ProfileRouting == nil || *res.ProfileRouting != (ARCounts{Created: 1}) {
		t.Fatalf("%+v %+v; %v", res.Profiles, res.ProfileRouting, errorsOf(res.Problems))
	}
	if r := cloud.count(cloud.reads, "profile routing "+id); r != 2 {
		t.Errorf("%d reads, want 2 (read first, read-back)", r)
	}
}

// TestFolioRoutingReadsWhenProfileRoutes (phase 32o, user 2026-11-23): OPERA may copy a
// profile's routing onto a new reservation (autoPopulateRouting), so a reservation with a
// routing profile keeps the read before its folio routing even after a clean create.
func TestFolioRoutingReadsWhenProfileRoutes(t *testing.T) {
	ctx := context.Background()
	files := copyReservations(t, "29525401")
	raw := string(mustRead(t, files[0]))
	if !strings.Contains(raw, "</Profile>") {
		t.Fatal("sample has no profile")
	}
	// The guest (the first profile of the file) gets a V5 routing code.
	raw = strings.Replace(raw, "</Profile>", "<ProfRoutingInstructions>"+routingRB+"</ProfRoutingInstructions></Profile>", 1)
	os.WriteFile(files[0], []byte(raw), 0o644)
	cloud := countCalls(newFakeCloud())
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	res, _ := Post(ctx, files, postOptions(t, st, cloud))
	id, _, _ := st.DstID(ctx, store.EntityReservation, "29525401")
	if res.Reservations.Created != 1 || res.Routing != (ARCounts{Created: 1}) || res.ProfileRouting == nil {
		t.Fatalf("%+v routing %+v profile routing %+v; %v", res.Reservations, res.Routing, res.ProfileRouting, errorsOf(res.Problems))
	}
	if r := cloud.count(cloud.reads, "routing "+id); r != 2 {
		t.Errorf("%d reads, want 2 (read first, read-back)", r)
	}
}
