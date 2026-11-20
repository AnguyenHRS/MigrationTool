package cloudread

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"oxi2ohip/internal/config"
)

type stubTokens struct{}

func (stubTokens) Token(context.Context) (string, error) { return "tok-SECRET", nil }

// handlerTransport answers every request with h, in-process: the host in the URL stays the
// one of the .env, so the UAT and production rules see the real host.
type handlerTransport struct {
	h    http.HandlerFunc
	mu   sync.Mutex
	seen []*http.Request
}

func (t *handlerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.mu.Lock()
	t.seen = append(t.seen, req)
	t.mu.Unlock()
	rec := httptest.NewRecorder()
	t.h(rec, req)
	return rec.Result(), nil
}

func writeEnv(t *testing.T, host string) string {
	t.Helper()
	body := "OHIP_URL=https://" + host + "\nOHIP_CLIENT_ID=cid\nOHIP_CLIENT_SECRET=csecret\nOHIP_APP_KEY=appkey\n" +
		"OHIP_ENTERPRISE_ID=ENT1\nOHIP_HOTEL_ID=HRSSG\n"
	p := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// newReader reads a UAT host from a .env file. A production host is given as a Config: a .env
// with a production host would need the production lock, which tests never write.
func newReader(t *testing.T, host string, allowProd bool, h http.HandlerFunc) (*Reader, *handlerTransport, string) {
	t.Helper()
	tr := &handlerTransport{h: h}
	logDir := t.TempDir()
	o := Options{AllowProduction: allowProd, LogDir: logDir, Transport: tr, Tokens: stubTokens{}}
	if config.IsUATHost(host) {
		o.EnvFile = writeEnv(t, host)
	} else {
		o.Config = &config.Config{OHIPURL: "https://" + host, HotelID: "PRD1", AppKey: "appkey"}
	}
	return New(o), tr, logDir
}

func okJSON(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Write([]byte(`{"reservations":{"reservationInfo":[]}}`))
}

// TestCloudGetAllowList: only GET operations of docs/ohip-operations.md; a write ID or an
// unknown one is refused before anything is sent.
func TestCloudGetAllowList(t *testing.T) {
	r, tr, _ := newReader(t, "api.oc-test.com", false, okJSON)
	for _, op := range []string{"postReservation", "putReservation", "deleteShareReservation", "getSomethingElse", "getProfileRelationships"} {
		if _, err := r.Get(context.Background(), op, nil); err == nil {
			t.Errorf("%s: accepted", op)
		}
	}
	if len(tr.seen) != 0 {
		t.Fatalf("%d requests sent for refused operations", len(tr.seen))
	}
	if _, err := r.Get(context.Background(), "crmcfg/getProfileRelationships", nil); err != nil {
		t.Errorf("spec-qualified ID refused: %v", err)
	}
	if _, err := Find("getReservation"); err != nil {
		t.Error(err)
	}
	list, _ := Describe("")
	if strings.Contains(list, "postReservation") || !strings.Contains(list, "rsv/getReservation") {
		t.Errorf("describe list wrong:\n%s", list)
	}
}

// TestCloudGetReadOnlyTransport: even the Reader's own client cannot send a write.
func TestCloudGetReadOnlyTransport(t *testing.T) {
	r, tr, _ := newReader(t, "api.oc-test.com", false, okJSON)
	if _, err := r.config(); err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		req, _ := http.NewRequest(m, "https://api.oc-test.com/rsv/v1/hotels/HRSSG/reservations", strings.NewReader("{}"))
		if resp, err := r.hc.Do(req); err == nil {
			resp.Body.Close()
			t.Errorf("%s went through", m)
		}
	}
	if len(tr.seen) != 0 {
		t.Fatalf("a write reached the network: %v", tr.seen[0].Method)
	}
}

// TestCloudGetMasked: personal and card data never reach the model; codes and IDs stay.
func TestCloudGetMasked(t *testing.T) {
	reply := `{"links":[{"href":"https://x/reservations/884512","method":"PUT","operationId":"putReservation"}],"reservations":{"reservationInfo":[{"reservationIdList":[{"id":"884512","type":"Reservation"}],
	"roomStay":{"roomType":"DLX","ratePlanCode":"BAR"},
	"reservationGuest":{"givenName":"Anna","surname":"Example","email":"anna@example.com","phoneNumber":"+65 9123 4567",
	  "address":{"addressLine":["1 Test Road"],"cityName":"Singapore","postalCode":"049315"},"birthDate":"1980-02-03"},
	"reservationPaymentMethod":{"paymentCard":{"cardNumber":"4111111111111111","cardHolderName":"Anna Example","expirationDate":"2030-12-31"}},
	"comments":[{"comment":{"text":{"value":"guest is allergic"}}}],
	"note":"card 5555 5555 5555 4444 on file"}]}}`
	r, _, _ := newReader(t, "api.oc-test.com", false, func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(reply)) })
	out, err := r.Get(context.Background(), "getReservation", map[string]string{"reservationId": "884512"})
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"Anna", "Example", "anna@example.com", "9123", "Test Road", "Singapore", "049315", "1980-02-03",
		"4111111111111111", "2030-12-31", "allergic", "5555 5555 5555 4444"} {
		if strings.Contains(out, leak) {
			t.Errorf("%q leaked:\n%s", leak, out)
		}
	}
	if strings.Contains(out, "putReservation") {
		t.Errorf("links kept:\n%s", out)
	}
	for _, keep := range []string{"884512", "DLX", "BAR", "HTTP 200", "UAT"} {
		if !strings.Contains(out, keep) {
			t.Errorf("%q lost:\n%s", keep, out)
		}
	}
}

