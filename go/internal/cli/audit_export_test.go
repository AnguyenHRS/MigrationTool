package cli

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"oxi2ohip/internal/audit"
	"oxi2ohip/internal/store"
)

var updateGolden = flag.Bool("update", false, "rewrite the audit export golden (only when asked)")

// auditExport runs `audit` on the post's store and returns its summary and audit.csv rows.
func (p *auditPost) auditExport(t *testing.T, flags ...string) (auditSummary, [][]string) {
	t.Helper()
	args := append([]string{"--store", p.store, "audit"}, flags...)
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), args, &stdout, &stderr); code != exitOK {
		t.Fatalf("audit %v: exit %d\n%s", flags, code, stderr.String())
	}
	var s auditSummary
	if err := json.Unmarshal(stdout.Bytes(), &s); err != nil {
		t.Fatalf("audit summary: %v\n%s", err, stdout.String())
	}
	f, err := os.Open(s.CSV)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(rows[0], ",") != strings.Join(AuditCSVHeader, ",") {
		t.Fatalf("header %v", rows[0])
	}
	time.Sleep(1100 * time.Millisecond) // the next export gets a folder of its own (time to the second)
	return s, rows[1:]
}

// TestAuditExportGolden (phase 33c): `audit --all` after a fake post writes audit.csv and one
// file a kept body; run, times and the mapping hash are normalised, the rest is golden.
func TestAuditExportGolden(t *testing.T) {
	// One worker: the fake's cloud IDs follow the order sent, so the export is the same each run.
	p := newAuditPost(t, nil, `{"createProfileFromReservationXML": true, "hotelTimeZone": "Asia/Bangkok", "defaultLanguage": "E", "workers": 1}`)
	p.post(t)
	s, rows := p.auditExport(t, "--all")
	if s.Bodies == 0 || s.NotKept != 0 || s.Rows != s.Bodies || len(rows) != s.Rows {
		t.Fatalf("summary %+v, %d rows", s, len(rows))
	}
	var b strings.Builder
	b.WriteString(strings.Join(AuditCSVHeader, ",") + "\n")
	for _, r := range rows {
		r[8], r[9] = "<sentAt>", "<run>"
		if r[10] != "" {
			r[10] = "<mappingHash>"
		}
		b.WriteString(strings.Join(r, ",") + "\n")
	}
	names, _ := filepath.Glob(filepath.Join(s.Dir, "bodies", "*.json"))
	sort.Strings(names)
	if len(names) != s.Bodies {
		t.Fatalf("%d body files for %d bodies", len(names), s.Bodies)
	}
	for _, n := range names {
		body, _ := os.ReadFile(n)
		b.WriteString("\n== " + filepath.Base(n) + "\n" + string(body))
	}
	got := strings.ReplaceAll(b.String(), "\r\n", "\n")
	golden := filepath.Join("testdata", "audit", "export.golden")
	if *updateGolden {
		os.MkdirAll(filepath.Dir(golden), 0o755)
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("golden: %v (create it with -update, only when asked)", err)
	}
	if got != strings.ReplaceAll(string(want), "\r\n", "\n") {
		t.Errorf("audit export differs from %s; got:\n%s", golden, got)
	}
}

