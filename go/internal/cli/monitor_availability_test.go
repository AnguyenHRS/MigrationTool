package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"oxi2ohip/internal/store"
)

const availFixture = "../v5avail/testdata/detail_avail.txt" // KGB 5/-2, TWB 3/0, KGA 2/4 on 2026-11-30, 12-01

type availOut struct {
	BusinessDate, DateSource, From, To string
	Summary                            struct{ Nights, Cells, Same, Differ, NotRead, PastNights, Unmapped int }
	Differences                        []struct {
		Night, RoomType string
		V5, OC, Diff    int
	}
	Readback []store.AvailabilityRange
	Out, Run string
}

func runAvailabilityCmd(t *testing.T, env, storePath string, extra ...string) (int, availOut, string) {
	t.Helper()
	old := availabilityToday
	availabilityToday = func() string { return "2026-11-08" }
	t.Cleanup(func() { availabilityToday = old })
	var stdout, stderr bytes.Buffer
	args := append([]string{"--env", env, "--settings", filepath.Join(t.TempDir(), "none.json"), "--mapping", filepath.Join(t.TempDir(), "none"),
		"--store", storePath, "monitor", "availability", availFixture}, extra...)
	code := run(context.Background(), args, &stdout, &stderr)
	var out availOut
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil && code != exitError {
		t.Fatalf("output: %v\n%s", err, stdout.String())
	}
	return code, out, stderr.String()
}

