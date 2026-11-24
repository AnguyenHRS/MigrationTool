package orchestrator

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
)

// TestUpdateChanged: phase 19 framework. A changed record is updated once per version; an
// unchanged file, the version already in the cloud, the setting off, an embedded profile or an
// update not built yet send nothing; a refusal fails the job, a lost answer leaves it for the
// next run, which sends it again (a whole-record PUT is idempotent).
func TestUpdateChanged(t *testing.T) {
	ctx := context.Background()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	created := store.Job{Entity: store.EntityProfile, SrcID: "p1", Step: store.StepCreate, Status: store.Done, DstID: "900", FileHash: "file-v1"}
	if err := st.Seed(ctx, store.EntityProfile, "p1", store.StepUpdate, "a.xml", bodyHash([]byte(`{"v":1}`)), "900"); err != nil {
		t.Fatal(err)
	}

	var sent []string
	var fail error
	update := func(_ context.Context, id string, raw []byte) error {
		sent = append(sent, id+" "+string(raw))
		return fail
	}
	var problems []string
	issue := func(_, _, _, p string) { problems = append(problems, p) }
	run := func(on bool, fileHash, body string, embedded bool, u updateFunc) outcome {
		problems = nil
		opt := PostOptions{Store: st, UpdateChanged: on, Log: func(string, ...any) {}}
		var raw []byte
		if body != "" {
			raw = []byte(body)
		}
		return updateChanged(ctx, opt, change{entity: store.EntityProfile, srcID: "p1", file: "b.xml", fileHash: fileHash,
			label: "profile", created: created, raw: raw, embedded: embedded, update: u, issue: issue})
	}
	said := func(text string) bool { return len(problems) == 1 && strings.Contains(problems[0], text) }

	for _, tc := range []struct {
		name      string
		on        bool
		fileHash  string
		body      string
		embedded  bool
		u         updateFunc
		want      outcome
		wantIssue string
	}{
		{"unchanged file", true, "file-v1", `{"v":2}`, false, update, outSkipped, ""},
		{"cosmetic change: same version", true, "file-v2", `{"v":1}`, false, update, outSkipped, ""},
		{"setting off", false, "file-v2", `{"v":2}`, false, update, outChanged, "setting updateChangedRecords is off"},
		{"embedded profile", true, "file-v2", `{"v":2}`, true, update, outSkipped, "never updated"},
		{"not built yet", true, "file-v2", "", false, nil, outChanged, "not built yet"},
	} {
		if o := run(tc.on, tc.fileHash, tc.body, tc.embedded, tc.u); o != tc.want || len(sent) != 0 || (tc.wantIssue == "" && len(problems) != 0) || (tc.wantIssue != "" && !said(tc.wantIssue)) {
			t.Errorf("%s: %s, %d sent, %v", tc.name, outcomeName(o), len(sent), problems)
		}
	}

	if o := run(true, "file-v2", `{"v":2}`, false, update); o != outUpdated || len(sent) != 1 || sent[0] != `900 {"v":2}` {
		t.Fatalf("changed: %s %v %v", outcomeName(o), sent, problems)
	}
	if o := run(true, "file-v3", `{"v":2}`, false, update); o != outSkipped || len(sent) != 1 {
		t.Errorf("same version again: %s, %d sent", outcomeName(o), len(sent))
	}
	fail = &ohip.HTTPError{Op: "putProfile", Status: 400, Detail: "refused"}
	if o := run(true, "file-v4", `{"v":3}`, false, update); o != outUpdateFailed || len(sent) != 2 { // phase 37c
		t.Errorf("refused: %s, %d sent", outcomeName(o), len(sent))
	}
	fail = errors.New("context deadline exceeded")
	if o := run(true, "file-v4", `{"v":3}`, false, update); o != outUnfinished || len(sent) != 3 {
		t.Errorf("lost answer: %s, %d sent", outcomeName(o), len(sent))
	}
	fail = nil
	if o := run(true, "file-v4", `{"v":3}`, false, update); o != outUpdated || len(sent) != 4 {
		t.Errorf("after the lost answer: %s, %d sent", outcomeName(o), len(sent))
	}
	if j, _, _ := st.Get(ctx, store.EntityProfile, "p1", store.StepUpdate); j.Status != store.Done || j.FileHash != bodyHash([]byte(`{"v":3}`)) {
		t.Errorf("update job %+v", j)
	}
}