// TestAuditBodyNotKept (phase 33c): accepted writes HttpRequest has without a kept body (posted
// before phase 33) are listed "body not kept"; writes without an answer recorded (0, -1) are
// listed "answer lost" (user, 2026-11-23); reads, refused tries and the token request are not.
func TestAuditBodyNotKept(t *testing.T) {
	p := newAuditPost(t, nil, "")
	auditOff = true
	p.post(t)
	auditOff = false
	if _, err := os.Stat(p.auditPath()); err == nil {
		t.Fatal("audit off made audit.db")
	}
	accepted := 0
	for _, code := range p.writes(t) {
		if code >= 200 && code <= 299 {
			accepted++
		}
	}
	// A refused try and a read of the same record (not listed), and two writes whose answer was
	// lost: a timeout (0) and a send the process never saw answered (-1).
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(p.store))
	if err != nil {
		t.Fatal(err)
	}
	var run string
	db.QueryRow(`SELECT RunId FROM HttpRequest WHERE RunId <> '' LIMIT 1`).Scan(&run)
	for _, c := range []struct {
		id, method string
		code       int
	}{{"x429", "POST", 429}, {"xget", "GET", 200}, {"xlost0", "PUT", 0}, {"xlost1", "POST", -1}} {
		if _, err := db.Exec(`INSERT INTO HttpRequest (Id, RunId, ProfileSrcId, Step, CreateDateTime, RequestMethod, EndPoint, HttpResponseCode)
			VALUES (?, ?, '49463', 'create', '2026-01-01T00:00:00Z', ?, '/crm/v1/profiles', ?)`, c.id, run, c.method, c.code); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	s, rows := p.auditExport(t, "--all")
	if accepted < 3 || s.NotKept != accepted || s.AnswerLost != 2 || s.Bodies != 0 || len(rows) != accepted+2 {
		t.Fatalf("summary %+v, %d rows, want %d not kept and 2 answers lost", s, len(rows), accepted)
	}
	lost := 0
	for _, r := range rows {
		if r[3] != "" || r[4] == "GET" || strings.HasSuffix(r[5], "/oauth/v1/tokens") || r[1] == "" {
			t.Errorf("row %v", r)
		}
		switch r[7] {
		case "0", "-1":
			lost++
			if r[11] != AnswerLost || r[1] != "49463" {
				t.Errorf("lost answer row %v", r)
			}
		default:
			if r[11] != NotKept || r[7] < "200" || r[7] > "299" {
				t.Errorf("row %v", r)
			}
		}
	}
	if lost != 2 {
		t.Errorf("%d answer-lost rows, want 2", lost)
	}
	if names, _ := filepath.Glob(filepath.Join(s.Dir, "bodies", "*")); len(names) != 0 {
		t.Errorf("body files %v", names)
	}
}

// TestAuditKeptNotListedTwice (phase 33c): a kept write is listed once, with its body, and the
// default scope is the latest run that posted.
func TestAuditKeptNotListedTwice(t *testing.T) {
	p := newAuditPost(t, nil, "")
	p.post(t)
	s, rows := p.auditExport(t)
	if s.NotKept != 0 || s.Bodies == 0 || len(rows) != s.Bodies || s.Run == "all" || s.Run == "" {
		t.Fatalf("summary %+v, %d rows", s, len(rows))
	}
	for _, r := range rows {
		if r[11] == NotKept || r[9] != s.Run {
			t.Errorf("row %v", r)
		}
	}
}