// TestMonitorAvailabilityOffline: without --refresh nothing is sent and no .env is needed;
// nights never read back are counted, not compared, and the run exits 1; the files are written.
func TestMonitorAvailabilityOffline(t *testing.T) {
	old := newHTTPClient
	newHTTPClient = func() *http.Client { return &http.Client{Transport: noNetwork{t}} }
	t.Cleanup(func() { newHTTPClient = old })
	code, out, errOut := runAvailabilityCmd(t, filepath.Join(t.TempDir(), "absent.env"), filepath.Join(t.TempDir(), "runs", "store.db"))
	if code != exitProblems {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if out.Summary.Nights != 2 || out.Summary.Cells != 6 || out.Summary.NotRead != 6 || out.DateSource != "today" || out.Run != "" {
		t.Errorf("summary %+v source %s run %q", out.Summary, out.DateSource, out.Run)
	}
	for _, name := range []string{"availability.json", "availability.csv"} {
		if _, err := os.Stat(filepath.Join(out.Out, name)); err != nil {
			t.Error(err)
		}
	}
}

// TestMonitorAvailabilityRefreshOnlyGETs: --refresh reads the business date, then
// getInventoryStatistics from it to the report's last night, with GETs only; it saves the
// read-back and logs the calls as a run. Nights before the business date are left out.
func TestMonitorAvailabilityRefreshOnlyGETs(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path+" "+r.URL.Query().Get("dateRangeStart")+" "+r.URL.Query().Get("dateRangeEnd"))
		mu.Unlock()
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/oauth/v1/tokens":
			fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
		case r.Method == http.MethodGet && r.URL.Path == "/bof/v1/hotels/AJM/businessDate":
			fmt.Fprint(w, `{"hotels":[{"hotelId":"AJM","businessDate":"2026-12-01"}]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/inv/v1/hotels/AJM/inventoryStatistics":
			day := func(n int) string {
				return fmt.Sprintf(`[{"statisticDate":"2026-12-01","inventory":[{"code":"AvailableRooms","value":%d}]}]`, n)
			}
			fmt.Fprint(w, `[{"reportCode":"RoomsAvailabilitySummary","statistics":[
				{"statCategoryCode":"HotelRoomCode","statCode":"KGB","statisticDate":`+day(-2)+`},
				{"statCategoryCode":"HotelRoomCode","statCode":"TWB","statisticDate":`+day(1)+`},
				{"statCategoryCode":"HotelRoomCode","statCode":"KGA","statisticDate":`+day(4)+`}]}]`)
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
	storePath := filepath.Join(t.TempDir(), "runs", "store.db")

	code, out, errOut := runAvailabilityCmd(t, env, storePath, "--refresh")
	if code != exitProblems {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if out.BusinessDate != "2026-12-01" || out.DateSource != "cloud" || out.From != "2026-12-01" || out.Summary.PastNights != 1 ||
		out.Summary.Same != 2 || out.Summary.Differ != 1 || out.Summary.NotRead != 0 || out.Run == "" || len(out.Readback) != 1 {
		t.Errorf("result %+v", out)
	}
	if len(out.Differences) != 1 || out.Differences[0].RoomType != "TWB" || out.Differences[0].Diff != 1 {
		t.Errorf("differences %+v", out.Differences)
	}
	var stats int
	for _, c := range calls {
		if strings.HasPrefix(c, "POST /oauth/v1/tokens") {
			continue
		}
		if !strings.HasPrefix(c, "GET ") {
			t.Errorf("not a GET: %s", c)
		}
		if strings.Contains(c, "inventoryStatistics") {
			stats++
			if !strings.HasSuffix(c, " 2026-12-01 2026-12-01") {
				t.Errorf("range %s", c)
			}
		}
	}
	if stats != 1 {
		t.Errorf("calls %v", calls)
	}
	st, err := store.OpenReadOnly(storePath)
	if err != nil {
		t.Fatal(err)
	}
	counts, err := st.CallCount(context.Background(), out.Run)
	st.Close()
	if err != nil || counts[200] != 3 { // token, business date, statistics
		t.Errorf("logged calls %v %v", counts, err)
	}

	// Offline again: the saved read-back is used, nothing is sent.
	newHTTPClient = func() *http.Client { return &http.Client{Transport: noNetwork{t}} }
	code, again, _ := runAvailabilityCmd(t, env, storePath)
	if code != exitProblems || again.Summary.Differ != 1 || again.Summary.NotRead != 0 || again.BusinessDate != "2026-12-01" || again.Run != "" {
		t.Errorf("offline after refresh %+v", again)
	}
}

func TestMonitorAvailabilityUsage(t *testing.T) {
	for _, args := range [][]string{
		{"monitor", "availability"},
		{"monitor", "availability", "a.txt", "b.txt"},
		{"monitor", "availability", availFixture, "--from", "30-11-26"},
		{"monitor", "availability", availFixture, "--from", "2026-12-02", "--to", "2026-12-01"},
	} {
		var stdout, stderr bytes.Buffer
		if code := run(context.Background(), append([]string{"--store", filepath.Join(t.TempDir(), "s.db")}, args...), &stdout, &stderr); code != exitError {
			t.Errorf("%v: exit %d", args, code)
		}
	}
}

// TestMonitorAvailabilityBalance: with the extract the command adds the balance and the V5 check
// and writes balance.csv (no guest data); --room-types without the extract is refused.
func TestMonitorAvailabilityBalance(t *testing.T) {
	old := newHTTPClient
	newHTTPClient = func() *http.Client { return &http.Client{Transport: noNetwork{t}} }
	t.Cleanup(func() { newHTTPClient = old })
	dir := t.TempDir()
	extract := filepath.Join(dir, "futures.csv")
	os.WriteFile(extract, []byte("RESV_NAME_ID,CONFIRMATION_NO,RESV_STATUS,ARRIVAL,DEPARTURE,RATE_CODE,BLOCK_CODE,ROOM_CATEGORY_LABEL,BOOKED_ROOM_CATEGORY_LABEL,GUEST_NAME,ROOM\n"+
		"1,C1,RESERVED,30-NOV-26,02-DEC-26,BAR,,KGB,KGB,[GUEST-1],\n"+
		"2,C2,PROSPECT,30-NOV-26,01-DEC-26,BAR,,TWB,TWB,[GUEST-2],\n"), 0o644)
	storePath := filepath.Join(dir, "runs", "store.db")
	code, _, errOut := runAvailabilityCmd(t, filepath.Join(dir, "absent.env"), storePath, extract, "--room-types", "../v5avail/testdata/Room_type.txt")
	if code != exitProblems {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	var out struct {
		Balance struct {
			Known   struct{ RoomTypes bool }
			V5Check struct{ Cells, Explained int }
		}
		RoomTypes []struct{ Code string } // the comparison's cloud room types, not an input path
		Inputs    struct{ Extract, RoomTypes string }
		Out       string
	}
	var stdout, stderr bytes.Buffer
	availabilityToday = func() string { return "2026-11-08" }
	run(context.Background(), []string{"--env", filepath.Join(dir, "absent.env"), "--settings", filepath.Join(dir, "none.json"), "--mapping", filepath.Join(dir, "none"),
		"--store", storePath, "monitor", "availability", "--room-types", "../v5avail/testdata/Room_type.txt", availFixture, extract}, &stdout, &stderr)
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("%v: %s %s", err, stdout.String(), stderr.String())
	}
	// Fixture rooms KGB 5, TWB 3, KGA 4; report 5/3/2 then -2/0/4. Reservation 1 takes KGB both
	// nights (5−1 = 4 and 4 ≠ 5, −2), PROSPECT none: TWB 3 = 3, KGA 4 ≠ 2 then = 4.
	if !out.Balance.Known.RoomTypes || out.Balance.V5Check.Cells != 6 || out.Balance.V5Check.Explained != 2 ||
		out.Inputs.Extract == "" || out.Inputs.RoomTypes == "" || len(out.RoomTypes) != 3 {
		t.Errorf("balance %+v", out)
	}
	b, err := os.ReadFile(filepath.Join(out.Out, "balance.csv"))
	if err != nil || strings.Contains(string(b), "GUEST") || !strings.Contains(string(b), "v5check") {
		t.Errorf("balance.csv %v\n%s", err, b)
	}
	stdout.Reset()
	if code := run(context.Background(), []string{"--store", storePath, "monitor", "availability", availFixture, "--room-types", "x.txt"}, &stdout, &stderr); code != exitError {
		t.Errorf("--room-types without the extract: exit %d", code)
	}
}
