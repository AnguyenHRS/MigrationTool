package orchestrator

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// labelPI is an OXI label processing instruction.
var labelPI = regexp.MustCompile(`<\?Label ([^|?]*)\|([^|?]*)\|[^|?]*\|([^?]*)\?>`)

// labelled is src with its OXI label number set to label, or with no label at all when label is
// "" (a file without one: unknown, phase 59b). A source without a label gets one.
func labelled(src, kind, label string) string {
	if label == "" {
		return labelPI.ReplaceAllString(src, "")
	}
	if labelPI.MatchString(src) {
		return labelPI.ReplaceAllString(src, "<?Label ${1}|${2}|"+label+"|${3}?>")
	}
	return strings.Replace(src, "?>", "?><?Label AJM|"+kind+"|"+label+"|SUCCESS?>", 1)
}

// olderCase is one kind of record for the phase 59b tests: a store and fake cloud with updates on,
// a writer of versions of one record (variant 0 is the sample, 1 and 2 two changed exports), and
// the number of updates the cloud got.
type olderCase struct {
	name, entity, id, what string
	setup                  func(t *testing.T) (opt PostOptions, cloud *fakeCloud, write func(label string, variant int) string, updates func() int)
	superseded             func(*PostResult) int
	planned                func(*Plan) int
}

