package orchestrator

import (
	"bytes"
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	_ "time/tzdata"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/config"
	"oxi2ohip/internal/jsonout"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

const testdata = "../../../testdata"

// TestPoolBounded: acceptance check "bounded worker pool". Never more than n tasks at once,
// and every index exactly once.
func TestPoolBounded(t *testing.T) {
	for _, workers := range []int{1, 3, 16} {
		var running, peak atomic.Int32
		var mu sync.Mutex
		seen := map[int]int{}
		runPool(context.Background(), workers, 50, func(_ context.Context, i int) {
			now := running.Add(1)
			for {
				p := peak.Load()
				if now <= p || peak.CompareAndSwap(p, now) {
					break
				}
			}
			time.Sleep(2 * time.Millisecond)
			running.Add(-1)
			mu.Lock()
			seen[i]++
			mu.Unlock()
		})
		if p := peak.Load(); p > int32(workers) || p < 1 {
			t.Errorf("workers=%d: peak %d", workers, p)
		}
		if workers > 1 && peak.Load() < 2 {
			t.Errorf("workers=%d: tasks never ran in parallel", workers)
		}
		for i := 0; i < 50; i++ {
			if seen[i] != 1 {
				t.Errorf("workers=%d: index %d ran %d times", workers, i, seen[i])
			}
		}
	}
}

// options builds the settings the expected files were curated with, on the real mapping/
// folder. The Agoda agent 12963 that every sample reservation needs carries commission 18%,
// which is unmapped and left out with a warning (decisions.md, 2026-10-09).
func options(t *testing.T, workers int, st *store.Store) Options {
	t.Helper()
	set, err := mapping.Load("../../../mapping")
	if err != nil {
		t.Fatal(err)
	}
	cat, err := catalogue.Read(filepath.Join(testdata, "catalogue"))
	if err != nil {
		t.Fatal(err)
	}
	loc, err := time.LoadLocation("Asia/Bangkok")
	if err != nil {
		t.Fatal(err)
	}
	res := transform.Resolver{Mapping: set, Catalogue: cat}
	s := config.DefaultSettings()
	return Options{
		Profile: transform.ProfileOptions{Resolver: res, HotelID: "AJM", Location: loc},
		Reservation: transform.ReservationOptions{
			Resolver: res, HotelID: "AJM", Location: loc, BucketAges: s.BucketAges(),
			PseudoRoomTypes: s.PseudoRoomTypes, SkipSystemComments: s.SkipSystemComments,
		},
		Block:   transform.BlockOptions{Resolver: res, HotelID: "AJM"},
		Workers: workers,
		Store:   st,
	}
}

func sampleFiles(t *testing.T) []string {
	t.Helper()
	// The 40 profiles and 40 reservations; samples/block (phase 8d) has its own tests.
	files, _ := filepath.Glob(filepath.Join(testdata, "samples", "profile", "*.xml"))
	more, _ := filepath.Glob(filepath.Join(testdata, "samples", "reservation", "*.xml"))
	files = append(files, more...)
	if len(files) != 80 {
		t.Fatalf("%d sample files", len(files))
	}
	return files
}

// TestDryRunSamples: acceptance check of 6b on the 80 samples: profiles always before
// reservations; reservations waiting on a profile that is not migrated; bodies equal to the
// signed-off expected files; same output for any worker count; no card data written.
func TestDryRunSamples(t *testing.T) {
	ctx := context.Background()
	plan, err := BuildPlan(ctx, sampleFiles(t), options(t, 4, nil))
	if err != nil {
		t.Fatal(err)
	}

	// Counts: 40 exported profiles + 29 embedded (guests and the Agoda agent); 35 bookings
	// planned, 5 waiting on routing payee 4052972, known only by ID.
	if plan.Profiles.Planned != 69 || plan.Profiles.FromReservations != 29 || plan.Profiles.Invalid != 0 {
		t.Errorf("profiles = %+v", plan.Profiles)
	}
	if plan.Reservations.Planned != 35 || plan.Reservations.Waiting != 5 || plan.Reservations.Invalid != 0 {
		t.Errorf("reservations = %+v", plan.Reservations)
	}
	for _, w := range plan.Waiting {
		if strings.Join(w.Missing, ",") != "4052972" {
			t.Errorf("waiting %s on %v", w.SrcID, w.Missing)
		}
	}

	// Profiles before reservations, numbered 1..n without gaps.
	lastProfile, firstRes := 0, len(plan.Requests)+1
	for i, r := range plan.Requests {
		if r.Seq != i+1 {
			t.Fatalf("request %d has seq %d", i, r.Seq)
		}
		if r.Entity == store.EntityProfile {
			lastProfile = r.Seq
		} else if r.Seq < firstRes {
			firstRes = r.Seq
		}
	}
	if lastProfile >= firstRes {
		t.Errorf("a profile (seq %d) comes after a reservation (seq %d)", lastProfile, firstRes)
	}

	// Bodies are the transformers' output: equal to the signed-off expected files. A
	// reservation's routing calls come right after its create.
	routes := 0
	for i, r := range plan.Requests {
		if r.Operation == "putRoutingInstructions" {
			routes++
			if prev := plan.Requests[i-1]; prev.SrcID != r.SrcID || !strings.Contains(r.Path, "{{reservation:"+r.SrcID+"}}") {
				t.Errorf("routing request %d (%s) does not follow its reservation: %s", r.Seq, r.SrcID, r.Path)
			}
			continue
		}
		want, err := os.ReadFile(filepath.Join(testdata, "expected", r.Entity, r.SrcID+".json"))
		if os.IsNotExist(err) {
			continue // embedded profiles have no expected file
		}
		got, _ := jsonout.Marshal(r.Body)
		if !bytes.Equal(got, bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))) {
			t.Errorf("%s %s body differs from its expected file", r.Entity, r.SrcID)
		}
	}
	paths := map[string]bool{}
	for _, r := range plan.Requests {
		paths[r.Operation+" "+r.Method+" "+r.Path] = true
	}
	for _, want := range []string{"postProfile POST /crm/v1/profiles", "postCompanyProfile POST /crm/v1/companies", "postReservation POST /rsv/v1/hotels/AJM/reservations"} {
		if !paths[want] {
			t.Errorf("no %s request; got %v", want, paths)
		}
	}
}

