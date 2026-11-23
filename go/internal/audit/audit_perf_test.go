//go:build perf

package audit

// Phase 33a: what keeping every sent body costs as audit.db grows. Offline only: synthetic
// entries built from the masked golden bodies in testdata/expected, no hotel data, no OHIP.
//
//	go test -tags perf -run TestAuditGrowth -v -timeout 3h ./internal/audit
//
// Knobs (environment): PERF_PROFILES (default 300000) and PERF_RESERVATIONS (default 20000)
// records per migration; PERF_AUDIT_SIZES (rows at which to measure, default
// "0,migration,2000000,5000000"; "migration" = the rows of one migration); PERF_WORKERS
// (default "4,8,12"); PERF_LATENCY (per OHIP call in the modelled post, default 150ms);
// PERF_WINDOW (length of each modelled post, default 15s); PERF_AUDIT_DIR (where audit.db
// is grown, default a temp folder); PERF_OUT (file for the result table).

import (
	"context"
	"database/sql"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func envInt(t *testing.T, name string, def int) int {
	if v := os.Getenv(name); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return n
	}
	return def
}

func envList(name, def string) []string {
	v := os.Getenv(name)
	if v == "" {
		v = def
	}
	return strings.Split(v, ",")
}

// goldenPool reads the masked expected bodies of one kind.
func goldenPool(t *testing.T, kind string) [][]byte {
	files, _ := filepath.Glob(filepath.Join("..", "..", "..", "testdata", "expected", kind, "*.json"))
	var out [][]byte
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err == nil && len(b) > 0 {
			out = append(out, b)
		}
	}
	if len(out) == 0 {
		t.Fatalf("no golden %s bodies", kind)
	}
	return out
}

// migration produces the entries of one migration: per profile a create, the V5 ID keyword
// PUT and, for one in three, preferences; per reservation a create, folio routing for one in
// two and fixed charges for one in five (the call mix of the 32i fake).
type migration struct {
	profiles, reservations [][]byte
	np, nr                 int
}

func (m migration) each(run string, offset int, fn func(Entry)) {
	at := time.Now().UTC()
	mk := func(entity, id, step, op, method string, body []byte) Entry {
		return Entry{CallID: fmt.Sprintf("c-%s-%s-%s", entity, id, step), Run: run, Entity: entity, SrcID: id,
			Step: step, Operation: op, Method: method, Path: "/x/" + id, HTTPStatus: 201, DstID: "9" + id, SentAt: at, Body: body}
	}
	for i := 0; i < m.np; i++ {
		id := strconv.Itoa(offset + i)
		// The ID inside the body keeps each body distinct, as real ones are.
		body := append([]byte(`{"v5":"`+id+`",`), m.profiles[i%len(m.profiles)][1:]...)
		fn(mk("profile", id, "create", "postProfile", "POST", body))
		fn(mk("profile", id, "keywords", "putProfile", "PUT", []byte(`{"profileDetails":{"keywords":{"keyword":[{"type":"V5ID","keyword":"`+id+`"}]}},"profileIdList":[{"id":"9`+id+`","type":"Profile"}]}`)))
		if i%3 == 0 {
			fn(mk("profile", id, "preferences", "postPreference", "POST", []byte(`{"preferences":{"preference":[{"preferenceType":"FLOOR","preferenceValue":"HIGH"},{"preferenceType":"NEWSPAPER","preferenceValue":"ST"}]},"hotelId":"HRSSG","profileId":"9`+id+`"}`)))
		}
	}
	for i := 0; i < m.nr; i++ {
		id := strconv.Itoa(offset + 5_000_000 + i)
		body := append([]byte(`{"v5":"`+id+`",`), m.reservations[i%len(m.reservations)][1:]...)
		fn(mk("reservation", id, "create", "postReservation", "POST", body))
		if i%2 == 0 {
			fn(mk("reservation", id, "routing", "putRoutingInstructions", "PUT", []byte(`{"routingInstructions":{"folioWindowNo":2,"payeeInfo":{"profileId":"9`+id+`"},"transactionCodes":["1000","1010","2000"],"duration":{"startDate":"2026-12-01","endDate":"2026-12-04"}}}`)))
		}
		if i%5 == 0 {
			fn(mk("reservation", id, "fixedCharges", "postFixedCharges", "POST", []byte(`{"fixedChargesDetails":{"fixedCharge":[{"transactionCode":"5010","amount":{"amount":25,"currencyCode":"SGD"},"frequency":"Daily","beginDate":"2026-12-01","endDate":"2026-12-04","quantity":1}]}}`)))
		}
	}
}