// writeIn writes content to a new folder as name.
func writeIn(t *testing.T, name, content string) string {
	t.Helper()
	f := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(f, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return f
}

func olderCases() []olderCase {
	variants := func(s string, old string, news ...string) func(int) string {
		return func(v int) string {
			if v == 0 {
				return s
			}
			return strings.Replace(s, old, news[v-1], 1)
		}
	}
	return []olderCase{
		{
			name: "profile", entity: store.EntityProfile, id: "15470", what: "profile",
			setup: func(t *testing.T) (PostOptions, *fakeCloud, func(string, int) string, func() int) {
				cloud := newFakeCloud()
				opt := postOptions(t, openStore(t, filepath.Join(t.TempDir(), "store.db")), cloud)
				opt.UpdateChanged = true
				v := variants(string(mustRead(t, filepath.Join(testdata, "samples", "profile", "15470.xml"))), "66 2 55 2940", "66 2 55 2999", "66 2 55 2988")
				return opt, cloud, func(label string, n int) string {
					return writeIn(t, "ajm.profile."+label+".xml", labelled(v(n), "PROFILE", label))
				}, func() int { return cloud.profilePuts }
			},
			superseded: func(r *PostResult) int { return r.Profiles.Superseded },
			planned:    func(p *Plan) int { return p.Profiles.Superseded },
		},
		{
			name: "reservation", entity: store.EntityReservation, id: "29525401", what: "reservation",
			setup: func(t *testing.T) (PostOptions, *fakeCloud, func(string, int) string, func() int) {
				cloud := newFakeCloud()
				opt := updateOptions(t, openStore(t, filepath.Join(t.TempDir(), "store.db")), cloud)
				v := variants(string(mustRead(t, filepath.Join(testdata, "samples", "reservation", "29525401.xml"))), "<valueNum>548.88</valueNum>", "<valueNum>600.00</valueNum>", "<valueNum>650.00</valueNum>")
				return opt, cloud, func(label string, n int) string {
					return writeIn(t, "ajm.reservation."+label+".xml", labelled(v(n), "RESERVATION", label))
				}, func() int { return len(cloud.linkBodies) }
			},
			superseded: func(r *PostResult) int { return r.Reservations.Superseded },
			planned:    func(p *Plan) int { return p.Reservations.Superseded },
		},
		{
			name: "block", entity: store.EntityBlock, id: "TST130626X", what: "block",
			setup: func(t *testing.T) (PostOptions, *fakeCloud, func(string, int) string, func() int) {
				cloud := newFakeCloud()
				opt := postOptions(t, openStore(t, filepath.Join(t.TempDir(), "store.db")), cloud)
				opt.UpdateChanged = true
				v := variants(testBlock, "Test Group</inventoryBlockName>", "Test Group B</inventoryBlockName>", "Test Group C</inventoryBlockName>")
				return opt, cloud, func(label string, n int) string {
					return writeIn(t, "a.allotment.TST130626X.xml", labelled(v(n), "ALLOTMENT", label))
				}, func() int { return len(cloud.blkUpd.puts) }
			},
			superseded: func(r *PostResult) int {
				if r.Blocks == nil {
					return 0
				}
				return r.Blocks.Superseded
			},
			planned: func(p *Plan) int {
				if p.Blocks == nil {
					return 0
				}
				return p.Blocks.Superseded
			},
		},
		{
			name: "rate", entity: store.EntityRate, id: "BNB", what: "rate plan",
			setup: func(t *testing.T) (PostOptions, *fakeCloud, func(string, int) string, func() int) {
				cloud := newFakeCloud()
				opt := ratePostOptions(t, openStore(t, filepath.Join(t.TempDir(), "store.db")), cloud, true)
				opt.UpdateChanged = true
				return opt, cloud, func(label string, n int) string {
					return rateFile(t, t.TempDir(), "bnb.xml", func(s string) string {
						switch n {
						case 1:
							s = changedBNB(s)
						case 2:
							s = strings.Replace(s, "<advBaseAmount>0</advBaseAmount>", "<advBaseAmount>175</advBaseAmount>", 1)
						}
						return labelled(s, "RATE", label)
					})
				}, func() int { return len(cloud.rateUpd.putPlans) }
			},
			superseded: func(r *PostResult) int {
				if r.Rates == nil {
					return 0
				}
				return r.Rates.Superseded
			},
			planned: func(p *Plan) int {
				if p.Rates == nil {
					return 0
				}
				return p.Rates.Superseded
			},
		},
		{
			name: "package", entity: store.EntityPackage, id: "BF4$", what: "package",
			setup: func(t *testing.T) (PostOptions, *fakeCloud, func(string, int) string, func() int) {
				cloud := newFakeCloud()
				opt := packagePostOptions(t, openStore(t, filepath.Join(t.TempDir(), "store.db")), cloud)
				opt.UpdateChanged = true
				v := func(s string, n int) string {
					return variants(s, "<price>92520</price>", "<price>90000</price>", "<price>91000</price>")(n)
				}
				return opt, cloud, func(label string, n int) string {
					return packageFile(t, t.TempDir(), "eh.packages.xml", func(s string) string { return labelled(v(s, n), "PACKAGES", label) })
				}, func() int { return len(cloud.pkgUpd.puts) }
			},
			superseded: func(r *PostResult) int {
				if r.Packages == nil {
					return 0
				}
				return r.Packages.Superseded
			},
			planned: func(p *Plan) int {
				if p.Packages == nil {
					return 0
				}
				return p.Packages.Superseded
			},
		},
	}
}

// planOptions are the dry-run options of a post's options.
func planOptions(o PostOptions) Options {
	return Options{CreateEmbedded: true, Profile: o.Profile, Reservation: o.Reservation, Block: o.Block, Package: o.Package,
		Rate: o.Rate, Workers: 2, Store: o.Store, UpdateChanged: o.UpdateChanged}
}

// TestPostOlderThanCloud: phase 59b acceptance, per kind of record, with the fake cloud. The
// create records its export's OXI label (200); a newer export (300) is updated and its label
// stored; an older one (250) sends nothing: a warning, the file to Ignore (user, Q1), counted as
// superseded, and the dry run says the same; an export without a label is sent as before.
func TestPostOlderThanCloud(t *testing.T) {
	for _, c := range olderCases() {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			opt, _, write, updates := c.setup(t)
			st := opt.Store
			label := func() int64 {
				n, err := st.Label(ctx, c.entity, c.id)
				if err != nil {
					t.Fatal(err)
				}
				return n
			}
			post := func(f string) *PostResult {
				t.Helper()
				res, err := Post(ctx, []string{f}, opt)
				if err != nil {
					t.Fatal(err)
				}
				if errs := errorsOf(res.Problems); len(errs) > 0 {
					t.Fatalf("%s: errors %v", filepath.Base(f), errs)
				}
				return res
			}

			post(write("200", 0))
			created, _, _ := st.Get(ctx, c.entity, c.id, store.StepCreate)
			seeded, _, _ := st.Get(ctx, c.entity, c.id, store.StepUpdate)
			if created.Status != store.Done || created.Label != 200 || seeded.Label != 200 {
				t.Fatalf("create %+v, version %+v", created, seeded)
			}

			v300 := write("300", 1)
			if res := post(v300); updates() != 1 || label() != 300 || res.Files[v300] != FileSuccess {
				t.Fatalf("newer export: %d updates, label %d, file %s, %+v", updates(), label(), res.Files[v300], res.Problems)
			}

			v250 := write("250", 2)
			want := olderProblem(c.what, 250, 300, created.DstID)
			res := post(v250)
			if updates() != 1 || label() != 300 {
				t.Errorf("older export sent: %d updates, label %d", updates(), label())
			}
			if res.Files[v250] != FileIgnore || !hasIssue(res.Problems, v250, c.id, want) || c.superseded(res) != 1 {
				t.Errorf("older export: file %s, superseded %d, problems %+v", res.Files[v250], c.superseded(res), res.Problems)
			}
			if !strings.Contains(want, "(OXI label 250) is older than the version in OPERA Cloud (OXI label 300, cloud ID "+created.DstID+"): not sent (Ignore)") {
				t.Errorf("warning text %q", want)
			}

			plan, err := BuildPlan(ctx, []string{v250}, planOptions(opt))
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range plan.Requests {
				if r.SrcID == c.id {
					t.Errorf("dry run plans %s %s for the older export", r.Operation, r.SrcID)
				}
			}
			listed := false
			for _, s := range plan.Skipped {
				listed = listed || s.File == v250 && s.SrcID == c.id && s.Reason == want && s.DstID == created.DstID
			}
			if !hasIssue(plan.Problems, v250, c.id, want) || !listed || c.planned(plan) != 1 {
				t.Errorf("dry run: listed %v, superseded %d, problems %+v, skipped %+v", listed, c.planned(plan), plan.Problems, plan.Skipped)
			}

			// No label in the file: unknown, so the hashes decide as before; the label stays.
			if res := post(write("", 2)); updates() != 2 || label() != 300 || c.superseded(res) != 0 {
				t.Errorf("export without a label: %d updates, label %d, superseded %d", updates(), label(), c.superseded(res))
			}
		})
	}
}

