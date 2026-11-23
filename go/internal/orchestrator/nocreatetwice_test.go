package orchestrator

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
)

// gatewayTimeout is the answer of a create whose outcome is unknown: OPERA may store it later.
var gatewayTimeout = &ohip.HTTPError{Op: "create", Status: http.StatusGatewayTimeout}

// lateCase is one create type for TestUnknownCreateNotRepeated.
type lateCase struct {
	name  string
	cloud func() *fakeCloud
	files func(t *testing.T) []string
	opts  func(t *testing.T, st *store.Store, c Cloud) PostOptions
	// fail makes every create of this type answer 504 without storing anything yet.
	fail func(c *fakeCloud)
	// sent counts the creates of this type the fake received.
	sent func(c *fakeCloud) int
	// storeLate stores the first create sent, as OPERA does when it stores a create late (after
	// the run's verify searches); the fake's answers are back to normal.
	storeLate func(t *testing.T, c *fakeCloud)
	// held counts the records of this type in the fake.
	held func(c *fakeCloud) int
	// records: the creates of this type in the run (one of them answered 504).
	records int
}

func lateCases() []lateCase {
	fresh := func() *fakeCloud { return newFakeCloud() }
	lost := func(int) (error, bool) { return gatewayTimeout, false }
	firstLost := func(n int) (error, bool) {
		if n == 1 {
			return gatewayTimeout, false
		}
		return nil, false
	}
	return []lateCase{
		{
			name: "profile", cloud: fresh, records: 1,
			files: func(t *testing.T) []string { _, f := copySamples(t, "42467"); return f },
			opts:  postOptions,
			fail:  func(c *fakeCloud) { c.createErr = lost },
			sent:  func(c *fakeCloud) int { return c.creates },
			storeLate: func(t *testing.T, c *fakeCloud) {
				c.createErr = nil
				if _, err := c.CreateProfile(context.Background(), c.profileSent[0][0], []byte(c.profileSent[0][1])); err != nil {
					t.Fatal(err)
				}
			},
			held: func(c *fakeCloud) int { return len(c.profiles) },
		},
		{
			name: "AR account", cloud: fresh, records: 1,
			files: func(t *testing.T) []string { _, f := copySamples(t, "11214"); return f }, // mfARNumber CC0001
			opts:  postOptions,
			fail:  func(c *fakeCloud) { c.arErr = lost },
			sent:  func(c *fakeCloud) int { return c.arPosts },
			storeLate: func(t *testing.T, c *fakeCloud) {
				c.arErr = nil
				if _, err := c.CreateARAccount(context.Background(), []byte(c.arBodies[0])); err != nil {
					t.Fatal(err)
				}
			},
			held: func(c *fakeCloud) int { return len(c.accounts) },
		},
		{
			name: "reservation", cloud: fresh, records: 1,
			files: func(t *testing.T) []string { return copyReservations(t, "29525401") },
			opts:  postOptions,
			fail:  func(c *fakeCloud) { c.resErr = lost },
			sent:  func(c *fakeCloud) int { return c.resCreates },
			storeLate: func(t *testing.T, c *fakeCloud) {
				c.resErr = nil
				if _, err := c.CreateReservation(context.Background(), []byte(c.resBodies[0])); err != nil {
					t.Fatal(err)
				}
			},
			held: func(c *fakeCloud) int { return len(c.reservations) },
		},
		{
			name: "block", cloud: fresh, records: 1,
			files: func(t *testing.T) []string { return blockFiles(t, false) },
			opts:  postOptions,
			fail:  func(c *fakeCloud) { c.blockErr = lost },
			sent:  func(c *fakeCloud) int { return c.blockCreates },
			storeLate: func(t *testing.T, c *fakeCloud) {
				c.blockErr = nil
				if _, err := c.CreateBlock(context.Background(), []byte(c.blockBodies[0])); err != nil {
					t.Fatal(err)
				}
			},
			held: func(c *fakeCloud) int { return len(c.blocks) },
		},
		{
			name: "rate", cloud: fresh, records: 1,
			files: rateSamples,
			opts: func(t *testing.T, st *store.Store, c Cloud) PostOptions {
				return ratePostOptions(t, st, c, true)
			},
			fail: func(c *fakeCloud) { c.rateErr = lost },
			sent: func(c *fakeCloud) int { return len(c.rateBodies) },
			storeLate: func(t *testing.T, c *fakeCloud) {
				c.rateErr = nil
				if err := c.CreateRatePlan(context.Background(), []byte(c.rateBodies[0])); err != nil {
					t.Fatal(err)
				}
			},
			held: func(c *fakeCloud) int { return len(c.ratePlans) },
		},
		{
			name: "package", cloud: fresh, records: 1,
			files: func(t *testing.T) []string { return []string{packageSamples(t)[0]} }, // BENARAS
			opts: func(t *testing.T, st *store.Store, c Cloud) PostOptions {
				return packagePostOptions(t, st, c)
			},
			fail: func(c *fakeCloud) { c.pkgErr = lost },
			sent: func(c *fakeCloud) int { return len(c.pkgBodies) },
			storeLate: func(t *testing.T, c *fakeCloud) {
				c.pkgErr = nil
				code, body, _ := strings.Cut(c.pkgBodies[0], " ")
				if err := c.CreatePackage(context.Background(), code, []byte(body)); err != nil {
					t.Fatal(err)
				}
			},
			held: func(c *fakeCloud) int { return len(c.packages) },
		},
		{
			// Five closings; only the first post answers 504.
			name: "restriction", records: 5,
			cloud: func() *fakeCloud { return &fakeCloud{blocks: map[string]string{"9001": "GRP1"}} },
			files: func(t *testing.T) []string { return ravrFiles(t, ravrClosed) },
			opts: func(t *testing.T, st *store.Store, c Cloud) PostOptions {
				return restrictionPostOptions(t, st, c.(*fakeCloud))
			},
			fail: func(c *fakeCloud) { c.restr.postErr, c.restr.late = firstLost, true },
			sent: func(c *fakeCloud) int { return c.restr.posts },
			storeLate: func(t *testing.T, c *fakeCloud) {
				c.restr.postErr = nil
				for _, s := range c.restr.held {
					s()
				}
				c.restr.held = nil
			},
			held: func(c *fakeCloud) int {
				n := len(c.restr.hotel)
				for _, b := range c.restr.block {
					n += len(b)
				}
				return n
			},
		},
	}
}

