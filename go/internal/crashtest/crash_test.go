//go:build crashtest

package crashtest

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"oxi2ohip/internal/cli"
	"oxi2ohip/internal/crashpoint"
	"oxi2ohip/internal/store"

	_ "modernc.org/sqlite"
)

// Child process environment (the parent re-runs this test binary, as the store's kill test
// does: no built exe).
const (
	envChild = "CRASHTEST_CHILD"
	envCA    = "CRASHTEST_CA"
	envAddr  = "CRASHTEST_ADDR"
	envArgs  = "CRASHTEST_ARGS"
)

func TestMain(m *testing.M) {
	if os.Getenv(envChild) == "1" {
		os.Exit(child())
	}
	os.Exit(m.Run())
}

// child is the CLI's main with the crashtest seam: `post` against the fake.
func child() int {
	caPEM, err := os.ReadFile(os.Getenv(envCA))
	if err == nil {
		err = cli.CrashTestSetup(caPEM, os.Getenv(envAddr))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "crashtest child:", err)
		return 3
	}
	var args []string
	if err := json.Unmarshal([]byte(os.Getenv(envArgs)), &args); err != nil {
		fmt.Fprintln(os.Stderr, "crashtest child:", err)
		return 3
	}
	ctx, release := cli.WithSignals(context.Background(), make(chan os.Signal), os.Stderr)
	defer release()
	return cli.Run(ctx, args, os.Stdout, os.Stderr)
}

// The input: a company with its AR account (an extra step after the create), guests, and a
// reservation with its two profiles and its routing. Masked samples, copied read-only.
var (
	profileFiles     = []string{"11214", "49463", "11219", "15464", "15468", "15470", "15472"}
	reservationFiles = []string{"29525401"}
)

const token = "tok_crash_5e4d3c2b1a"

// world is one hotel folder: export, settings, .env, store, and the fake OPERA Cloud.
type world struct {
	t        *testing.T
	dir, in  string
	store    string
	fake     *fakeOHIP
	ca, addr string
	env      string
	tokens   string
	mapping  string
	catalog  string
}

func newWorld(t *testing.T) *world {
	t.Helper()
	srv, fake := newFakeOHIP(t)
	w := &world{t: t, dir: t.TempDir(), fake: fake, addr: srv.Listener.Addr().String()}
	w.in = filepath.Join(w.dir, "in")
	must(t, os.MkdirAll(w.in, 0o755))
	for _, id := range profileFiles {
		copyFile(t, filepath.Join("..", "..", "..", "testdata", "samples", "profile", id+".xml"), filepath.Join(w.in, id+".xml"))
	}
	for _, id := range reservationFiles {
		copyFile(t, filepath.Join("..", "..", "..", "testdata", "samples", "reservation", id+".xml"), filepath.Join(w.in, id+".xml"))
	}
	w.ca = filepath.Join(w.dir, "ca.pem")
	must(t, os.WriteFile(w.ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600))
	// A UAT-shaped host that never resolves: the seam dials the fake whatever the host, so no
	// production switch is needed (CLAUDE.md rule 10) and nothing can reach a real OPERA Cloud.
	w.env = filepath.Join(w.dir, ".env")
	must(t, os.WriteFile(w.env, []byte("OHIP_URL=https://crashtest.oc-test.com\nOHIP_CLIENT_ID=client\nOHIP_CLIENT_SECRET=crash-secret\n"+
		"OHIP_APP_KEY=appkey\nOHIP_ENTERPRISE_ID=ENT123\nOHIP_HOTEL_ID=AJM\n"), 0o600))
	w.tokens = filepath.Join(w.dir, "tokens.csv")
	must(t, os.WriteFile(w.tokens, []byte("reservationId,last4,expiry,token\n29525401,1799,2027-12,"+token+"\n"), 0o600))
	w.store = filepath.Join(w.dir, "runs", "store.db")
	w.mapping = abs(t, filepath.Join("..", "..", "..", "mapping"))
	w.catalog = abs(t, filepath.Join("..", "..", "..", "testdata", "catalogue"))
	return w
}