// TestPostOlderThanUnknown: a record created before 59b (no label in the store, as an upgraded
// store has) is updated from a changed export as before, which records its label; from then on
// an older export is not sent.
func TestPostOlderThanUnknown(t *testing.T) {
	ctx := context.Background()
	c := olderCases()[1] // reservation
	opt, _, write, updates := c.setup(t)
	st := opt.Store
	if res, _ := Post(ctx, []string{write("", 0)}, opt); res.Reservations.Created != 1 {
		t.Fatalf("create %+v", res.Reservations)
	}
	if n, _ := st.Label(ctx, c.entity, c.id); n != 0 {
		t.Fatalf("label %d after a create without one", n)
	}
	v100 := write("100", 1)
	if res, _ := Post(ctx, []string{v100}, opt); updates() != 1 || res.Reservations.Updated != 1 {
		t.Fatalf("labelled export after an unknown one: %d updates %+v", updates(), res.Reservations)
	}
	v50 := write("50", 2)
	res, _ := Post(ctx, []string{v50}, opt)
	if updates() != 1 || res.Files[v50] != FileIgnore || res.Reservations.Superseded != 1 {
		t.Errorf("older than the recorded label: %d updates, file %s, %+v", updates(), res.Files[v50], res.Reservations)
	}
}

// TestPostOlderSetAside: Update changed records = No (L1). A newer export is set aside to UPDATE
// as before; an older one is not set aside but goes to Ignore, unvalidated and unsent; the file of
// an update already sent is no change any more: it stays in the run and sends nothing. Post, dry
// run and the files set aside agree.
func TestPostOlderSetAside(t *testing.T) {
	ctx := context.Background()
	c := olderCases()[1] // reservation
	opt, _, write, updates := c.setup(t)
	st := opt.Store
	if res, _ := Post(ctx, []string{write("200", 0)}, opt); res.Reservations.Created != 1 {
		t.Fatalf("create %+v", res.Reservations)
	}
	off := opt
	off.UpdateChanged = false

	v300 := write("300", 1)
	if res, _ := Post(ctx, []string{v300}, off); res.Changed != 1 || res.Files[v300] != FileUpdate || updates() != 0 {
		t.Errorf("newer export with the setting off: changed %d, file %s, %d updates", res.Changed, res.Files[v300], updates())
	}
	// The newer export posted with the setting on, then the same file again with it off.
	if res, _ := Post(ctx, []string{v300}, opt); res.Reservations.Updated != 1 {
		t.Fatalf("update %+v", res.Reservations)
	}
	changed, _ := ChangedFiles(ctx, st, []string{v300}, off.Reservation)
	res, _ := Post(ctx, []string{v300}, off)
	if len(changed) != 0 || res.Changed != 0 || res.Files[v300] != FileSuccess || updates() != 1 {
		t.Errorf("version sent by an update: set aside %v, changed %d, file %s, %d updates", changed, res.Changed, res.Files[v300], updates())
	}

	v250 := write("250", 2)
	if changed, _ := ChangedFiles(ctx, st, []string{v250}, off.Reservation); len(changed) != 0 {
		t.Errorf("older export set aside: %v", changed)
	}
	res, _ = Post(ctx, []string{v250}, off)
	if res.Changed != 0 || res.Files[v250] != FileIgnore || updates() != 1 || !hasIssue(res.Problems, v250, c.id, olderProblem("reservation", 250, 300, mustDst(t, st, c.entity, c.id))) {
		t.Errorf("older export with the setting off: changed %d, file %s, %d updates, %+v", res.Changed, res.Files[v250], updates(), res.Problems)
	}
	plan, err := BuildPlan(ctx, []string{v250}, planOptions(off))
	if err != nil {
		t.Fatal(err)
	}
	if plan.Changed != 0 || plan.Reservations.Superseded != 1 || len(plan.Requests) != 0 {
		t.Errorf("dry run: changed %d, superseded %d, requests %v", plan.Changed, plan.Reservations.Superseded, ops(plan.Requests))
	}
}

