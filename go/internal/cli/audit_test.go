package cli

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"oxi2ohip/internal/audit"
	"oxi2ohip/internal/ohip"
)

// auditPost is a post folder for the audit tests: a guest profile and a reservation with a
// card (token *1799) and folio routing, on a UAT-shaped fake (breakerHost).
type auditPost struct {
	dir, store string
	fake       *liveFake
	args       []string
}

const auditTestToken = "tok_audit_9f8e7d6c"

func newAuditPost(t *testing.T, front func(h http.Handler) http.Handler, settings string) *auditPost {
	t.Helper()
	h, fake := liveFakeHandler()
	if front != nil {
		h = front(h)
	}
	env := breakerHost(t, h)
	old := retryPolicy
	retryPolicy = ohip.RetryPolicy{Attempts: 4, Base: time.Millisecond, Max: 2 * time.Millisecond, PerAttempt: 10 * time.Second}
	t.Cleanup(func() { retryPolicy = old })
	oldOpt := auditOptions
	auditOptions.Flush = 10 * time.Millisecond
	t.Cleanup(func() { auditOptions = oldOpt })

	dir := t.TempDir()
	in := filepath.Join(dir, "in")
	os.MkdirAll(in, 0o755)
	os.WriteFile(filepath.Join(in, "49463.xml"), mustReadFile(t, "../../../testdata/samples/profile/49463.xml"), 0o644)
	os.WriteFile(filepath.Join(in, "29525401.xml"), mustReadFile(t, "../../../testdata/samples/reservation/29525401.xml"), 0o644)
	tokens := filepath.Join(dir, "tokens.csv")
	os.WriteFile(tokens, []byte("reservationId,last4,expiry,token\n29525401,1799,2027-12,"+auditTestToken+"\n"), 0o644)
	if settings == "" {
		settings = `{"createProfileFromReservationXML": true, "hotelTimeZone": "Asia/Bangkok", "defaultLanguage": "E"}`
	}
	sp := filepath.Join(dir, "settings.json")
	os.WriteFile(sp, []byte(settings), 0o644)
	store := filepath.Join(dir, "runs", "store.db")
	return &auditPost{dir: dir, store: store, fake: fake, args: []string{
		"--env", env, "--settings", sp, "--store", store, "--tokens", tokens,
		"--mapping", "../../../mapping", "--catalogue", "../../../testdata/catalogue",
		"post", in,
	}}
}

// post runs the post (extra flags before the folder) and returns stderr.
func (p *auditPost) post(t *testing.T, extra ...string) string {
	t.Helper()
	args := append([]string{}, p.args[:len(p.args)-1]...)
	args = append(append(args, extra...), p.args[len(p.args)-1])
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), args, &stdout, &stderr)
	if code == exitError {
		t.Fatalf("post exit %d\n%s\n%s", code, stdout.String(), stderr.String())
	}
	return stderr.String()
}

func (p *auditPost) auditPath() string { return filepath.Join(filepath.Dir(p.store), audit.FileName) }