// childRun is one `post` in a child process.
type childRun struct {
	exit           int
	stdout, stderr string
	killed         bool // the fake killed it
}

// post runs `post` in a child: crash and fail set the crash points (crashpoint env), kill the
// fake's kill point; workers and limit go to the settings and the command line.
func (w *world) post(crash, fail string, kill *killAt, workers, limit int) childRun {
	t := w.t
	t.Helper()
	settings := filepath.Join(w.dir, "settings.json")
	must(t, os.WriteFile(settings, []byte(fmt.Sprintf(`{"hotelTimeZone": "Asia/Bangkok", "defaultLanguage": "E", "workers": %d}`, workers)), 0o644))
	args := []string{"--env", w.env, "--settings", settings, "--store", w.store, "--tokens", w.tokens,
		"--mapping", w.mapping, "--catalogue", w.catalog, "post"}
	if limit > 0 {
		args = append(args, "--limit", strconv.Itoa(limit))
	}
	args = append(args, w.in)
	rawArgs, _ := json.Marshal(args)
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Dir = w.dir
	cmd.Env = append(os.Environ(), envChild+"=1", envCA+"="+w.ca, envAddr+"="+w.addr, envArgs+"="+string(rawArgs),
		"OXI2OHIP_CRASH_AT="+crash, "OXI2OHIP_STORE_FAIL="+fail,
		store.StateDirEnv+"="+filepath.Join(w.dir, "state")) // the hotel records of this world only (phase 32m)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	must(t, cmd.Start())
	exited := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(exited)
	}()
	var once sync.Once
	w.fake.arm(kill, func() {
		once.Do(func() { cmd.Process.Kill() })
		select {
		case <-exited:
		case <-time.After(30 * time.Second):
		}
	})
	select {
	case <-exited:
	case <-time.After(3 * time.Minute):
		cmd.Process.Kill()
		<-exited
		t.Fatalf("child did not end in 3 minutes; stderr %s", stderr.String())
	}
	_ = waitErr
	w.fake.mu.Lock()
	killed := w.fake.killed
	w.fake.mu.Unlock()
	w.fake.arm(nil, nil)
	return childRun{exit: cmd.ProcessState.ExitCode(), stdout: stdout.String(), stderr: stderr.String(), killed: killed}
}

// storeFacts reads the store after a run (read-only).
type storeFacts struct {
	quickCheck string
	inflight   []string
	writeRows  map[string]int // "METHOD path" -> HttpRequest rows (any answer)
	pending    int            // write rows still at HttpResponseCode -1
}

func (w *world) facts() storeFacts {
	t := w.t
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(w.store)+"?mode=ro")
	must(t, err)
	defer db.Close()
	f := storeFacts{writeRows: map[string]int{}}
	must(t, db.QueryRow(`PRAGMA quick_check`).Scan(&f.quickCheck))
	rows, err := db.Query(`SELECT entity || ' ' || src_id || ' ' || step FROM jobs WHERE status = 'inflight'`)
	must(t, err)
	for rows.Next() {
		var s string
		rows.Scan(&s)
		f.inflight = append(f.inflight, s)
	}
	rows.Close()
	rows, err = db.Query(`SELECT RequestMethod, EndPoint, HttpResponseCode FROM HttpRequest WHERE RequestMethod <> 'GET'`)
	must(t, err)
	for rows.Next() {
		var m, p string
		var code int
		rows.Scan(&m, &p, &code)
		f.writeRows[m+" "+p]++
		if code == -1 {
			f.pending++
		}
	}
	rows.Close()
	return f
}

