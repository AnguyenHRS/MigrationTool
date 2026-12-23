package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"oxi2ohip/internal/store"
)

// TestMonitorInHouseReadOnly (phase 62g): --refresh without an extract reads the business date and
// the in-house list with GETs only and saves them. The host is a made-up UAT name whose every
// connection goes to the local fake server.
func TestMonitorInHouseReadOnly(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path)
		mu.Unlock()
		switch {
		case r.URL.Path == "/oauth/v1/tokens":
			fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
		case strings.HasSuffix(r.URL.Path, "/businessDate"):
			fmt.Fprint(w, `{"hotels":[{"hotelId":"AJM","businessDate":"2026-11-25"}]}`)
		case strings.HasSuffix(r.URL.Path, "/reservations"):
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "unexpected", http.StatusTeapot)
		}
	})
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	transport := srv.Client().Transport.(*http.Transport).Clone()
	transport.TLSClientConfig.ServerName = "example.com" // a name of the test certificate
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
	}
	old := newHTTPClient
	newHTTPClient = func() *http.Client { return &http.Client{Transport: transport} }
	t.Cleanup(func() { newHTTPClient = old })
	env := writeEnv(t, "https://fake.oc-test.com", "")
	storePath := filepath.Join(t.TempDir(), "runs", "store.db")

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--env", env, "--store", storePath, "monitor", "inhouse", "--refresh"}, &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	var out struct {
		Read *store.InHouseRead
		Run  string
	}
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Read == nil || out.Read.Count != 0 || out.Read.BusinessDate != "2026-11-25" || out.Run == "" {
		t.Errorf("%+v %q", out.Read, out.Run)
	}
	for _, c := range calls {
		if strings.HasSuffix(c, "/reservations") && !strings.HasPrefix(c, "GET ") {
			t.Errorf("not a GET: %s", c)
		}
	}
}

// TestMonitorInHouseOffline (37j): without --refresh nothing is sent and no .env is needed;
// inhouse.json and inhouse.csv hold IDs, rooms and states, no guest data; exit 1 while a
// reservation needs attention.
func TestMonitorInHouseOffline(t *testing.T) {
	old := newHTTPClient
	newHTTPClient = func() *http.Client { return &http.Client{Transport: noNetwork{t}} }
	t.Cleanup(func() { newHTTPClient = old })
	dir := t.TempDir()
	extract := filepath.Join(dir, "inhouse.csv")
	csv := "RESORT,RESV_NAME_ID,CONFIRMATION_NO,COMPUTED_RESV_STATUS,RESV_STATUS,ARRIVAL,DEPARTURE,PAYMENT_METHOD,GUEST_NAME,GUEST_FIRST_NAME," +
		"ADULTS,CHILDREN,SHARE_AMOUNT,COMPANY_NAME,TRAVEL_AGENT_NAME,GROUP_NAME,RATE_CODE,BLOCK_CODE,ROOM_CATEGORY_LABEL,BOOKED_ROOM_CATEGORY_LABEL,ROOM,SHARE_ID,SHARE_YN\n" +
		"HRSSG,1,7001,CHECKED IN,CHECKED IN,20-NOV-26,28-NOV-26,CA,SURNAMEX,FIRSTX,1,0,0,COMPANYX,,,BAR,,SK,SK,0101,,N\n" +
		"HRSSG,2,7002,CHECKED IN,CHECKED IN,20-NOV-26,28-NOV-26,CA,SURNAMEY,FIRSTY,1,0,0,,,,BAR,,SK,SK,0102,,N\n"
	if err := os.WriteFile(extract, []byte(csv), 0o644); err != nil {
		t.Fatal(err)
	}
	storePath := filepath.Join(dir, "runs", "store.db")
	st, err := store.Open(storePath)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	st.Seed(ctx, store.EntityReservation, "7001", store.StepCreate, "a.xml", "h", "901")
	st.Seed(ctx, store.EntityReservation, "7001", store.StepCheckIn, "a.xml", "h", "901")
	if err := st.ReplaceInHouseReadback(ctx, "r1", "2026-11-25", []store.Readback{{DstID: "901", PMSID: "7001", Arrival: "2026-11-25",
		Departure: "2026-11-28", RoomType: "SK", RoomTypeCharged: "SK", RateCode: "BAR", Status: "InHouse", Room: "0101"}}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	var stdout, stderr bytes.Buffer
	code := run(ctx, []string{"--env", filepath.Join(dir, "absent.env"), "--settings", filepath.Join(dir, "settings.json"),
		"--mapping", filepath.Join(dir, "none"), "--store", storePath, "monitor", "inhouse", extract}, &stdout, &stderr)
	if code != exitProblems {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	var out struct {
		BusinessDate string
		Summary      struct{ InV5, InHouseOC, OK, NeedAttention int }
		Rows         []struct{ State, V5Confirmation, OCID string }
		Out          string
	}
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.BusinessDate != "2026-11-25" || out.Summary.InV5 != 2 || out.Summary.InHouseOC != 1 || out.Summary.OK != 1 || out.Summary.NeedAttention != 1 {
		t.Errorf("summary %+v %q", out.Summary, out.BusinessDate)
	}
	if len(out.Rows) != 2 || out.Rows[0].State != "notPosted" || out.Rows[0].V5Confirmation != "7002" || out.Rows[1].OCID != "901" {
		t.Errorf("rows %+v", out.Rows)
	}
	for _, name := range []string{"inhouse.json", "inhouse.csv"} {
		b, err := os.ReadFile(filepath.Join(out.Out, name))
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range []string{"SURNAME", "FIRST", "COMPANY"} {
			if strings.Contains(string(b), s) {
				t.Errorf("%s holds %q", name, s)
			}
		}
	}
}

func TestMonitorInHouseUsage(t *testing.T) {
	for _, args := range [][]string{{"monitor", "inhouse"}, {"monitor", "inhouse", "--refresh", "a.csv", "b.csv"}, {"monitor", "inhouse", "a.csv", "b.csv"}} {
		var stdout, stderr bytes.Buffer
		if code := run(context.Background(), args, &stdout, &stderr); code != exitError || !strings.Contains(stderr.String(), "monitor inhouse") {
			t.Errorf("%v: exit %d, %s", args, code, stderr.String())
		}
	}
}