// TestUnknownCreateNotRepeated: acceptance check of phase 32k (review H1). A create answered
// 504 that OPERA stores only after the run's verify searches (5 s, 20 s) is sent once: the
// remaining tries of the run only search, the job stays inflight, and the next run finds the
// record and creates nothing. Before 32k the run created it again, leaving an orphan.
func TestUnknownCreateNotRepeated(t *testing.T) {
	ctx := context.Background()
	for _, tc := range lateCases() {
		t.Run(tc.name, func(t *testing.T) {
			cloud := tc.cloud()
			tc.fail(cloud)
			st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
			files := tc.files(t)
			if _, err := Post(ctx, files, tc.opts(t, st, cloud)); err != nil {
				t.Fatal(err)
			}
			if n := tc.sent(cloud); n != tc.records {
				t.Errorf("first run sent %d creates, want %d (one each)", n, tc.records)
			}
			if in := inflightJobs(t, st); len(in) != 1 {
				t.Fatalf("first run: %d inflight jobs %+v, want the one answered 504", len(in), in)
			}

			tc.storeLate(t, cloud)
			sent := tc.sent(cloud)
			if _, err := Post(ctx, files, tc.opts(t, st, cloud)); err != nil {
				t.Fatal(err)
			}
			if n := tc.sent(cloud) - sent; n != 0 {
				t.Errorf("next run sent %d creates, want 0 (the late record is found)", n)
			}
			if in := inflightJobs(t, st); len(in) != 0 {
				t.Errorf("next run: inflight jobs %+v", in)
			}
			if n := tc.held(cloud); n != tc.records {
				t.Errorf("cloud holds %d records, want %d (no duplicate)", n, tc.records)
			}
		})
	}
}

// TestCreatedBesideOnTheCreate: review M1. The "created beside" warning comes with the one
// create of a run, and again with the next run's create after a lost answer.
func TestCreatedBesideOnTheCreate(t *testing.T) {
	ctx := context.Background()
	_, files := copySamples(t, "49463")
	cloud := seedCopies(t, files, 2, func(_ int, m map[string]any) { delete(m, "emails") })
	cloud.createErr = func(int) (error, bool) { return gatewayTimeout, false }
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	const beside = "created beside 2 cloud profile(s)"
	res, _ := Post(ctx, files, postOptions(t, st, cloud))
	if res.Profiles != (PostCounts{Unfinished: 1}) || cloud.creates != 1 || countProblems(res.Problems, beside) != 1 {
		t.Fatalf("first run %+v, %d creates; %v", res.Profiles, cloud.creates, res.Problems)
	}
	cloud.createErr = nil
	res, _ = Post(ctx, files, postOptions(t, st, cloud))
	if res.Profiles != (PostCounts{Created: 1}) || cloud.creates != 2 || countProblems(res.Problems, beside) != 1 {
		t.Errorf("next run %+v, %d creates; %v", res.Profiles, cloud.creates, res.Problems)
	}
}

func inflightJobs(t *testing.T, st *store.Store) []store.Job {
	t.Helper()
	jobs, err := st.Jobs(context.Background(), time.Time{}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	var out []store.Job
	for _, j := range jobs {
		if j.Status == store.Inflight {
			out = append(out, j)
		}
	}
	return out
}

func countProblems(is []Issue, sub string) int {
	n := 0
	for _, i := range is {
		if strings.Contains(i.Problem, sub) {
			n++
		}
	}
	return n
}