func mustDst(t *testing.T, st *store.Store, entity, id string) string {
	t.Helper()
	d, ok, err := st.DstID(context.Background(), entity, id)
	if err != nil || !ok {
		t.Fatalf("no cloud ID for %s %s: %v", entity, id, err)
	}
	return d
}

// doneLabelled records a done create of entity id with the OXI label of its export.
func doneLabelled(t *testing.T, st *store.Store, entity, id string, label int64) {
	t.Helper()
	ctx := context.Background()
	j, err := st.Enqueue(ctx, entity, id, store.StepCreate, id+".xml", "h"+id)
	if err != nil {
		t.Fatal(err)
	}
	if j, err = st.Begin(ctx, j); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DoneSeed(ctx, j, "C"+id, &store.VersionSeed{File: id + ".xml", Hash: "v" + id, Label: label}); err != nil {
		t.Fatal(err)
	}
}

func resMsg(id, file string, label int64, embeddedIn string) reservationSource {
	r := reservationSource{file: file, embeddedIn: embeddedIn}
	r.res = &oxi.Reservation{ReservationID: id, Label: label}
	return r
}

// TestDropOlder: which records leave a run and which files go to Ignore. A main reservation
// older than OPERA Cloud takes its whole file out, the profile copy and the sharer inside it too,
// and their own older messages go to Ignore; a sharer from a newer share message that is older than its own
// version is left out alone (its main guest's file stays); a cancelled message older than the
// version in OPERA Cloud leaves too (59f: V5 reinstated the reservation after it); a label 0 or an
// equal label stays; a profile, block, rate and package file older than
// the cloud leave too.
func TestDropOlder(t *testing.T) {
	ctx := context.Background()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	for _, d := range []struct {
		entity, id string
		label      int64
	}{
		{store.EntityReservation, "R1", 300}, {store.EntityReservation, "S1", 500}, {store.EntityReservation, "R2", 300},
		{store.EntityReservation, "R3", 300}, {store.EntityReservation, "R4", 300}, {store.EntityReservation, "R5", 0},
		{store.EntityProfile, "P1", 300}, {store.EntityBlock, "B1", 300}, {store.EntityRate, "RT1", 300}, {store.EntityPackage, "PK1", 300},
	} {
		doneLabelled(t, st, d.entity, d.id, d.label)
	}
	r1 := resMsg("R1", "r1.250.xml", 250, "")
	r1.superseded = []string{"r1.100.xml"}
	r2 := resMsg("R2", "r2.400.xml", 400, "") // newer: stays
	s1 := resMsg("S1", "r2.400.xml", 400, "R2")
	s1.superseded = []string{"s1.200.xml"}      // the sharer's own older file: no record of the run lives in it
	s2 := resMsg("S2", "r1.250.xml", 250, "R1") // inside R1's file: leaves with it
	s2.superseded = []string{"s2.100.xml"}
	cancelled := resMsg("R3", "r3.100.xml", 100, "")
	cancelled.res.RoomStays = []oxi.RoomStay{{ReservationStatusType: "CANCELED"}}
	unknown := resMsg("R4", "r4.xml", 0, "")
	equal := resMsg("R5", "r5.300.xml", 300, "") // stored 0: unknown
	profiles := []profileSource{
		profileMsg("P1", "p1.200.xml", 200),
		{v5: "G1", file: "r1.250.xml", profile: profileMsg("G1", "", 0).profile, embedded: true}, // inside R1's file
		{v5: "G2", file: "r2.400.xml", profile: profileMsg("G2", "", 0).profile, embedded: true}, // inside R2's file
	}
	reservations := []reservationSource{r1, s2, r2, s1, cancelled, unknown, equal}
	blocks := []blockSource{blockMsg("B1", "b1.299.xml", 299)}
	rates := []rateSource{{code: "RT1", file: "rt1.300.xml", rate: &oxi.RateHeader{Label: 300}}} // equal: stays
	pkgs := []packageSource{{code: "PK1", file: "pk1.1.xml", pkg: &oxi.Package{Label: 1}}}
	var stays []staySource
	o, err := dropOlder(ctx, st, &profiles, &reservations, &blocks, &stays, &rates, &pkgs)
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, r := range reservations {
		kept = append(kept, strings.TrimSpace(r.res.ReservationID))
	}
	if strings.Join(kept, ",") != "R2,R4,R5" {
		t.Errorf("reservations kept %v", kept)
	}
	if len(profiles) != 1 || profiles[0].v5 != "G2" || len(blocks) != 0 || len(rates) != 1 || len(pkgs) != 0 {
		t.Errorf("kept profiles %+v blocks %d rates %d packages %d", profiles, len(blocks), len(rates), len(pkgs))
	}
	var ignore []string
	for f := range o.ignore {
		ignore = append(ignore, f)
	}
	want := map[string]bool{"r1.250.xml": true, "r1.100.xml": true, "s1.200.xml": true, "s2.100.xml": true, "p1.200.xml": true, "b1.299.xml": true, "pk1.1.xml": true, "r3.100.xml": true}
	if len(o.ignore) != len(want) {
		t.Errorf("ignore %v", ignore)
	}
	for f := range want {
		if !o.ignore[f] {
			t.Errorf("%s not to Ignore: %v", f, ignore)
		}
	}
	if len(o.issues) != 6 || !hasIssue(o.issues, "r2.400.xml", "S1", olderProblem("reservation", 400, 500, "CS1")) ||
		!hasIssue(o.issues, "r1.250.xml", "R1", olderProblem("reservation", 250, 300, "CR1")) ||
		!hasIssue(o.issues, "r3.100.xml", "R3", olderCancelProblem(100, 300, "CR3")) {
		t.Errorf("issues %+v", o.issues)
	}
	for _, i := range o.issues {
		if !strings.Contains(i.Problem, olderMark) || i.Severity != transform.SeverityWarning {
			t.Errorf("issue %+v", i)
		}
	}
	if o.superseded[store.EntityReservation] != 5 || o.superseded[store.EntityProfile] != 1 || o.superseded[store.EntityBlock] != 1 || o.superseded[store.EntityPackage] != 1 {
		t.Errorf("superseded %v", o.superseded)
	}
	if len(o.reservations) != 4 || len(o.profiles) != 2 {
		t.Errorf("left out: %d reservations, %d profiles", len(o.reservations), len(o.profiles))
	}
}