// TestCloudGetTargetFromEnv: host and hotel come from the .env; the assistant cannot name
// another hotel, and the token and app key are sent but never logged.
func TestCloudGetTargetFromEnv(t *testing.T) {
	r, tr, logDir := newReader(t, "api.oc-test.com", false, okJSON)
	ctx := context.Background()
	for _, params := range []map[string]string{
		{"hotelId": "OTHER", "reservationId": "1"},
		{"reservationId": "../../crm/v1/profiles/1"},
		{"reservationId": "1?x=y"},
	} {
		if _, err := r.Get(ctx, "getReservation", params); err == nil {
			t.Errorf("%v accepted", params)
		}
	}
	if _, err := r.Get(ctx, "getBlocks", map[string]string{"hotelIds": "OTHER"}); err == nil {
		t.Error("hotelIds of another hotel accepted")
	}
	if _, err := r.Get(ctx, "getReservation", map[string]string{"reservationId": "884512"}); err != nil {
		t.Fatal(err)
	}
	if len(tr.seen) != 1 {
		t.Fatalf("%d requests sent, want 1", len(tr.seen))
	}
	req := tr.seen[0]
	if req.Method != http.MethodGet || req.URL.Host != "api.oc-test.com" || req.URL.Path != "/rsv/v1/hotels/HRSSG/reservations/884512" {
		t.Errorf("request %s %s", req.Method, req.URL)
	}
	if req.Header.Get("x-hotelid") != "HRSSG" || req.Header.Get("Authorization") != "Bearer tok-SECRET" || req.Header.Get("x-app-key") != "appkey" {
		t.Errorf("headers %v", req.Header)
	}
	log, err := os.ReadFile(filepath.Join(logDir, "cloud_get.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(log), "rsv/getReservation") || !strings.Contains(string(log), "\t200") {
		t.Errorf("log: %s", log)
	}
	if strings.Contains(string(log), "tok-SECRET") || strings.Contains(string(log), "appkey") {
		t.Errorf("log holds a credential: %s", log)
	}
}

// TestCloudGetNoPersonalSearch: no search by guest data, no parameter with a side effect, no
// bulk page.
func TestCloudGetNoPersonalSearch(t *testing.T) {
	r, tr, _ := newReader(t, "api.oc-test.com", false, okJSON)
	ctx := context.Background()
	cases := []struct {
		op     string
		params map[string]string
	}{
		{"getHotelReservations", map[string]string{"surname": "Example"}},
		{"getHotelReservations", map[string]string{"givenName": "Anna"}},
		{"getHotelReservations", map[string]string{"keyTrack2": "x"}},
		{"getHotelReservations", map[string]string{"text": "x"}},
		{"getHotelReservations", map[string]string{"limit": "5000"}},
		{"getReservation", map[string]string{"reservationId": "1", "markAsRecentlyAccessed": "true"}},
		{"getReservation", map[string]string{"reservationId": "1", "includeInSession": "true"}},
		{"getReservation", map[string]string{"reservationId": "1", "unknownParam": "x"}},
	}
	for _, c := range cases {
		if _, err := r.Get(ctx, c.op, c.params); err == nil {
			t.Errorf("%s %v accepted", c.op, c.params)
		}
	}
	if len(tr.seen) != 0 {
		t.Fatalf("%d requests sent", len(tr.seen))
	}
	if _, err := r.Get(ctx, "getHotelReservations", map[string]string{"externalReferenceIds": "8812345", "externalSystemCodes": "PMSID", "limit": "20"}); err != nil {
		t.Fatal(err)
	}
	if q := tr.seen[0].URL.Query(); q.Get("externalReferenceIds") != "8812345" || q.Get("externalSystemCodes") != "PMSID" {
		t.Errorf("query %v", q)
	}
}

// TestCloudGetCallLimit: a conversation stops at MaxCalls.
func TestCloudGetCallLimit(t *testing.T) {
	r, tr, _ := newReader(t, "api.oc-test.com", false, okJSON)
	r.opts.MaxCalls = 2
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if _, err := r.Get(ctx, "getBusinessDate", nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.Get(ctx, "getBusinessDate", nil); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("third call: %v", err)
	}
	if len(tr.seen) != 2 {
		t.Fatalf("%d requests, want 2", len(tr.seen))
	}
}

// TestCloudGetProduction: a production host is read only when the connection allows it (the
// Claude API connection); the MCP server's Reader refuses it before anything is sent.
func TestCloudGetProduction(t *testing.T) {
	ctx := context.Background()
	r, tr, _ := newReader(t, "prod.example-hospitality.com", false, okJSON)
	if _, err := r.Get(ctx, "getBusinessDate", nil); err == nil || !strings.Contains(err.Error(), "production") {
		t.Fatalf("production read without permission: %v", err)
	}
	if len(tr.seen) != 0 {
		t.Fatal("a production request was sent")
	}
	// A look-alike of the UAT suffix is production too.
	r, tr, _ = newReader(t, "api.oc-test.com.evil.io", false, okJSON)
	if _, err := r.Get(ctx, "getBusinessDate", nil); err == nil || len(tr.seen) != 0 {
		t.Fatalf("look-alike host read: %v", err)
	}
	r, tr, _ = newReader(t, "prod.example-hospitality.com", true, okJSON)
	out, err := r.Get(ctx, "getBusinessDate", nil)
	if err != nil || !strings.Contains(out, "PRODUCTION, read only") || len(tr.seen) != 1 {
		t.Fatalf("allowed production read: %v\n%s", err, out)
	}
}