// TestPostProfileVersionSeeded: a created profile records its body as the version in the
// cloud; a matched one (found in the cloud, not made by the tool) does not.
func TestPostProfileVersionSeeded(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	_, files := copySamples(t, "42467")
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	if res, _ := Post(ctx, files, postOptions(t, st, cloud)); res.Profiles.Created != 1 {
		t.Fatalf("%+v", res.Profiles)
	}
	j, ok, _ := st.Get(ctx, store.EntityProfile, "42467", store.StepUpdate)
	c, _, _ := st.Get(ctx, store.EntityProfile, "42467", store.StepCreate)
	if !ok || j.Status != store.Done || j.FileHash == "" || j.DstID != c.DstID {
		t.Errorf("version job %+v (create %+v)", j, c)
	}

	fresh := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	if res, _ := Post(ctx, files, postOptions(t, fresh, cloud)); res.Profiles.Matched != 1 {
		t.Fatalf("fresh store %+v", res.Profiles)
	}
	if _, ok, _ := fresh.Get(ctx, store.EntityProfile, "42467", store.StepUpdate); ok {
		t.Error("a matched profile must not record a version")
	}
}

// TestPostRoutingRetriedForSkippedReservation: phase 19 side fix. A routing that failed is
// tried again on the next run although the reservation itself is done and skipped.
func TestPostRoutingRetriedForSkippedReservation(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	cloud.routeErr = func(int) (error, bool) {
		return &ohip.HTTPError{Op: "putRoutingInstructions", Status: 400, Detail: "Invalid routing code"}, false
	}
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := copyReservations(t, "29525401")
	first, _ := Post(ctx, files, postOptions(t, st, cloud))
	if first.Reservations.Created != 1 || first.Routing.Failed != 1 {
		t.Fatalf("first run %+v routing %+v", first.Reservations, first.Routing)
	}
	cloud.routeErr = nil // fixed in OPERA Cloud
	again, _ := Post(ctx, files, postOptions(t, st, cloud))
	if again.Reservations.Skipped != 1 || again.Routing.Created != 1 {
		t.Errorf("re-run %+v routing %+v", again.Reservations, again.Routing)
	}
}

// TestPostReservationChanged: a reservation whose export changed after its create is skipped;
// the warning names the setting when it is off, and says the update is not built when on.
func TestPostReservationChanged(t *testing.T) {
	ctx := context.Background()
	cloud := newFakeCloud()
	st := openStore(t, filepath.Join(t.TempDir(), "store.db"))
	files := copyReservations(t, "29525401")
	if res, _ := Post(ctx, files, postOptions(t, st, cloud)); res.Reservations.Created != 1 {
		t.Fatalf("%+v", res.Reservations)
	}
	if j, ok, _ := st.Get(ctx, store.EntityReservation, "29525401", store.StepUpdate); !ok || j.Status != store.Done {
		t.Errorf("version not seeded: %+v", j)
	}
	b := string(mustRead(t, files[0]))
	if !strings.Contains(b, "<numberOfTimeUnits>") {
		t.Fatal("sample changed")
	}
	os.WriteFile(files[0], []byte(strings.Replace(b, "</Reservation>", "<!-- newer export -->\n</Reservation>", 1)), 0o644)
	// UpdateYN = No: the file is set aside before anything is read and goes to UPDATE. Yes: the
	// change is cosmetic, so the body is the version in the cloud and nothing is sent (19c).
	opt := postOptions(t, st, cloud)
	res, _ := Post(ctx, files, opt)
	if res.Changed != 1 || res.Files[files[0]] != FileUpdate || cloud.resCreates != 1 || !hasProblem(res.Problems, "moved to UPDATE") {
		t.Errorf("setting off: %+v changed %d file %s %v", res.Reservations, res.Changed, res.Files[files[0]], res.Problems)
	}
	opt.UpdateChanged = true
	res, _ = Post(ctx, files, opt)
	if res.Reservations.Skipped != 1 || res.Changed != 0 || res.Files[files[0]] == FileUpdate || len(cloud.linkBodies) != 0 || cloud.resReads != 0 {
		t.Errorf("setting on: %+v changed %d file %s puts %d reads %d", res.Reservations, res.Changed, res.Files[files[0]], len(cloud.linkBodies), cloud.resReads)
	}
}