// TestCrashMatrix: `post` killed at each fixed point, then run again to the end, ends with
// exactly what a run that was never killed creates: one create per record, nothing inflight,
// a sound store, and an HttpRequest row for every write OPERA Cloud received.
func TestCrashMatrix(t *testing.T) {
	// The reference: the same input posted once without a kill.
	ref := newWorld(t)
	base := ref.post("", "", nil, 1, 0)
	if base.exit != 0 {
		t.Fatalf("reference run exit %d; stderr %s", base.exit, base.stderr)
	}
	want := ref.fake.state()
	if want.Profiles == 0 || want.Accounts == 0 || want.Reservations == 0 || want.Routings == 0 {
		t.Fatalf("reference run created %+v: the input must reach every kind; stderr %s", want, base.stderr)
	}
	ref.check("reference", want)
	t.Logf("reference: %+v, %d writes", want, len(ref.fake.writeLog()))

	cases := []struct {
		name        string
		crash, fail string
		kill        *killAt
		workers     int
		limit       int
		after       func(w *world, first childRun)
	}{
		{name: "before send", crash: "before-send#3", workers: 1, after: func(w *world, first childRun) {
			if f := w.facts(); f.pending == 0 {
				w.t.Error("no HttpRequest row at -1 for the write killed before it was sent")
			}
		}},
		{name: "created, killed before the reply", kill: &killAt{match: "POST /crm/v1/", nth: 2, afterStore: true}, workers: 1},
		{name: "reservation created, killed before the reply", kill: &killAt{match: "POST /rsv/", nth: 1, afterStore: true}, workers: 1},
		{name: "after the reply, before Done", crash: "before-done#2", workers: 1},
		{name: "during an extra step (AR account)", kill: &killAt{match: "POST /ars/", nth: 1, afterStore: true}, workers: 1},
		{name: "during WritePost", crash: "write-post", workers: 1, after: func(w *world, first childRun) {
			if !hasRunWithout(w, "summary.json") {
				w.t.Error("the killed run has a summary.json: the kill came after WritePost")
			}
		}},
		{name: "workers 4, limit above workers", kill: &killAt{match: "POST /crm/v1/", nth: 3, afterStore: true}, workers: 4, limit: 6},
		{name: "store unwritable after a reply", fail: "before-done#2", workers: 1, after: func(w *world, first childRun) {
			if !hasRunWith(w, "results.jsonl") {
				w.t.Error("results.jsonl missing in the run folder")
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			first := w.post(c.crash, c.fail, c.kill, c.workers, c.limit)
			switch {
			case c.kill != nil && !first.killed:
				t.Fatalf("the fake never reached its kill point; exit %d; stderr %s", first.exit, first.stderr)
			case c.crash != "" && first.exit != crashpoint.ExitCode:
				t.Fatalf("exit %d, want %d (crash point %s); stderr %s", first.exit, crashpoint.ExitCode, c.crash, first.stderr)
			}
			t.Logf("killed run: exit %d, killed by the fake %v, cloud %+v, %d writes", first.exit, first.killed, w.fake.state(), len(w.fake.writeLog()))
			if c.after != nil {
				c.after(w, first)
			}
			killed := w.runNames()
			if c.workers == 1 {
				w.checkRecordLines(killed)
			}
			again := w.post("", "", nil, c.workers, 0)
			if again.exit != 0 {
				t.Fatalf("re-run exit %d; stderr %s", again.exit, again.stderr)
			}
			w.check("after the re-run", want)
			// Phase 32d: the re-run summed up the killed run before it posted.
			w.checkTrail(killed, c.fail == "")
		})
	}
}

// check: the cloud holds what the reference created, nothing is inflight, the store is sound
// and every write the fake received has its HttpRequest row.
func (w *world) check(when string, want state) {
	t := w.t
	t.Helper()
	if got := w.fake.state(); got != want {
		t.Errorf("%s: the cloud holds %+v, want %+v (a record created twice or lost)", when, got, want)
	}
	f := w.facts()
	if f.quickCheck != "ok" {
		t.Errorf("%s: quick_check %q", when, f.quickCheck)
	}
	if len(f.inflight) > 0 {
		t.Errorf("%s: jobs inflight: %s", when, strings.Join(f.inflight, ", "))
	}
	received := map[string]int{}
	for _, line := range w.fake.writeLog() {
		received[line]++
	}
	var missing []string
	for line, n := range received {
		if f.writeRows[line] < n {
			missing = append(missing, fmt.Sprintf("%s (%d received, %d rows)", line, n, f.writeRows[line]))
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("%s: writes without their HttpRequest row: %s", when, strings.Join(missing, "; "))
	}
}

// runNames lists the run folders.
func (w *world) runNames() []string {
	entries, _ := os.ReadDir(filepath.Join(w.dir, "runs"))
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out
}

// checkTrail (phase 32d), after the re-run: each killed run has its post.log, no results.jsonl
// left (replayed), and, when the process died (not a run stopped by a store failure, which
// ends with its own summary), a summary.json marked interrupted, problems.json and files.json.
func (w *world) checkTrail(runs []string, died bool) {
	t := w.t
	t.Helper()
	if len(runs) == 0 {
		t.Error("the killed run left no run folder")
	}
	for _, run := range runs {
		dir := filepath.Join(w.dir, "runs", run)
		if st, err := os.Stat(filepath.Join(dir, "post.log")); err != nil || st.Size() == 0 {
			t.Errorf("run %s: no post.log or an empty one: %v", run, err)
		}
		if _, err := os.Stat(filepath.Join(dir, "results.jsonl")); err == nil {
			t.Errorf("run %s: results.jsonl not replayed", run)
		}
		if died {
			var sum struct {
				Interrupted bool           `json:"interrupted"`
				Recovered   map[string]any `json:"recovered"`
			}
			raw, err := os.ReadFile(filepath.Join(dir, "summary.json"))
			if err != nil || json.Unmarshal(raw, &sum) != nil || !sum.Interrupted {
				t.Errorf("run %s: summary.json not marked interrupted: %s %v", run, raw, err)
			}
			for _, f := range []string{"problems.json", "files.json"} {
				if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
					t.Errorf("run %s: no %s after recovery", run, f)
				}
			}
		}
	}
}

// checkRecordLines (phase 32d), before the re-run, one worker: every record the killed run
// finished has its line in post.log, synced before the next record started. A record is
// finished when its create job is done or failed under the run and none of its jobs is still
// inflight or pending (a kill during its AR account leaves the create done, the record not).
func (w *world) checkRecordLines(runs []string) {
	t := w.t
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(w.store)+"?mode=ro")
	must(t, err)
	defer db.Close()
	for _, run := range runs {
		log, _ := os.ReadFile(filepath.Join(w.dir, "runs", run, "post.log"))
		rows, err := db.Query(`SELECT c.entity, c.src_id FROM jobs c WHERE c.run_id = ? AND c.step = 'create'
			AND c.status IN ('done', 'failed') AND NOT EXISTS (SELECT 1 FROM jobs o WHERE o.entity = c.entity
			AND o.src_id = c.src_id AND o.status IN ('inflight', 'pending'))`, run)
		must(t, err)
		n := 0
		for rows.Next() {
			var entity, src string
			rows.Scan(&entity, &src)
			n++
			if !strings.Contains(string(log), " record "+entity+" "+src+" ") {
				t.Errorf("run %s: post.log has no line for %s %s", run, entity, src)
			}
		}
		rows.Close()
		t.Logf("run %s: %d finished records found in post.log", run, n)
	}
}

// hasRunWith: a run folder holds the file; hasRunWithout: a run folder lacks it.
func hasRunWith(w *world, name string) bool    { return runFolders(w, name, true) }
func hasRunWithout(w *world, name string) bool { return runFolders(w, name, false) }

func runFolders(w *world, name string, present bool) bool {
	entries, _ := os.ReadDir(filepath.Join(w.dir, "runs"))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		_, err := os.Stat(filepath.Join(w.dir, "runs", e.Name(), name))
		if (err == nil) == present {
			return true
		}
	}
	return false
}

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	b, err := os.ReadFile(from)
	must(t, err)
	must(t, os.WriteFile(to, b, 0o644))
}

func abs(t *testing.T, p string) string {
	t.Helper()
	a, err := filepath.Abs(p)
	must(t, err)
	return a
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