// rows reads every kept body.
func (p *auditPost) rows(t *testing.T) []audit.Row {
	t.Helper()
	db, err := audit.OpenReadOnly(p.auditPath())
	if err != nil {
		t.Fatalf("audit.db: %v", err)
	}
	defer db.Close()
	var out []audit.Row
	if err := db.Rows(context.Background(), audit.Filter{}, func(r audit.Row) error {
		out = append(out, r)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// writes are the job store's write calls: ID -> HTTP status.
func (p *auditPost) writes(t *testing.T) map[string]int {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(p.store)+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// The OAuth token POST is no OPERA write: it is never kept.
	rows, err := db.Query(`SELECT Id, HttpResponseCode FROM HttpRequest WHERE RequestMethod NOT IN ('GET', 'HEAD') AND EndPoint NOT LIKE '%/oauth/v1/tokens'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var id string
		var code int
		rows.Scan(&id, &code)
		out[id] = code
	}
	return out
}

// TestAuditKeepsAcceptedWrites (phase 33b): a live post keeps one body per accepted write, with
// its call ID, job, operation and cloud ID; the try answered 429 has its HttpRequest row only.
// A dry run opens no audit.db.
func TestAuditKeepsAcceptedWrites(t *testing.T) {
	var throttled atomic.Bool
	p := newAuditPost(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == "PUT" && strings.HasSuffix(r.URL.Path, "/routingInstructions/create") && throttled.CompareAndSwap(false, true) {
				w.WriteHeader(http.StatusTooManyRequests) // nothing stored; Retry sends it again
				return
			}
			h.ServeHTTP(w, r)
		})
	}, "")

	p.post(t, "--dry-run")
	if _, err := os.Stat(p.auditPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a dry run made audit.db (%v)", err)
	}

	out := p.post(t)
	if !throttled.Load() {
		t.Fatal("the routing PUT was never sent")
	}
	writes := p.writes(t)
	accepted, failed := 0, 0
	for _, code := range writes {
		if code >= 200 && code <= 299 {
			accepted++
		} else {
			failed++
		}
	}
	if failed != 1 {
		t.Errorf("%d failed write tries in HttpRequest, want the one 429", failed)
	}
	rows := p.rows(t)
	if len(rows) != accepted || accepted < 3 {
		for _, r := range rows {
			t.Logf("row %s %s %s", r.CallID, r.Operation, r.Path)
		}
		t.Logf("writes %v", writes)
		t.Fatalf("%d audit rows for %d accepted writes (want equal, at least profile, reservation, routing)\n%s", len(rows), accepted, out)
	}
	ops := map[string]audit.Row{}
	for _, r := range rows {
		if code, ok := writes[r.CallID]; !ok || code != r.HTTPStatus || code < 200 || code > 299 {
			t.Errorf("row %d: call %q has HttpRequest status %d (found %v), audit says %d", r.Seq, r.CallID, code, ok, r.HTTPStatus)
		}
		if r.Operation == "" || r.Entity == "" || r.SrcID == "" || r.Step == "" || len(r.Body) == 0 || r.MappingHash == "" {
			t.Errorf("row %d incomplete: %+v", r.Seq, r)
		}
		ops[r.Operation] = r
		ops[r.Operation+" "+r.SrcID] = r // a reservation's guest is a postProfile too
	}
	res, ok := ops["postReservation"]
	if !ok || res.SrcID != "29525401" || res.DstID == "" {
		t.Errorf("reservation row %+v, want V5 29525401 with its cloud ID", res)
	}
	if rt, ok := ops["putRoutingInstructions"]; !ok || rt.DstID != res.DstID {
		t.Errorf("routing row %+v, want the reservation's cloud ID %q", rt, res.DstID)
	}
	if pr, ok := ops["postProfile 49463"]; !ok || pr.DstID == "" {
		t.Errorf("profile row %+v", pr)
	}
	if strings.Contains(out, "without a kept body") {
		t.Errorf("a write had no audit tag:\n%s", out)
	}
}

// TestAuditNoCardData (phase 33b): the kept reservation body holds the card placeholder, never
// the provider token (sent on the wire) nor the card number (postCardNumbers; industry test
// number only); neither is anywhere in audit.db's file.
func TestAuditNoCardData(t *testing.T) {
	t.Run("token", func(t *testing.T) {
		p := newAuditPost(t, nil, "")
		p.post(t)
		p.fake.mu.Lock()
		sent := strings.Join(p.fake.resBody, "")
		p.fake.mu.Unlock()
		if !strings.Contains(sent, auditTestToken) {
			t.Fatal("the request did not carry the token: the test proves nothing")
		}
		checkAuditCards(t, p, auditTestToken, "{{token:29525401:1799}}")
	})
	t.Run("postCardNumbers", func(t *testing.T) {
		p := newAuditPost(t, nil, `{"createProfileFromReservationXML": true, "hotelTimeZone": "Asia/Bangkok", "defaultLanguage": "E", "postCardNumbers": true}`)
		// No token for the card: it goes as a number. The export holds the test number.
		os.WriteFile(filepath.Join(p.dir, "tokens.csv"), []byte("reservationId,last4,expiry,token\n"), 0o644)
		in := p.args[len(p.args)-1]
		b := strings.Replace(string(mustReadFile(t, filepath.Join(in, "29525401.xml"))), "XXXXXXXXXXXX1799", cliTestMC, 1)
		os.WriteFile(filepath.Join(in, "29525401.xml"), []byte(b), 0o644)
		p.post(t)
		p.fake.mu.Lock()
		sent := strings.Join(p.fake.resBody, "")
		p.fake.mu.Unlock()
		if !strings.Contains(sent, `"cardNumber":"`) {
			t.Fatal("the request did not carry a card number: the test proves nothing")
		}
		checkAuditCards(t, p, cliTestMC, "{{card:29525401:4444}}")
	})
}

func checkAuditCards(t *testing.T, p *auditPost, secret, placeholder string) {
	t.Helper()
	var res *audit.Row
	for _, r := range p.rows(t) {
		if bytes.Contains(r.Body, []byte(secret)) {
			t.Errorf("row %d (%s) holds the secret", r.Seq, r.Operation)
		}
		if r.Operation == "postReservation" {
			res = &r
		}
	}
	if res == nil || !bytes.Contains(res.Body, []byte(placeholder)) {
		t.Fatalf("the reservation body lacks %s", placeholder)
	}
	matches, _ := filepath.Glob(p.auditPath() + "*")
	for _, f := range matches {
		if b, _ := os.ReadFile(f); bytes.Contains(b, []byte(secret)) {
			t.Errorf("%s holds the secret", f)
		}
	}
}

// TestAuditRepostAddsNothing (phase 33b): the re-post sends no write and keeps no new body.
func TestAuditRepostAddsNothing(t *testing.T) {
	p := newAuditPost(t, nil, "")
	p.post(t)
	n, sent := len(p.rows(t)), len(p.fake.posts)
	if n == 0 {
		t.Fatal("the first post kept nothing")
	}
	p.post(t)
	if len(p.fake.posts) != sent {
		t.Fatalf("the re-post sent %d writes", len(p.fake.posts)-sent)
	}
	if m := len(p.rows(t)); m != n {
		t.Errorf("the re-post added %d audit rows", m-n)
	}
}

// TestAuditWriteErrorDoesNotStopPost (phase 33b): when audit.db cannot be written the post
// still finishes every record, warns once and audit.db marks the run incomplete.
func TestAuditWriteErrorDoesNotStopPost(t *testing.T) {
	p := newAuditPost(t, nil, "")
	auditOptions.Batch = 1 // a commit per body: several failures, one warning
	auditOptions.BeforeCommit = func() error { return errors.New("disk full (test)") }
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), p.args, &stdout, &stderr)
	var s struct {
		Profiles, Reservations struct{ Created, Failed int }
	}
	if err := json.Unmarshal(stdout.Bytes(), &s); err != nil {
		t.Fatalf("exit %d: %v\n%s", code, err, stderr.String())
	}
	if s.Profiles.Created == 0 || s.Reservations.Created != 1 || s.Profiles.Failed+s.Reservations.Failed != 0 {
		t.Errorf("summary %+v, want all created", s)
	}
	if n := strings.Count(stderr.String(), "request bodies could not be kept"); n != 1 {
		t.Errorf("%d warnings, want 1\n%s", n, stderr.String())
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(p.auditPath())+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var incomplete, kept int
	if err := db.QueryRow(`SELECT incomplete FROM runs`).Scan(&incomplete); err != nil || incomplete != 1 {
		t.Errorf("run incomplete = %d (%v), want 1", incomplete, err)
	}
	db.QueryRow(`SELECT COUNT(*) FROM sent`).Scan(&kept)
	if kept != 0 {
		t.Errorf("%d bodies kept", kept)
	}
}

