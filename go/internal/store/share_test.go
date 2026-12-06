package store

import (
	"context"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// shareFlags reads the share columns as store export-legacy does (LegacyRows): IsShared,
// CompleteCombineShare, HasRateAmountShare and the partners, by V5 ID.
func shareFlags(t *testing.T, st *Store) map[string]string {
	t.Helper()
	rows, err := st.LegacyRows(context.Background(), EntityReservation)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	b := func(v bool) string {
		if v {
			return "1"
		}
		return "-"
	}
	for _, r := range rows {
		got[r.SrcID] = b(r.IsShared) + b(r.CompleteCombineShare) + b(r.HasRateAmountShare) + " " + strings.Join(r.SharePartners, ",")
	}
	return got
}

// TestShareFlagsBothLegs: the share columns as the original tool fills them (phase 18a): every leg
// of a V5 share is shared, combined or not; the rated leg has the rate amount; a leg is complete
// once its combine is done, a main leg once every leg joined to it is; a requeued combine or a
// share V5 dropped no longer counts.
func TestShareFlagsBothLegs(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	create := func(src, dst string) {
		j, _ := st.Enqueue(ctx, EntityReservation, src, StepCreate, src+".xml", "h"+src)
		j, _ = st.Begin(ctx, j)
		st.Done(ctx, j, dst)
	}
	combine := func(src, main string) {
		j, _ := st.Enqueue(ctx, EntityReservation, src, StepCombineShare, src+".xml", "h"+src)
		if j.Status == Waiting {
			j, _ = st.Release(ctx, j)
		}
		j, _ = st.Begin(ctx, j)
		if _, err := st.Done(ctx, j, main); err != nil {
			t.Fatal(err)
		}
	}
	check := func(step string, want map[string]string) {
		t.Helper()
		got := shareFlags(t, st)
		for id, w := range want {
			if got[id] != w {
				t.Errorf("%s: %s = %q, want %q", step, id, got[id], w)
			}
		}
	}
	create("10", "900") // main of a pair
	create("11", "901") // its joining leg
	create("12", "902") // not a share
	create("20", "910") // main of a group of 3 (phase 18j)
	create("21", "911")
	create("22", "912")
	st.SetShareLeg(ctx, "10", []string{"11"}, true)
	st.SetShareLeg(ctx, "11", []string{"10"}, false)
	st.SetShareLeg(ctx, "12", nil, false)
	st.SetShareLeg(ctx, "20", []string{"21", "22"}, true)
	st.SetShareLeg(ctx, "21", []string{"20", "22"}, false)
	st.SetShareLeg(ctx, "22", []string{"20", "21"}, false)

	// combineShares off, or not combined yet: shared, not complete.
	check("no combine", map[string]string{"10": "1-1 11", "11": "1-- 10", "12": "--- ", "20": "1-1 21,22"})

	j, _ := st.Enqueue(ctx, EntityReservation, "11", StepCombineShare, "11.xml", "h11")
	j, _ = st.Begin(ctx, j)
	check("in flight", map[string]string{"10": "1-1 11", "11": "1-- 10"})
	if _, err := st.Done(ctx, j, "900"); err != nil {
		t.Fatal(err)
	}
	check("combined", map[string]string{"10": "111 11", "11": "11- 10", "12": "--- "})

	combine("21", "910")
	w, _ := st.Enqueue(ctx, EntityReservation, "22", StepCombineShare, "22.xml", "h22")
	st.Wait(ctx, w, []string{"reservation:20"})
	check("group, one leg waits", map[string]string{"20": "1-1 21,22", "21": "11- 20,22", "22": "1-- 20,21"})
	combine("22", "910")
	check("group combined", map[string]string{"20": "111 21,22", "21": "11- 20,22", "22": "11- 20,21"})

	// A share break puts the combine back to pending; its old dst_id no longer counts.
	if _, err := st.Requeue(ctx, EntityReservation, "11", StepCombineShare, "11.xml", "break|900", 0); err != nil {
		t.Fatal(err)
	}
	check("requeued", map[string]string{"10": "1-1 11", "11": "1-- 10"})
	combine("11", "900")

	// Phase 18k: the share was broken in OPERA Cloud; the done job is marked and no longer
	// counts, in the export and in the Reservation view (schema 11). Another main leg marks
	// nothing. Joined again, Done clears the mark.
	if ok, err := st.MarkCombineBroken(ctx, "11", "999"); ok || err != nil {
		t.Fatalf("mark with another main leg: %v %v", ok, err)
	}
	if ok, err := st.MarkCombineBroken(ctx, "11", "900"); !ok || err != nil {
		t.Fatalf("mark: %v %v", ok, err)
	}
	check("share broken", map[string]string{"10": "1-1 11", "11": "1-- 10"})
	var n int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM Reservation WHERE CompleteCombineShare = 1 AND SrcId IN ('10', '11')`).Scan(&n); err != nil || n != 0 {
		t.Errorf("Reservation view: %d legs complete, %v", n, err)
	}
	if j, _, _ := st.Get(ctx, EntityReservation, "11", StepCombineShare); !j.ShareBroken() {
		t.Fatalf("job not marked: %+v", j)
	}
	j, _, _ = st.Get(ctx, EntityReservation, "11", StepCombineShare)
	j, _ = st.Reopen(ctx, j, "shared again")
	j, _ = st.Begin(ctx, j)
	if j, err = st.Done(ctx, j, "900"); err != nil || j.Mark != "" {
		t.Fatalf("joined again: %+v %v", j, err)
	}
	check("joined again", map[string]string{"10": "111 11", "11": "11- 10"})

	// V5 has no share any more: the post removes the legs; the done job no longer counts.
	st.SetShareLeg(ctx, "10", nil, false)
	st.SetShareLeg(ctx, "11", nil, false)
	check("share dropped", map[string]string{"10": "--- ", "11": "--- "})
}

// TestShareLegsFromJobs: a store of version 9 has no share legs; read-only it gives those of its
// combined shares, and the upgrade to version 10 records them.
func TestShareLegsFromJobs(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "store.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for src, dst := range map[string]string{"10": "900", "11": "901", "12": "902", "20": "910", "21": "911", "22": "912"} {
		j, _ := st.Enqueue(ctx, EntityReservation, src, StepCreate, src+".xml", "h"+src)
		j, _ = st.Begin(ctx, j)
		st.Done(ctx, j, dst)
	}
	for src, main := range map[string]string{"11": "900", "21": "910", "22": "910"} {
		j, _ := st.Enqueue(ctx, EntityReservation, src, StepCombineShare, src+".xml", "h"+src)
		j, _ = st.Begin(ctx, j)
		st.Done(ctx, j, main)
	}
	for _, q := range []string{`DROP TABLE share_legs`, `PRAGMA user_version = 9`} {
		if _, err := st.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	st.Close()

	want := map[string]string{"10": "111 11", "11": "11- 10", "12": "--- ", "20": "111 21,22", "21": "11- 20,22", "22": "11- 20,21"}
	norm := func(got map[string]string) map[string]string {
		for id, v := range got { // group_concat has no order
			if i := strings.Index(v, " "); i >= 0 {
				p := strings.Split(v[i+1:], ",")
				if len(p) == 2 && p[0] > p[1] {
					p[0], p[1] = p[1], p[0]
				}
				got[id] = v[:i+1] + strings.Join(p, ",")
			}
		}
		return got
	}
	ro, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := norm(shareFlags(t, ro)); !reflect.DeepEqual(got, want) {
		t.Errorf("read-only v9 %v", got)
	}
	// Share tracking (37i) reads the same derived rows: the main leg rated, the joining legs not.
	if got := legRows(t, ro); !reflect.DeepEqual(got, map[string]string{"10": "1 11", "11": "0 10", "20": "1 21,22", "21": "0 20,22", "22": "0 20,21"}) {
		t.Errorf("read-only v9 share leg rows %v", got)
	}
	ro.Close()

	st, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if got := norm(shareFlags(t, st)); !reflect.DeepEqual(got, want) {
		t.Errorf("upgraded %v", got)
	}
	legs, err := st.ShareLegs(ctx)
	if err != nil || len(legs) != 5 {
		t.Errorf("share legs %v %v", legs, err)
	}
}

// legRows reads ShareLegRows as "rated partners" by V5 ID, the partners sorted.
func legRows(t *testing.T, st *Store) map[string]string {
	t.Helper()
	rows, err := st.ShareLegRows(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range rows {
		p := append([]string(nil), r.Partners...)
		sort.Strings(p)
		rated := "0"
		if r.Rated {
			rated = "1"
		}
		got[r.SrcID] = rated + " " + strings.Join(p, ",")
	}
	return got
}

// TestShareLegRows: the records SetShareLeg writes, partners and rate flag as given.
func TestShareLegRows(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	st.SetShareLeg(ctx, "10", []string{"12", "11"}, true)
	st.SetShareLeg(ctx, "11", []string{"10", "12"}, false)
	st.SetShareLeg(ctx, "12", []string{"10", "11"}, false)
	st.SetShareLeg(ctx, "12", nil, false) // V5 dropped the share of 12
	want := map[string]string{"10": "1 11,12", "11": "0 10,12"}
	if got := legRows(t, st); !reflect.DeepEqual(got, want) {
		t.Errorf("share leg rows %v", got)
	}
}

// TestJoinedTo (phase 58b): the legs joined to a main leg's cloud reservation are its done
// combine jobs with that dst_id; another main leg's, an open one and a broken one are not.
func TestJoinedTo(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	combine := func(src, dst string, done bool) {
		j, err := st.Enqueue(ctx, EntityReservation, src, StepCombineShare, src+".xml", "h"+src)
		if err != nil {
			t.Fatal(err)
		}
		if done {
			j, _ = st.Begin(ctx, j)
			if _, err := st.Done(ctx, j, dst); err != nil {
				t.Fatal(err)
			}
		}
	}
	combine("12", "900", true)
	combine("11", "900", true)
	combine("13", "900", true)
	combine("14", "900", false)
	combine("21", "910", true)
	if ok, err := st.MarkCombineBroken(ctx, "13", "900"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	jobs, err := st.JoinedTo(ctx, "900")
	var got []string
	for _, j := range jobs {
		got = append(got, j.SrcID)
	}
	if err != nil || strings.Join(got, ",") != "11,12" {
		t.Errorf("joined to 900: %v %v", got, err)
	}
	if jobs, err := st.JoinedTo(ctx, ""); len(jobs) != 0 || err != nil {
		t.Errorf("no cloud ID: %v %v", jobs, err)
	}
}
