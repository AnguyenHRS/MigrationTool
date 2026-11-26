package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"oxi2ohip/internal/store"
)

const trackingFixture = "../v5extract/testdata/futures.xlsx"

// trackingStore is a job store where 7900001 was posted as cloud reservation 5001; V5 shares it
// with 7900002, never posted (Share tracking, 37i).
func trackingStore(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "runs", "store.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Seed(context.Background(), store.EntityReservation, "7900001", store.StepCreate, "a.xml", "h", "5001"); err != nil {
		t.Fatal(err)
	}
	st.SetShareLeg(context.Background(), "7900001", []string{"7900002"}, true)
	st.SetShareLeg(context.Background(), "7900002", []string{"7900001"}, false)
	st.Close()
	return path
}

type monitorOut struct {
	Summary struct {
		InExtract, Posted, ReadBackOK, NotReadBack, NeedAttention int
		Shares                                                    struct{ Groups, Complete, Incomplete, LegsMissing int }
	}
	Shares []struct {
		MainV5, MainOC   string
		Expected, Joined int
		Legs             []struct{ V5, State string }
	}
	Rows     []struct{ Kind, V5ID string }
	Readback []store.ReadbackRange
	Out, Run string
}

func runMonitorCmd(t *testing.T, env, storePath string, extra ...string) (int, monitorOut, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	// The fixture's jobs are posted by RESV_NAME_ID: the hotel's Match by setting (phase 37h).
	settings := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(settings, []byte(`{"extractIdColumn": "RESV_NAME_ID"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"--env", env, "--settings", settings, "--mapping", filepath.Join(t.TempDir(), "none"),
		"--store", storePath, "monitor", "reservations", trackingFixture}, extra...)
	code := run(context.Background(), args, &stdout, &stderr)
	var out monitorOut
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil && code != exitError {
		t.Fatalf("output: %v\n%s", err, stdout.String())
	}
	return code, out, stderr.String()
}

// noNetwork fails the test on any HTTP request.
type noNetwork struct{ t *testing.T }

func (n noNetwork) RoundTrip(r *http.Request) (*http.Response, error) {
	n.t.Errorf("offline run sent %s %s", r.Method, r.URL)
	return nil, errors.New("no network in this test")
}

// TestMonitorOffline: without --refresh the monitor needs no .env and sends nothing; it writes
// tracking.json and tracking.csv without guest data, and exits 1 while reservations need
// attention.
func TestMonitorOffline(t *testing.T) {
	old := newHTTPClient
	newHTTPClient = func() *http.Client { return &http.Client{Transport: noNetwork{t}} }
	t.Cleanup(func() { newHTTPClient = old })
	storePath := trackingStore(t)
	code, out, errOut := runMonitorCmd(t, filepath.Join(t.TempDir(), "absent.env"), storePath)
	if code != exitProblems {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if out.Summary.InExtract != 11 || out.Summary.Posted != 1 || out.Summary.NotReadBack != 1 || out.Summary.NeedAttention != 10 || out.Run != "" {
		t.Errorf("summary %+v run %q", out.Summary, out.Run)
	}
	if sh := out.Summary.Shares; sh.Groups != 1 || sh.Incomplete != 1 || sh.LegsMissing != 1 || len(out.Shares) != 1 ||
		out.Shares[0].MainV5 != "7900001" || out.Shares[0].MainOC != "5001" || len(out.Shares[0].Legs) != 1 ||
		out.Shares[0].Legs[0].State != "notPosted" {
		t.Errorf("shares %+v %+v", sh, out.Shares)
	}
	if b, err := os.ReadFile(filepath.Join(out.Out, "shares.csv")); err != nil ||
		!strings.Contains(string(b), "7900001,5001,7900002,,notPosted,not in any posted export,0/1") {
		t.Errorf("shares.csv %v\n%s", err, b)
	}
	for _, name := range []string{"tracking.json", "tracking.csv", "shares.csv"} {
		b, err := os.ReadFile(filepath.Join(out.Out, name))
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range []string{"GUEST", "FIRST", "COMPANY"} {
			if strings.Contains(string(b), s) {
				t.Errorf("%s holds %q", name, s)
			}
		}
	}
	// No store yet: every line is not posted, nothing is created.
	code, out, errOut = runMonitorCmd(t, filepath.Join(t.TempDir(), "absent.env"), filepath.Join(t.TempDir(), "runs", "store.db"))
	if code != exitProblems || out.Summary.Posted != 0 || out.Summary.NeedAttention != 11 {
		t.Errorf("no store: exit %d %+v %s", code, out.Summary, errOut)
	}
}

// TestMonitorRefreshOnlyGETs: --refresh reads OPERA Cloud by arrival month (from the extract's
// first to its last arrival) with GETs only, saves the read-back and logs the calls as a run.
func TestMonitorRefreshOnlyGETs(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path+" "+r.URL.Query().Get("arrivalStartDate"))
		mu.Unlock()
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/oauth/v1/tokens":
			fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
		case r.Method == http.MethodGet && r.URL.Path == "/rsv/v1/hotels/AJM/reservations":
			if r.URL.Query().Get("arrivalStartDate") != "2024-09-26" {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			io.WriteString(w, `{"reservations":{"reservationInfo":[{"reservationIdList":[{"id":"5001","type":"Reservation"},{"id":"C5001","type":"Confirmation"}],
				"externalReferences":[{"id":"7900001","idContext":"PMSID"}],"reservationStatus":"Reserved","sharedGuests":[],
				"roomStay":{"arrivalDate":"2024-09-26","departureDate":"2024-09-29","roomType":"SK","roomTypeCharged":"SK","ratePlanCode":"BAR"}}],"hasMore":false}}`)
		default:
			http.Error(w, "unexpected", http.StatusTeapot)
		}
	})
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	old := newHTTPClient
	newHTTPClient = srv.Client
	t.Cleanup(func() { newHTTPClient = old })
	env := writeEnv(t, srv.URL, "ALLOW_PRODUCTION=true\n")
	storePath := trackingStore(t)

	code, out, errOut := runMonitorCmd(t, env, storePath, "--refresh")
	if code != exitProblems {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if out.Summary.ReadBackOK != 1 || out.Summary.NotReadBack != 0 || out.Run == "" || len(out.Readback) != 1 ||
		out.Readback[0].From != "2024-09-26" || out.Readback[0].To != "2025-01-10" || out.Readback[0].Count != 1 {
		t.Errorf("summary %+v run %q ranges %+v", out.Summary, out.Run, out.Readback)
	}
	var searches []string
	for _, c := range calls {
		if strings.HasPrefix(c, "POST /oauth/v1/tokens") {
			continue
		}
		if !strings.HasPrefix(c, "GET ") {
			t.Errorf("not a GET: %s", c)
		}
		searches = append(searches, strings.Fields(c)[2])
	}
	// One search a month: Sep 2024 to Jan 2025.
	if strings.Join(searches, " ") != "2024-09-26 2024-10-01 2024-11-01 2024-12-01 2025-01-01" {
		t.Errorf("searches %v", searches)
	}
	st, err := store.OpenReadOnly(storePath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	counts, err := st.CallCount(context.Background(), out.Run)
	if err != nil || counts[200] != 2 || counts[204] != 4 { // the token, then 5 searches
		t.Errorf("logged calls %v %v", counts, err)
	}
	// Offline again: the saved read-back is used, nothing is sent.
	newHTTPClient = func() *http.Client { return &http.Client{Transport: noNetwork{t}} }
	_, again, _ := runMonitorCmd(t, env, storePath)
	if again.Summary.ReadBackOK != 1 || again.Run != "" {
		t.Errorf("offline after refresh %+v", again.Summary)
	}
}

func TestMonitorUsage(t *testing.T) {
	for _, args := range [][]string{{"monitor"}, {"monitor", "blocks"}, {"monitor", "reservations"}, {"monitor", "reservations", "a.xlsx", "b.xlsx"}} {
		var stdout, stderr bytes.Buffer
		if code := run(context.Background(), args, &stdout, &stderr); code != exitError {
			t.Errorf("%v: exit %d", args, code)
		}
	}
}