// TestUpdateOlderRefused: the guard where every update is sent from (sendUpdate): an export
// older than the label in the store is never sent, whatever path reaches it; a newer one is sent
// and its label stored.
func TestUpdateOlderRefused(t *testing.T) {
	ctx := context.Background()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	doneLabelled(t, st, store.EntityProfile, "p1", 300)
	created, _, _ := st.Get(ctx, store.EntityProfile, "p1", store.StepCreate)
	sent := 0
	update := func(context.Context, string, []byte) error { sent++; return nil }
	var problems []string
	run := func(label int64) outcome {
		problems = nil
		opt := PostOptions{Store: st, UpdateChanged: true, Log: func(string, ...any) {}}
		return updateChanged(ctx, opt, change{entity: store.EntityProfile, srcID: "p1", file: "b.xml", fileHash: "other", label: "profile",
			created: created, raw: []byte(`{"v":2}`), update: update, oxiLabel: label, issue: func(_, _, _, p string) { problems = append(problems, p) }})
	}
	if o := run(250); o != outSkipped || sent != 0 || len(problems) != 1 || problems[0] != olderProblem("profile", 250, 300, "Cp1") {
		t.Errorf("older: %s, %d sent, %v", outcomeName(o), sent, problems)
	}
	if o := run(400); o != outUpdated || sent != 1 {
		t.Errorf("newer: %s, %d sent, %v", outcomeName(o), sent, problems)
	}
	if n, _ := st.Label(ctx, store.EntityProfile, "p1"); n != 400 {
		t.Errorf("label %d", n)
	}
}