// TestAuditUtilityAndUpdatePosts (phase 33b): a live utility post and a live update post keep
// their accepted writes in the same audit.db, each write with its tag (no "without a kept body").
func TestAuditUtilityAndUpdatePosts(t *testing.T) {
	oldOpt := auditOptions
	auditOptions.Flush = 10 * time.Millisecond
	t.Cleanup(func() { auditOptions = oldOpt })
	// The live fake has no putProfile: this front accepts it (the update's read-back may then
	// differ; the accepted write is what the audit copy keeps).
	f := &hskFront{status: "Clean"}
	p := newProtectEnvFront(t, "hotel", func(next http.Handler) http.Handler {
		return f.wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/crm/v1/profiles/") {
				w.WriteHeader(http.StatusOK)
				return
			}
			next.ServeHTTP(w, r)
		}))
	})
	csv := filepath.Join(filepath.Dir(p.in), "Room_Status.csv")
	os.WriteFile(csv, []byte("RESORT,ROOM,ROOM_STATUS\nH,0101,DI\n"), 0o644)
	if code, stderr := p.post(); code != exitOK {
		t.Fatalf("post: exit %d; %s", code, stderr)
	}
	ap := &auditPost{store: p.store}
	before := len(ap.rows(t))

	code, _, stderr := p.utility("post", "room-status", csv)
	if code != exitOK || f.sent() != 1 || strings.Contains(stderr, "without a kept body") {
		t.Fatalf("utility post: exit %d, %d puts; %s", code, f.sent(), stderr)
	}
	ops := map[string]int{}
	for _, r := range ap.rows(t)[before:] {
		ops[r.Operation]++
	}
	if ops["putRoomRelatedStatus"] != 1 || len(ops) != 1 {
		t.Errorf("utility post kept %v, want one putRoomRelatedStatus", ops)
	}

	before = len(ap.rows(t))
	notes := filepath.Join(t.TempDir(), "notes.csv")
	os.WriteFile(notes, []byte("NAME_ID,NOTE_CODE,NOTE_TITLE,NOTES\n49463,GEN,,a note\n"), 0o644)
	code, stdout, stderr := p.update("post", "profile-note", notes)
	if strings.Contains(stderr, "without a kept body") {
		t.Errorf("update post: a write without a tag; %s", stderr)
	}
	ops = map[string]int{}
	for _, r := range ap.rows(t)[before:] {
		ops[r.Operation]++
		if r.Operation == "putProfile" && (!strings.HasPrefix(r.SrcID, "49463|") || !bytes.Contains(r.Body, []byte("a note"))) {
			t.Errorf("note row %+v", r)
		}
	}
	if ops["putProfile"] != 1 {
		t.Errorf("update post kept %v, want one putProfile (exit %d)\n%s\n%s", ops, code, stdout, stderr)
	}
}