func (m migration) rows() int {
	return m.np + m.np + (m.np+2)/3 + m.nr + (m.nr+1)/2 + (m.nr+4)/5
}

func pct(ds []time.Duration, p float64) time.Duration {
	if len(ds) == 0 {
		return 0
	}
	s := append([]time.Duration(nil), ds...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	return s[int(float64(len(s)-1)*p)]
}

func fileMB(path string) float64 {
	var total int64
	for _, s := range []string{"", "-wal"} {
		if fi, err := os.Stat(path + s); err == nil {
			total += fi.Size()
		}
	}
	return float64(total) / 1e6
}

// modelPost runs workers that each wait latency per call (the OHIP answer) and then hand the
// body to the audit writer, as the post will; it returns calls per minute.
func modelPost(w *Writer, perRow *DB, workers int, latency, window time.Duration, m migration) float64 {
	var calls atomic.Int64
	stop := time.Now().Add(window)
	var wg sync.WaitGroup
	for k := 0; k < workers; k++ {
		wg.Add(1)
		go func(k int) {
			defer wg.Done()
			n := 0
			for time.Now().Before(stop) {
				time.Sleep(latency)
				n++
				id := fmt.Sprintf("model-%d-%d-%d", k, n, time.Now().UnixNano())
				e := Entry{Run: "model", Entity: "profile", SrcID: id, Step: "create", Method: "POST", Path: "/p",
					HTTPStatus: 201, SentAt: time.Now(), Body: m.profiles[n%len(m.profiles)]}
				switch {
				case w != nil:
					w.Add(e)
				case perRow != nil:
					perRow.insert(context.Background(), []prepared{{entry: e, hash: BodyHash(e.Body), blob: compress(e.Body)}})
				}
				calls.Add(1)
			}
		}(k)
	}
	wg.Wait()
	return float64(calls.Load()) / window.Minutes()
}

// storeCommits measures single-row commits on a job-store-shaped file (synchronous FULL, as
// store.db), optionally while a flood of audit inserts runs beside it.
func storeCommits(t *testing.T, dir string, flood func(stop <-chan struct{})) (p50, p99 time.Duration) {
	path := filepath.Join(dir, "store-shaped.db")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	db.Exec(`CREATE TABLE IF NOT EXISTS jobs (id INTEGER PRIMARY KEY, status TEXT, attempt INTEGER, updated_at TEXT)`)
	db.Exec(`INSERT INTO jobs (id, status, attempt, updated_at) WITH RECURSIVE n(v) AS (SELECT 1 UNION ALL SELECT v + 1 FROM n WHERE v < 20000) SELECT v, 'done', 0, '' FROM n WHERE NOT EXISTS (SELECT 1 FROM jobs)`)
	var stop chan struct{}
	var wg sync.WaitGroup
	if flood != nil {
		stop = make(chan struct{})
		wg.Add(1)
		go func() { defer wg.Done(); flood(stop) }()
		time.Sleep(200 * time.Millisecond)
	}
	var ds []time.Duration
	for i := 0; i < 500; i++ {
		t0 := time.Now()
		if _, err := db.Exec(`UPDATE jobs SET attempt = attempt + 1, updated_at = ? WHERE id = ?`, time.Now().String(), 1+i*37%20000); err != nil {
			t.Fatal(err)
		}
		ds = append(ds, time.Since(t0))
	}
	if stop != nil {
		close(stop)
		wg.Wait()
	}
	return pct(ds, 0.5), pct(ds, 0.99)
}

func TestAuditGrowth(t *testing.T) {
	m := migration{
		profiles:     goldenPool(t, "profile"),
		reservations: goldenPool(t, "reservation"),
		np:           envInt(t, "PERF_PROFILES", 300000),
		nr:           envInt(t, "PERF_RESERVATIONS", 20000),
	}
	latency, err := time.ParseDuration(envList("PERF_LATENCY", "150ms")[0])
	if err != nil {
		t.Fatal(err)
	}
	window, err := time.ParseDuration(envList("PERF_WINDOW", "15s")[0])
	if err != nil {
		t.Fatal(err)
	}
	var workers []int
	for _, s := range envList("PERF_WORKERS", "4,8,12") {
		n, _ := strconv.Atoi(s)
		workers = append(workers, n)
	}
	var sizes []int
	for _, s := range envList("PERF_AUDIT_SIZES", "0,migration,2000000,5000000") {
		if s == "migration" {
			sizes = append(sizes, m.rows())
			continue
		}
		n, _ := strconv.Atoi(s)
		sizes = append(sizes, n)
	}
	dir := os.Getenv("PERF_AUDIT_DIR")
	if dir == "" {
		dir = t.TempDir()
	} else {
		os.RemoveAll(filepath.Join(dir, FileName))
		os.MkdirAll(dir, 0o755)
	}
	path := filepath.Join(dir, FileName)
	ctx := context.Background()

	var out strings.Builder
	say := func(format string, a ...any) {
		line := fmt.Sprintf(format, a...)
		t.Log(line)
		out.WriteString(line + "\n")
	}
	var pb, rb int
	for _, b := range m.profiles {
		pb += len(b)
	}
	for _, b := range m.reservations {
		rb += len(b)
	}
	say("migration: %d profiles + %d reservations = %d bodies; golden profile %d B, reservation %d B on average; latency %s, window %s",
		m.np, m.nr, m.rows(), pb/len(m.profiles), rb/len(m.reservations), latency, window)

	// The store's commits before any audit.db exists.
	s50, s99 := storeCommits(t, dir, nil)
	say("store commits, no audit: p50 %s p99 %s", s50.Round(time.Microsecond), s99.Round(time.Microsecond))

	grow, _, err := Open(path, "perf-store", SyncNormal)
	if err != nil {
		t.Fatal(err)
	}
	grown := 0
	migrations := 0
	for _, target := range sizes {
		// Grow with whole migrations (a run each), cut at the target.
		t0 := time.Now()
		before := grown
		for grown < target {
			run := fmt.Sprintf("migration-%d", migrations)
			grow.StartRun(ctx, run, "maphash")
			w := NewWriter(grow, WriterOptions{Batch: 2000, Flush: time.Second, Queue: 20000})
			stopAt := target - grown
			n := 0
			// Eight producers, as the post's workers: Add scrubs and compresses on the caller.
			feed := make(chan Entry, 1024)
			var pw sync.WaitGroup
			for k := 0; k < 8; k++ {
				pw.Add(1)
				go func() {
					defer pw.Done()
					for e := range feed {
						w.Add(e)
					}
				}()
			}
			m.each(run, migrations*10_000_000, func(e Entry) {
				if n < stopAt {
					feed <- e
					n++
				}
			})
			close(feed)
			pw.Wait()
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			grown += n
			migrations++
		}
		grow.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
		if grown > before {
			el := time.Since(t0)
			say("\n== audit.db at %d rows (%.0f MB); grown %d rows in %s (%.0f rows/s with a writer)", grown, fileMB(path),
				grown-before, el.Round(time.Second), float64(grown-before)/el.Seconds())
		} else {
			say("\n== audit.db at %d rows (%.0f MB)", grown, fileMB(path))
		}

		// 1. Insert cost per body: per-row commits (FULL, NORMAL) and the batched writer's Add.
		for _, sync := range []Sync{SyncFull, SyncNormal} {
			db, _, err := Open(path, "perf-store", sync)
			if err != nil {
				t.Fatal(err)
			}
			var ds []time.Duration
			for i := 0; i < 1000; i++ {
				e := Entry{Run: "probe", Entity: "profile", SrcID: fmt.Sprintf("probe-%s-%d-%d", sync, grown, i), Step: "create",
					Method: "POST", Path: "/p", HTTPStatus: 201, SentAt: time.Now(), Body: m.profiles[i%len(m.profiles)]}
				t0 := time.Now()
				if err := db.insert(ctx, []prepared{{entry: e, hash: BodyHash(e.Body), blob: compress(e.Body)}}); err != nil {
					t.Fatal(err)
				}
				ds = append(ds, time.Since(t0))
			}
			db.Close()
			say("  per-row commit %-6s p50 %8s  p99 %8s", sync, pct(ds, .5).Round(time.Microsecond), pct(ds, .99).Round(time.Microsecond))
		}
		{
			db, _, _ := Open(path, "perf-store", SyncFull)
			w := NewWriter(db, WriterOptions{})
			var ds []time.Duration
			for i := 0; i < 5000; i++ {
				e := Entry{Run: "probe", Entity: "reservation", SrcID: fmt.Sprintf("probe-b-%d-%d", grown, i), Step: "create",
					Method: "POST", Path: "/r", HTTPStatus: 201, SentAt: time.Now(), Body: m.reservations[i%len(m.reservations)]}
				t0 := time.Now()
				w.Add(e)
				ds = append(ds, time.Since(t0))
			}
			t0 := time.Now()
			w.Close()
			drain := time.Since(t0)
			db.Close()
			say("  batched Add (FULL, 256/commit, reservation bodies): p50 %s  p99 %s  (drain of the queue %s)",
				pct(ds, .5).Round(time.Microsecond), pct(ds, .99).Round(time.Microsecond), drain.Round(time.Millisecond))
		}

		// 2. Modelled post: calls per minute with audit off, batched, per row.
		for _, n := range workers {
			off := modelPost(nil, nil, n, latency, window, m)
			db, _, _ := Open(path, "perf-store", SyncFull)
			w := NewWriter(db, WriterOptions{})
			batched := modelPost(w, nil, n, latency, window, m)
			w.Close()
			perRow := modelPost(nil, db, n, latency, window, m)
			db.Close()
			say("  modelled post, %2d workers: off %6.0f calls/min, batched %6.0f (%+.1f%%), per-row FULL %6.0f (%+.1f%%)",
				n, off, batched, 100*(batched-off)/off, perRow, 100*(perRow-off)/off)
		}

		// 3. Store commits while the audit writer runs beside them: at the rate of a post with
		// 12 workers (80 bodies/s) and as fast as it can (a worst case no post reaches).
		for _, rate := range []int{80, 0} {
			db, _, _ := Open(path, "perf-store", SyncFull)
			var flooded atomic.Int64
			f50, f99 := storeCommits(t, dir, func(stop <-chan struct{}) {
				w := NewWriter(db, WriterOptions{})
				for i := 0; ; i++ {
					select {
					case <-stop:
						w.Close()
						return
					default:
					}
					if rate > 0 {
						time.Sleep(time.Second / time.Duration(rate))
					}
					w.Add(Entry{Run: "flood", Entity: "profile", SrcID: fmt.Sprintf("flood-%d-%d-%d", grown, rate, i), Step: "create",
						Method: "POST", Path: "/p", HTTPStatus: 201, SentAt: time.Now(), Body: m.profiles[i%len(m.profiles)]})
					flooded.Add(1)
				}
			})
			db.Close()
			what := "at 80 bodies/s"
			if rate == 0 {
				what = "flat out"
			}
			say("  store commits, audit writer %-14s (%6d bodies meanwhile): p50 %s p99 %s  (no audit: p50 %s p99 %s)",
				what, flooded.Load(), f50.Round(time.Microsecond), f99.Round(time.Microsecond), s50.Round(time.Microsecond), s99.Round(time.Microsecond))
		}

		// 4. Read side.
		rd, err := OpenReadOnly(path)
		if err != nil {
			t.Fatal(err)
		}
		if grown > 0 {
			r := rand.New(rand.NewSource(int64(grown)))
			var ds []time.Duration
			for i := 0; i < 1000; i++ {
				mig := r.Intn(max(1, migrations))
				var id string
				if i%2 == 0 {
					id = strconv.Itoa(mig*10_000_000 + r.Intn(m.np))
				} else {
					id = strconv.Itoa(mig*10_000_000 + 5_000_000 + r.Intn(max(1, m.nr)))
				}
				entity := "profile"
				if i%2 == 1 {
					entity = "reservation"
				}
				t0 := time.Now()
				rd.Rows(ctx, Filter{Entity: entity, SrcID: id}, func(Row) error { return nil })
				ds = append(ds, time.Since(t0))
			}
			say("  one record's history (with bodies): p50 %s p99 %s", pct(ds, .5).Round(time.Microsecond), pct(ds, .99).Round(time.Microsecond))

			// One run's reservations exported to files (the audit report of 33c).
			exp := filepath.Join(dir, "export")
			os.RemoveAll(exp)
			os.MkdirAll(exp, 0o755)
			t0 := time.Now()
			files := 0
			rd.Rows(ctx, Filter{Run: "migration-0", Entity: "reservation"}, func(r Row) error {
				files++
				return os.WriteFile(filepath.Join(exp, fmt.Sprintf("%d-%s-%s-%s.json", r.Seq, r.Entity, r.SrcID, r.Operation)), r.Body, 0o644)
			})
			say("  export one run's reservations: %d files in %s", files, time.Since(t0).Round(time.Millisecond))
			os.RemoveAll(exp)
			if grown <= m.rows()+10000 {
				t0 = time.Now()
				n := 0
				var bytes int64
				rd.Rows(ctx, Filter{}, func(r Row) error { n++; bytes += int64(len(r.Body)); return nil })
				say("  read every row (one migration + probes): %d rows, %.0f MB uncompressed, in %s", n, float64(bytes)/1e6, time.Since(t0).Round(time.Millisecond))
			}
		}
		t0 = time.Now()
		if err := rd.QuickCheck(ctx); err != nil {
			t.Fatal(err)
		}
		say("  quick_check of audit.db: %s", time.Since(t0).Round(time.Millisecond))
		rd.db.Close()
	}
	grow.Close()
	if p := os.Getenv("PERF_OUT"); p != "" {
		os.WriteFile(p, []byte(out.String()), 0o644)
	}
}

// TestAuditStoreBeside measures store commits with and without the audit writer beside them,
// interleaved on an audit.db grown earlier (PERF_AUDIT_DIR), so both sides see the same disk
// state (a single baseline at the start missed the write-back after growing the file).
//
//	PERF_AUDIT_DIR=<folder of a grown audit.db> go test -tags perf -run TestAuditStoreBeside -v ./internal/audit
func TestAuditStoreBeside(t *testing.T) {
	dir := os.Getenv("PERF_AUDIT_DIR")
	path := filepath.Join(dir, FileName)
	if dir == "" {
		t.Skip("PERF_AUDIT_DIR not set")
	}
	if _, err := os.Stat(path); err != nil {
		t.Skip("no grown audit.db in PERF_AUDIT_DIR")
	}
	profiles := goldenPool(t, "profile")
	db, _, err := Open(path, "perf-store", SyncFull)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	n, _ := db.Count(context.Background())
	t.Logf("audit.db: %d rows, %.0f MB", n, fileMB(path))
	flood := func(rate int) func(stop <-chan struct{}) {
		return func(stop <-chan struct{}) {
			w := NewWriter(db, WriterOptions{})
			for i := 0; ; i++ {
				select {
				case <-stop:
					w.Close()
					return
				default:
				}
				if rate > 0 {
					time.Sleep(time.Second / time.Duration(rate))
				}
				w.Add(Entry{Run: "beside", Entity: "profile", SrcID: fmt.Sprintf("beside-%d-%d-%d", rate, i, time.Now().UnixNano()),
					Step: "create", Method: "POST", Path: "/p", HTTPStatus: 201, SentAt: time.Now(), Body: profiles[i%len(profiles)]})
			}
		}
	}
	for round := 1; round <= 3; round++ {
		a50, a99 := storeCommits(t, dir, nil)
		b50, b99 := storeCommits(t, dir, flood(80))
		c50, c99 := storeCommits(t, dir, flood(0))
		t.Logf("round %d: no audit p50 %s p99 %s | audit 80/s p50 %s p99 %s | audit flat out p50 %s p99 %s", round,
			a50.Round(time.Microsecond), a99.Round(time.Microsecond), b50.Round(time.Microsecond), b99.Round(time.Microsecond),
			c50.Round(time.Microsecond), c99.Round(time.Microsecond))
	}
}