// TestAuditIDPrefix (phase 33c, user 2026-11-23): --id X matches X and the update-post jobs
// "X|<hash>", never a longer ID that only starts with X; in audit.db and in HttpRequest.
func TestAuditIDPrefix(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "runs", "store.db")
	ctx := context.Background()
	st, err := store.Open(storePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.StartRun(ctx, "r1", "post"); err != nil {
		t.Fatal(err)
	}
	storeID, err := st.EnsureID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	callIDs := map[string]string{}
	for _, id := range []string{"49463", "49463|abc", "494630", "4946", "49463}"} {
		job := store.JobRef{Entity: store.EntityProfile, SrcID: id, Step: "create"}
		c, err := st.StartCall(ctx, store.Call{RunID: "r1", Job: job, Time: time.Now(), Method: "POST", Path: "/crm/v1/profiles"})
		if err != nil {
			t.Fatal(err)
		}
		if err := st.FinishCall(ctx, c, store.Call{Status: 201}); err != nil {
			t.Fatal(err)
		}
		callIDs[id] = c
	}
	st.Close()
	// Kept bodies for some of them; the others stay "not kept".
	db, _, err := audit.Open(filepath.Join(dir, "runs", audit.FileName), storeID, audit.SyncFull)
	if err != nil {
		t.Fatal(err)
	}
	w := audit.NewWriter(db, audit.WriterOptions{})
	for _, id := range []string{"49463", "494630", "49463}"} {
		w.Add(audit.Entry{CallID: callIDs[id], Run: "r1", Entity: store.EntityProfile, SrcID: id, Step: "create",
			Operation: "postProfile", Method: "POST", Path: "/crm/v1/profiles", HTTPStatus: 201, SentAt: time.Now(), Body: []byte(`{"a":1}`)})
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	db.Close()

	p := &auditPost{store: storePath}
	for _, flags := range [][]string{{"--all", "--id", "49463"}, {"--all", "--entity", "profile", "--id", "49463"}, {"--run", "r1", "--id", "49463"}} {
		s, rows := p.auditExport(t, flags...)
		var got []string
		for _, r := range rows {
			state := "kept"
			if r[11] == NotKept {
				state = "not"
			}
			got = append(got, r[1]+"/"+state)
		}
		sort.Strings(got)
		if strings.Join(got, " ") != "49463/kept 49463|abc/not" {
			t.Errorf("%v: rows %v (%+v)", flags, got, s)
		}
	}
	if s, rows := p.auditExport(t, "--all", "--entity", "reservation", "--id", "49463"); len(rows) != 0 {
		t.Errorf("reservation rows %v (%+v)", rows, s)
	}
}

// TestAuditRunScope (phase 33c): --run one run, --all every run, neither the latest run that
// posted; --run with --all, an unknown run, a stray argument and a store without a posting run
// are refused.
func TestAuditRunScope(t *testing.T) {
	p := newAuditPost(t, nil, "")
	p.post(t)
	first, rows1 := p.auditExport(t)
	p.post(t) // a second posting run with nothing new to send
	latest, rows2 := p.auditExport(t)
	if latest.Run == first.Run || len(rows2) != 0 {
		t.Errorf("default run %s (first %s), %d rows; want the newer, empty run", latest.Run, first.Run, len(rows2))
	}
	one, rows3 := p.auditExport(t, "--run", first.Run)
	all, rows4 := p.auditExport(t, "--all")
	if one.Run != first.Run || len(rows3) != len(rows1) || all.Run != "all" || len(rows4) != len(rows1) {
		t.Errorf("--run %d rows, --all %d rows, want %d", len(rows3), len(rows4), len(rows1))
	}
	for _, bad := range [][]string{{"--run", first.Run, "--all"}, {"--run", "nope"}, {"stray"}} {
		var stdout, stderr bytes.Buffer
		if code := run(context.Background(), append([]string{"--store", p.store, "audit"}, bad...), &stdout, &stderr); code == exitOK {
			t.Errorf("audit %v: exit 0", bad)
		}
	}
	empty := filepath.Join(t.TempDir(), "store.db")
	st, err := store.Open(empty)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"--store", empty, "audit"}, &stdout, &stderr); code == exitOK || !strings.Contains(stderr.String(), "no run that posted") {
		t.Errorf("store without a post: exit %d %s", code, stderr.String())
	}
}

// TestAuditReadOnly (phase 33c): the export changes neither the job store nor audit.db.
func TestAuditReadOnly(t *testing.T) {
	p := newAuditPost(t, nil, "")
	p.post(t)
	snap := func() string {
		var b strings.Builder
		for _, f := range []string{p.store, p.auditPath()} {
			for _, suffix := range []string{"", "-wal"} {
				// A read of a WAL file makes an empty -wal sidecar: no change of content.
				if data, err := os.ReadFile(f + suffix); err == nil && len(data) > 0 {
					b.WriteString(audit.BodyHash(data))
				}
				b.WriteString("|")
			}
		}
		return b.String()
	}
	before := snap()
	p.auditExport(t, "--all")
	p.auditExport(t, "--all", "--id", "49463")
	if after := snap(); after != before {
		t.Errorf("the export changed the store or audit.db: %s -> %s", before, after)
	}
}

// TestAuditFileNameSafe (phase 33c): body file names keep only characters every file system
// takes, and sort in the order sent.
func TestAuditFileNameSafe(t *testing.T) {
	ok := regexp.MustCompile(`^[0-9]{9}-[A-Za-z0-9._-]+-[A-Za-z0-9._-]+-[A-Za-z0-9._-]+\.json$`)
	for _, r := range []audit.Row{
		{Seq: 7, Entity: "profile", SrcID: "49463|9f8e", Operation: "putProfile"},
		{Seq: 12, Entity: "block", SrcID: "GRP A/B:1*?", Operation: "postBlock"},
		{Seq: 3, Entity: "rate"},
	} {
		if n := bodyFileName(r); !ok.MatchString(n) {
			t.Errorf("%+v: %q", r, n)
		}
	}
	a := bodyFileName(audit.Row{Seq: 9, Entity: "x", SrcID: "1", Operation: "o"})
	b := bodyFileName(audit.Row{Seq: 10, Entity: "x", SrcID: "1", Operation: "o"})
	if a > b {
		t.Errorf("%s sorts after %s", a, b)
	}
}