// Same requests for 1 and 8 workers, byte for byte, and no card data or token in any file.
func TestDryRunDeterministicAndClean(t *testing.T) {
	ctx := context.Background()
	runs := t.TempDir()
	var dirs []string
	for _, w := range []int{1, 8} {
		plan, err := BuildPlan(ctx, sampleFiles(t), options(t, w, nil))
		if err != nil {
			t.Fatal(err)
		}
		s, err := WriteDryRun(plan, runs, time.Date(2026, 10, 9, 12, 0, 0, 0, time.Local))
		if err != nil {
			t.Fatal(err)
		}
		dirs = append(dirs, s.Out)
	}
	if filepath.Base(dirs[0]) != "20261009-120000" || filepath.Base(dirs[1]) != "20261009-120000-2" {
		t.Errorf("run folders %v", dirs)
	}
	if a, b := folderDigest(t, filepath.Join(dirs[0], "requests")), folderDigest(t, filepath.Join(dirs[1], "requests")); a != b {
		t.Error("requests differ between 1 and 8 workers")
	}
	// No masked card, no digits in a card field, and no Luhn-valid 13-19 digit number outside
	// the identifier fields (decisions.md: e.g. a 14-digit membership number is allowed).
	field := regexp.MustCompile(`"(\w+)": "([^"]*)"`)
	digits := regexp.MustCompile(`\d{13,19}`)
	identifiers := map[string]bool{"membershipId": true, "idNumber": true, "id": true}
	filepath.WalkDir(dirs[0], func(p string, d os.DirEntry, err error) error {
		if d.IsDir() {
			return nil
		}
		for _, m := range field.FindAllStringSubmatch(string(mustRead(t, p)), -1) {
			key, val := m[1], m[2]
			switch {
			case strings.Contains(val, "XXXX"):
				t.Errorf("%s: masked card in %s", filepath.Base(p), key)
			case strings.Contains(strings.ToLower(key), "card") && digits.MatchString(val):
				t.Errorf("%s: digits in %s", filepath.Base(p), key)
			case !identifiers[key] && luhnRun(digits.FindAllString(val, -1)):
				t.Errorf("%s: card-like number in %s", filepath.Base(p), key)
			}
		}
		return nil
	})
	if !bytes.Contains(folderBytes(t, filepath.Join(dirs[0], "requests")), []byte(`"cardNumber": "{{token:`)) {
		t.Error("no token placeholder in the reservation requests")
	}
}

// The job store is read, never changed: a done profile is skipped and its cloud ID used.
func TestDryRunReadsStoreWithoutChangingIt(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "store.db")
	s, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	j, _ := s.Enqueue(ctx, store.EntityProfile, "4052972", store.StepCreate, "x.xml", "h")
	j, _ = s.Begin(ctx, j)
	s.Done(ctx, j, "CLOUD-4052972")
	s.Close()
	before := mustRead(t, path)

	ro, err := store.OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := BuildPlan(ctx, sampleFiles(t), options(t, 4, ro))
	ro.Close()
	if err != nil {
		t.Fatal(err)
	}
	if plan.Reservations.Waiting != 0 || plan.Reservations.Planned != 40 {
		t.Errorf("payee in the store: reservations = %+v", plan.Reservations)
	}
	found := false
	for _, r := range plan.Requests {
		b, _ := jsonout.Marshal(r.Body)
		if bytes.Contains(b, []byte(`"CLOUD-4052972"`)) {
			found = true
		}
	}
	if !found {
		t.Error("cloud ID from the store not used")
	}
	// A WAL reader leaves an empty -wal file and a -shm index next to the database; the
	// database itself must be byte-identical and nothing may be pending in the WAL.
	if !bytes.Equal(mustRead(t, path), before) {
		t.Error("dry run changed the job store")
	}
	if wal := mustRead(t, path+"-wal"); len(wal) != 0 {
		t.Errorf("dry run left %d bytes in the WAL", len(wal))
	}
}

func folderDigest(t *testing.T, dir string) string {
	t.Helper()
	h := sha256.New()
	var names []string
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			names = append(names, p)
		}
		return nil
	})
	sort.Strings(names)
	for _, n := range names {
		rel, _ := filepath.Rel(dir, n)
		h.Write([]byte(rel))
		h.Write(mustRead(t, n))
	}
	return string(h.Sum(nil))
}

func folderBytes(t *testing.T, dir string) []byte {
	var all []byte
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	for _, f := range files {
		all = append(all, mustRead(t, f)...)
	}
	return all
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return b
}

// luhnRun reports whether any of the digit runs passes the Luhn check.
func luhnRun(runs []string) bool {
	for _, r := range runs {
		sum, double := 0, false
		for i := len(r) - 1; i >= 0; i-- {
			d := int(r[i] - '0')
			if double {
				if d *= 2; d > 9 {
					d -= 9
				}
			}
			sum += d
			double = !double
		}
		if sum%10 == 0 {
			return true
		}
	}
	return false
}
