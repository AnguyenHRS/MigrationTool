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
	"testing"
)

// roomReport writes a V5 Room Status report (.txt, tab-separated) with the given ALL lines
// ("room status") and a BLOCKED line repeating the first room.
func roomReport(t *testing.T, resort string, rooms ...string) string {
	t.Helper()
	var b strings.Builder
	b.WriteString("ROOM_RESV_STATUS_ORD\tROOM_RESV_STATUS_DESC\tOROOM\tROOM\tRESORT\tASSIGN_TYPE\tHK_STATUS\tROOM_TYPE\tHK_SECTION_CODE\tOCCUPANT_DISCREPANCY\tSHARED_YN\tFO_STATUS\tQUERY_TYPE\tRESV_STATUS_LIST\tROOM_STATUS\tSTATUS_PER_ROOM\tSHARE_FLAG\r\n")
	line := func(room, status, query string) {
		fmt.Fprintf(&b, "ABA\tDesc\t        %s        \t%s\t%s\t\tVAC\tKGB\t1.1\t9\tN\tVAC\t%s\t9\t%s\t\t \r\n", room, room, resort, query, status)
	}
	for _, r := range rooms {
		f := strings.Fields(r)
		line(f[0], f[1], "ALL")
	}
	line(strings.Fields(rooms[0])[0], "DI", "BLOCKED")
	b.WriteString("LOGO\r\n\r\n")
	p := filepath.Join(t.TempDir(), "Room_Status.txt")
	if err := os.WriteFile(p, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestUtilityCompareRoomStatus: `utility compare room-status` reads the report's ALL section and
// the cloud rooms (no PUT: the fake server fails on one), writes compare.json and compare.csv,
// and refuses a PDF and a report of another hotel before any cloud call.
func TestUtilityCompareRoomStatus(t *testing.T) {
	f, url := newFakeHousekeeping(t) // cloud: 0101 Clean, 0102 Clean, 0103 OutOfOrder
	env := writeEnv(t, url, "ALLOW_PRODUCTION=true\n")
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "Room_Status.csv")
	os.WriteFile(csvPath, []byte("RESORT,ROOM,ROOM_STATUS\nH,0101,CL\nH,0102,DI\n"), 0o644)
	runU := func(args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		base := []string{"--env", env, "--settings", filepath.Join(dir, "none.json"), "--mapping", t.TempDir(), "--store", filepath.Join(dir, "runs", "store.db"), "utility", "compare"}
		code := run(context.Background(), append(base, args...), &stdout, &stderr)
		return code, stdout.String(), stderr.String()
	}
	code, out, errOut := runU("room-status", csvPath, roomReport(t, "H", "0101 CL", "0102 DI", "0103 OO"))
	var got utilityComparison
	json.Unmarshal([]byte(out), &got)
	rows := map[string]string{}
	for _, r := range got.Rows {
		rows[r.Key] = r.Status + "|" + r.Report + "|" + r.CSV + "|" + r.Cloud
	}
	want := map[string]string{"0101": "Match|CL|CL|CL", "0102": "Cloud differs|DI|DI|CL", "0103": "Ignored|OO||OO"}
	if code != exitProblems || fmt.Sprint(rows) != fmt.Sprint(want) || got.Kind != "room-status" {
		t.Fatalf("exit %d rows %v: %s %s", code, rows, out, errOut)
	}
	if len(f.puts) != 0 {
		t.Errorf("compare sent a PUT: %v", f.puts)
	}
	if len(got.Totals) != 6 || got.Totals[0].Label != "CL" || got.Totals[0].Report != "1" || got.Totals[0].Cloud != "2" {
		t.Errorf("totals %+v", got.Totals)
	}
	b, err := os.ReadFile(filepath.Join(got.Out, "compare.csv"))
	if err != nil || !strings.Contains(string(b), "Cloud differs,,0102") || !strings.Contains(string(b), "STATUS TOTAL,,CL,,,1,1,2") {
		t.Errorf("compare.csv %v:\n%s", err, b)
	}

	if code, _, errOut = runU("room-status", csvPath, roomReport(t, "OTHER", "0101 CL")); code != exitError || !strings.Contains(errOut, "hotel OTHER, the export of hotel H") {
		t.Errorf("other hotel: exit %d %s", code, errOut)
	}
	pdf := filepath.Join(dir, "Room_Status.pdf")
	os.WriteFile(pdf, []byte("%PDF"), 0o644)
	if code, _, errOut = runU("room-status", csvPath, pdf); code != exitError || !strings.Contains(errOut, "not the PDF") {
		t.Errorf("pdf: exit %d %s", code, errOut)
	}
}

// TestUtilityCompareOutOfOrder: the business date's ranges are read even when no export line is
// open on it, so a room out of order only on the report and in OPERA Cloud is found.
func TestUtilityCompareOutOfOrder(t *testing.T) {
	var reads []string
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/v1/tokens", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
	})
	mux.HandleFunc("GET /bof/v1/hotels/AJM/businessDate", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"hotels":[{"hotelId":"AJM","businessDate":"2025-11-20"}]}`)
	})
	mux.HandleFunc("GET /lov/v1/listOfValues/OOSReasonsConfig", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"listOfValues":{"items":[{"code":"RN"}]}}`)
	})
	mux.HandleFunc("GET /hsk/v1/hotels/AJM/housekeepingOverview", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"housekeepingRoomInfo":{"hasMore":false,"housekeepingRooms":{"room":[{"roomId":"0101"},{"roomId":"0102"}]}}}`)
	})
	mux.HandleFunc("GET /hsk/v1/hotels/AJM/rooms/outOfOrderRooms", func(w http.ResponseWriter, r *http.Request) {
		reads = append(reads, r.URL.RawQuery)
		fmt.Fprint(w, `{"housekeepingRooms":{"room":[{"roomId":"0102","outOfOrder":[{"reasonCode":"RN","start":"2025-11-01","end":"2025-11-30","returnStatus":"Dirty"}]}]}}`)
	})
	mux.HandleFunc("GET /hsk/v1/hotels/AJM/rooms/outOfServiceRooms", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected call %s %s", r.Method, r.URL.Path) // nothing is posted
		w.WriteHeader(http.StatusNotFound)
	})
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	old := newHTTPClient
	newHTTPClient = func() *http.Client { c := *srv.Client(); return &c }
	t.Cleanup(func() { newHTTPClient = old })
	env := writeEnv(t, srv.URL, "ALLOW_PRODUCTION=true\n")
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "OO_OS.csv")
	// The only line starts after the business date.
	os.WriteFile(csvPath, []byte("RESORT,ROOM,REASON_CODE,BEGIN_DATE,END_DATE,ROOM_STATUS,RETURN_STATUS,REPAIR_REMARKS,COMPLETED_DATE\nH,0101,RN,2025-12-01,2025-12-03,OO,DI,x,\n"), 0o644)
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--env", env, "--settings", filepath.Join(dir, "none.json"), "--mapping", t.TempDir(), "--store", filepath.Join(dir, "runs", "store.db"),
		"utility", "compare", "ooo-oos", csvPath, roomReport(t, "H", "0101 IP", "0102 OO")}, &stdout, &stderr)
	var got utilityComparison
	json.Unmarshal(stdout.Bytes(), &got)
	rows := map[string]string{}
	for _, r := range got.Rows {
		rows[r.Key] = r.Status + "|" + r.Report + "|" + r.CSV + "|" + r.Cloud
	}
	want := map[string]string{"0101": "Ignored|IP|OO RN 2025-12-01..2025-12-03|", "0102": "Missing in CSV|OO||OO RN 2025-11-01..2025-11-30"}
	if code != exitProblems || fmt.Sprint(rows) != fmt.Sprint(want) {
		t.Fatalf("exit %d rows %v: %s %s", code, rows, stdout.String(), stderr.String())
	}
	if len(reads) == 0 || !strings.Contains(reads[0], "2025-11-20") {
		t.Errorf("the business date was not read: %v", reads)
	}
}
