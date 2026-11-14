package cli

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/store"
)

// TestResolveApplySendsNothing: `resolve check` and `resolve apply` on a fake OPERA Cloud read
// only (every call is a GET, besides the token) and never send the record; a wrong day code
// writes nothing and does not show the right one; apply writes the pair done with the mark
// manual, `report --all` shows it, and a second apply changes nothing.
func TestResolveApplySendsNothing(t *testing.T) {
	var writes, reads atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/v1/tokens", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
	})
	mux.HandleFunc("GET /rsv/v1/hotels/AJM/reservations", func(w http.ResponseWriter, r *http.Request) {
		reads.Add(1)
		if r.URL.Query().Get("confirmationNumberList") != "C900" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		fmt.Fprint(w, `{"reservations":{"reservationInfo":[{"reservationIdList":[{"id":"R900","type":"Reservation"},{"id":"C900","type":"Confirmation"}],`+
			`"roomStay":{"arrivalDate":"2026-12-01","departureDate":"2026-12-03"}}],"hasMore":false}}`)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writes.Add(1) // anything else, a write above all, is refused and counted
		w.WriteHeader(http.StatusNotFound)
	})
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	old := newHTTPClient
	newHTTPClient = srv.Client
	t.Cleanup(func() { newHTTPClient = old })
	day := time.Date(2026, 11, 14, 9, 0, 0, 0, time.Local)
	oldToday := resolveToday
	resolveToday = func() time.Time { return day }
	t.Cleanup(func() { resolveToday = oldToday })

	dir := t.TempDir()
	env := writeEnv(t, srv.URL, "ALLOW_PRODUCTION=true\n")
	storePath := filepath.Join(dir, "runs", "store.db")
	st, err := store.Open(storePath)
	if err != nil {
		t.Fatal(err)
	}
	// The reservation was refused by OPERA Cloud; the user made it by hand.
	j, _ := st.Enqueue(context.Background(), store.EntityReservation, "5001", store.StepCreate, "a.xml", "h1")
	j, _ = st.Begin(context.Background(), j)
	st.Fail(context.Background(), j, "HTTP 400")
	st.Close()
	extract := filepath.Join(dir, "Future_Reservation.csv")
	csvFile := filepath.Join(dir, "resolve.csv")
	mustWrite(t, extract, "RESV_NAME_ID,CONFIRMATION_NO,RESV_STATUS,ARRIVAL,DEPARTURE,RATE_CODE,BLOCK_CODE,ROOM_CATEGORY_LABEL,BOOKED_ROOM_CATEGORY_LABEL\n"+
		"5001,100,RESERVED,01-DEC-26,03-DEC-26,BAR,,DXAK,DXAK\n")
	mustWrite(t, csvFile, "V5_CONFIRMATION,CLOUD_CONFIRMATION\n100,C900\n")

	runResolve := func(args ...string) (int, resolveSummary, string) {
		var stdout, stderr bytes.Buffer
		base := []string{"--env", env, "--settings", filepath.Join(dir, "none.json"), "--store", storePath, "resolve"}
		code := run(context.Background(), append(base, args...), &stdout, &stderr)
		var s resolveSummary
		json.Unmarshal(stdout.Bytes(), &s)
		return code, s, stderr.String()
	}
	if code, s, errOut := runResolve("check", "reservation", csvFile, extract); code != exitOK || s.Counts.Ready != 1 || s.Lines[0].CloudID != "R900" || s.Lines[0].V5ID != "5001" {
		t.Fatalf("check: exit %d %+v %s", code, s, errOut)
	}
	right := strconv.Itoa(config.DayCode(day))
	readsBefore := reads.Load()
	if code, _, errOut := runResolve("apply", "--code", "1", "reservation", csvFile, extract); code != exitError || !strings.Contains(errOut, "the day code is not right: nothing written") || strings.Contains(errOut, right) {
		t.Errorf("wrong code: exit %d %s", code, errOut)
	}
	if reads.Load() != readsBefore {
		t.Error("a wrong code read OPERA Cloud")
	}
	if code, s, errOut := runResolve("apply", "--code", right, "reservation", csvFile, extract); code != exitOK || s.Written == nil || *s.Written != 1 {
		t.Fatalf("apply: exit %d %+v %s", code, s, errOut)
	}
	if code, s, _ := runResolve("apply", "--code", right, "reservation", csvFile, extract); code != exitOK || *s.Written != 0 || s.Counts.Done != 1 {
		t.Errorf("second apply: exit %d %+v", code, s)
	}
	if writes.Load() != 0 {
		t.Errorf("%d calls other than the reads", writes.Load())
	}

	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"--store", storePath, "report", "--all"}, &out, &errOut); code != exitOK {
		t.Fatalf("report: %s", errOut.String())
	}
	var rep struct {
		CSV    string
		ByHand map[string]int `json:"byHand"`
	}
	json.Unmarshal(out.Bytes(), &rep)
	// TestReportByHand (phase 23d): the report counts the records resolved by hand, store-wide.
	if rep.ByHand["reservation"] != 1 || len(rep.ByHand) != 1 {
		t.Errorf("report byHand %v", rep.ByHand)
	}
	rows, err := csv.NewReader(bytes.NewReader(mustReadFile(t, rep.CSV))).ReadAll()
	if err != nil || len(rows) != 2 {
		t.Fatalf("report.csv %v %v", rows, err)
	}
	mark, status := slices.Index(rows[0], "mark"), slices.Index(rows[0], "status")
	if rows[1][mark] != "manual" || rows[1][status] != "done" {
		t.Errorf("report.csv %v", rows)
	}
}

// TestResolveCLIUsage: the kind, the extract and --code are checked before anything is read.
func TestResolveCLIUsage(t *testing.T) {
	for _, args := range [][]string{
		{"resolve"}, {"resolve", "check", "profile", "x.csv"}, {"resolve", "check", "block", "x.csv", "extract.csv"},
		{"resolve", "check", "--code", "1", "block", "x.csv"}, {"resolve", "template"},
	} {
		var stdout, stderr bytes.Buffer
		if code := run(context.Background(), args, &stdout, &stderr); code != exitError {
			t.Errorf("%v: exit %d", args, code)
		}
	}
}

func mustWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}
