package capture

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"oxi2ohip/internal/probe/store"
)

const samples = "../../../../testdata/samples"

func openStore(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "probe.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// sample returns a reservation sample with an industry test card number put in (hard rule 2:
// tests use test numbers only), so the masking is proven on a clear number.
func sample(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(samples, "reservation", "28486651.xml"))
	if err != nil {
		t.Fatal(err)
	}
	s := strings.Replace(string(b), "</Reservation>",
		"<ResCreditCards><ResCreditCard><creditCardNumber>4111111111111111</creditCardNumber></ResCreditCard></ResCreditCards></Reservation>", 1)
	return []byte(s)
}

func TestParseLabel(t *testing.T) {
	l := ParseLabel([]byte(`<?xml version="1.0"?><?Label AJM|RESERVATION|43750620|SUCCESS?><Reservation/>`))
	if l != (Label{Property: "AJM", MessageType: "RESERVATION", TransactionID: 43750620, Status: "SUCCESS"}) {
		t.Errorf("label %+v", l)
	}
	if ParseLabel([]byte(`<Reservation/>`)) != (Label{}) {
		t.Error("a message without a label gives a zero label")
	}
}

func TestIngestMasksAndCountsRepeats(t *testing.T) {
	db := openStore(t)
	bridge := t.TempDir()
	in := &Ingester{DB: db, BridgeDir: bridge}
	ctx := context.Background()
	body := sample(t)
	res, err := in.Ingest(ctx, Input{Body: body, Source: "http"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Dup || res.Kind != "reservation" || res.V5ID != "28486651" || res.ParseErr != "" {
		t.Fatalf("result %+v", res)
	}
	var xml []byte
	var prop string
	var txn int64
	db.QueryRow(`SELECT xml_masked, property, transaction_id FROM oxi_message WHERE id = ?`, res.ID).Scan(&xml, &prop, &txn)
	if strings.Contains(string(xml), "4111111111111111") || !strings.Contains(string(xml), "XXXXXXXXXXXX1111") {
		t.Error("the stored message is not masked")
	}
	if prop != "AJM" || txn != 43750620 {
		t.Errorf("label values %s %d", prop, txn)
	}
	file, err := os.ReadFile(filepath.Join(bridge, "AJM.reservation.43750620.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(file), "4111111111111111") {
		t.Error("the bridge file is not masked")
	}
	var arrival, departure, rate string
	db.QueryRow(`SELECT arrival, departure, rate_code FROM oxi_latest WHERE kind = 'reservation' AND v5_id = '28486651'`).Scan(&arrival, &departure, &rate)
	if arrival != "2026-06-30" || departure != "2026-07-02" || rate == "" {
		t.Errorf("latest %s %s %q", arrival, departure, rate)
	}

	again, err := in.Ingest(ctx, Input{Body: body, Source: "http"})
	if err != nil || !again.Dup || again.ID != res.ID {
		t.Fatalf("repeat %+v %v", again, err)
	}
	var n, repeats int
	db.QueryRow(`SELECT COUNT(*), SUM(repeats) FROM oxi_message`).Scan(&n, &repeats)
	if n != 1 || repeats != 1 {
		t.Errorf("%d messages, %d repeats; want 1 and 1", n, repeats)
	}
	files, _ := filepath.Glob(filepath.Join(bridge, "*"))
	if len(files) != 1 {
		t.Errorf("bridge files %v", files)
	}
}

func TestOlderMessageDoesNotReplaceNewer(t *testing.T) {
	db := openStore(t)
	in := &Ingester{DB: db}
	ctx := context.Background()
	body := string(sample(t))
	newer := strings.ReplaceAll(body, "2026-06-30T00:00:00.000", "2026-07-10T00:00:00.000")
	older := strings.Replace(body, "|43750620|", "|43750001|", 1)
	if _, err := in.Ingest(ctx, Input{Body: []byte(newer)}); err != nil {
		t.Fatal(err)
	}
	if _, err := in.Ingest(ctx, Input{Body: []byte(older)}); err != nil {
		t.Fatal(err)
	}
	var arrival string
	db.QueryRow(`SELECT arrival FROM oxi_latest WHERE v5_id = '28486651'`).Scan(&arrival)
	if arrival != "2026-07-10" {
		t.Errorf("arrival %s: the older message replaced the newer one", arrival)
	}
}

func TestUnparsedMessageIsKept(t *testing.T) {
	db := openStore(t)
	in := &Ingester{DB: db}
	res, err := in.Ingest(context.Background(), Input{Body: []byte(`<?Label X|RESERVATION|5|NEW?><Broken>`)})
	if err != nil {
		t.Fatal(err)
	}
	if res.ParseErr == "" {
		t.Error("want a parse error")
	}
	if _, err := in.Ingest(context.Background(), Input{Body: []byte("  ")}); err == nil {
		t.Error("an empty message must be refused")
	}
}

func TestHTTPListener(t *testing.T) {
	db := openStore(t)
	in := &Ingester{DB: db}
	h := Handler(in, nil, t.Logf)
	post := func(remote, query string, body []byte) int {
		r := httptest.NewRequest(http.MethodPost, "/oxi?"+query, strings.NewReader(string(body)))
		r.RemoteAddr = remote
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if c := post("127.0.0.1:5000", "propertyName=AJM&messageType=RESERVATION&transactionId=43750620&status=SUCCESS", sample(t)); c != 200 {
		t.Errorf("loopback post: %d", c)
	}
	if c := post("10.1.2.3:5000", "", sample(t)); c != 403 {
		t.Errorf("post from outside the allow list: %d, want 403", c)
	}
	if c := post("127.0.0.1:5000", "", nil); c != 400 {
		t.Errorf("empty post: %d, want 400", c)
	}
	allowNet := Handler(in, []netip.Prefix{netip.MustParsePrefix("10.1.2.0/24")}, t.Logf)
	r := httptest.NewRequest(http.MethodPost, "/oxi", strings.NewReader(string(sample(t))))
	r.RemoteAddr = "10.1.2.3:5000"
	w := httptest.NewRecorder()
	allowNet.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Errorf("post from an allowed network: %d", w.Code)
	}

	sr := httptest.NewRequest(http.MethodGet, "/status", nil)
	sr.RemoteAddr = "127.0.0.1:5000"
	sw := httptest.NewRecorder()
	h.ServeHTTP(sw, sr)
	if sw.Code != 200 || !strings.Contains(sw.Body.String(), `"messages": 1`) || !strings.Contains(sw.Body.String(), `"repeats": 1`) {
		t.Errorf("status %d %s", sw.Code, sw.Body.String())
	}

	// A message that cannot be stored answers 500, so OXI resends it.
	db.Close()
	if c := post("127.0.0.1:5000", "", sample(t)); c != 500 {
		t.Errorf("post with the store closed: %d, want 500", c)
	}
}

func TestScanFolderReadsOnce(t *testing.T) {
	db := openStore(t)
	dir := t.TempDir()
	old := time.Now().Add(-time.Hour)
	var want int
	for _, kind := range []string{"reservation", "block", "profile"} {
		files, _ := filepath.Glob(filepath.Join(samples, kind, "*.xml"))
		for _, f := range files[:min(3, len(files))] {
			b, _ := os.ReadFile(f)
			dst := filepath.Join(dir, kind+"_"+filepath.Base(f))
			os.WriteFile(dst, b, 0o644)
			os.Chtimes(dst, old, old)
			want++
		}
	}
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o644)
	in := &Ingester{DB: db}
	c, err := in.ScanFolder(context.Background(), dir, "", t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	if c.Read != want || c.Failed != 0 || c.ParseErrors != 0 {
		t.Errorf("first scan %+v, want %d read", c, want)
	}
	c, err = in.ScanFolder(context.Background(), dir, "", t.Logf)
	if err != nil || c.Read != 0 {
		t.Errorf("second scan %+v %v, want nothing read", c, err)
	}
	var blocks int
	db.QueryRow(`SELECT COUNT(*) FROM oxi_latest WHERE kind = 'block'`).Scan(&blocks)
	if blocks == 0 {
		t.Error("no block record")
	}
}
