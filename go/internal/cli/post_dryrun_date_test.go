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
)

// Phase 62d (R-13): the dry run plans with OPERA Cloud's business date, as the post does.

// dateFake answers only the token and the business date ("" fails the read) and keeps every
// call, so a dry run that asks for more, or writes, is seen.
func dateFake(t *testing.T, date string) (env string, calls func() []string) {
	t.Helper()
	var mu sync.Mutex
	var got []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.Method+" "+r.URL.Path)
		mu.Unlock()
		switch {
		case r.URL.Path == "/oauth/v1/tokens":
			fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
		case r.URL.Path == "/bof/v1/hotels/AJM/businessDate" && date != "":
			fmt.Fprintf(w, `{"hotels":[{"hotelId":"AJM","businessDate":%q}]}`, date)
		default:
			http.Error(w, "no", http.StatusBadRequest)
		}
	}))
	t.Cleanup(srv.Close)
	old := newHTTPClient
	newHTTPClient = srv.Client
	t.Cleanup(func() { newHTTPClient = old })
	return writeEnv(t, srv.URL, "ALLOW_PRODUCTION=true\n"), func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), got...)
	}
}

// dryInput writes sample reservation files, each changed by its func, into one folder.
func dryInput(t *testing.T, edits map[string]func(string) string) string {
	t.Helper()
	in := t.TempDir()
	for id, edit := range edits {
		x := edit(string(mustReadFile(t, "../../../testdata/samples/reservation/"+id+".xml")))
		if err := os.WriteFile(filepath.Join(in, id+".xml"), []byte(x), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return in
}

func inHouse(x string) string {
	x = strings.Replace(x, `reservationStatusType="RESERVED"`, `reservationStatusType="INHOUSE"`, 1)
	return strings.Replace(x, "</RoomStay>", "<roomID>1209</roomID></RoomStay>", 1)
}

type dryOut struct {
	BusinessDate string
	Out          string
	Requests     int
	Operations   struct {
		CheckIns struct{ OtherDate, Planned int }
	}
	Skipped []struct{ SrcID, Entity, Reason string }
}

// dryRun runs `post --dry-run` on the folder; settings is added to the usual settings.
func dryRun(t *testing.T, env, settings, in string) (s dryOut, code int, stderr, runs string) {
	t.Helper()
	dir := t.TempDir()
	runs = filepath.Join(dir, "runs")
	file := filepath.Join(dir, "settings.json")
	os.WriteFile(file, []byte(`{"createProfileFromReservationXML": true, "hotelTimeZone": "Asia/Bangkok", "defaultLanguage": "E"`+settings+`}`), 0o644)
	var out, errOut bytes.Buffer
	code = run(context.Background(), []string{
		"--env", env, "--settings", file, "--store", filepath.Join(runs, "store.db"),
		"--mapping", "../../../mapping", "--catalogue", "../../../testdata/catalogue",
		"post", "--dry-run", in,
	}, &out, &errOut)
	if code != exitError {
		if err := json.Unmarshal(out.Bytes(), &s); err != nil {
			t.Fatalf("summary: %v\n%s\n%s", err, out.String(), errOut.String())
		}
	}
	return s, code, errOut.String(), runs
}

func TestDryRunBusinessDateCheckIns(t *testing.T) {
	env, calls := dateFake(t, "2026-06-14")
	in := dryInput(t, map[string]func(string) string{
		"30081651": inHouse, // arrived 13 June, still in house
		"30081652": func(x string) string { // arrives the day after the business date
			return inHouse(strings.ReplaceAll(strings.ReplaceAll(x, "2026-06-14", "2026-06-16"), "2026-06-13", "2026-06-15"))
		},
	})
	s, code, stderr, runs := dryRun(t, env, "", in)
	if code == exitError {
		t.Fatalf("exit %d; %s", code, stderr)
	}
	if s.BusinessDate != "2026-06-14" || s.Operations.CheckIns.Planned != 1 || s.Operations.CheckIns.OtherDate != 1 {
		t.Errorf("businessDate %q, check-ins %+v", s.BusinessDate, s.Operations.CheckIns)
	}
	want := "POST /oauth/v1/tokens,GET /bof/v1/hotels/AJM/businessDate"
	if got := strings.Join(calls(), ","); got != want {
		t.Errorf("calls %s, want %s", got, want)
	}
	if _, err := os.Stat(filepath.Join(runs, "store.db")); !os.IsNotExist(err) {
		t.Error("dry run created the job store")
	}
}

func TestDryRunBusinessDateRules(t *testing.T) {
	t.Run("stay over", func(t *testing.T) {
		env, _ := dateFake(t, "2026-06-20")
		s, code, stderr, _ := dryRun(t, env, "", dryInput(t, map[string]func(string) string{"30081651": func(x string) string { return x }}))
		if code == exitError {
			t.Fatalf("exit %d; %s", code, stderr)
		}
		for _, k := range s.Skipped {
			if k.Entity == "reservation" && k.SrcID == "30081651" {
				return
			}
		}
		t.Errorf("the finished stay is not skipped: %+v", s.Skipped)
	})
	t.Run("due out", func(t *testing.T) {
		env, _ := dateFake(t, "2026-06-15")
		s, code, stderr, _ := dryRun(t, env, `, "dueOutRatePlanCode": "AAC"`, dryInput(t, map[string]func(string) string{"30081651": inHouse}))
		if code == exitError {
			t.Fatalf("exit %d; %s", code, stderr)
		}
		files, _ := filepath.Glob(filepath.Join(s.Out, "requests", "*-reservation-30081651.json"))
		if len(files) == 0 {
			t.Fatalf("no reservation request in %s", s.Out)
		}
		body := string(mustReadFile(t, files[0]))
		for _, want := range []string{`"arrivalDate": "2026-06-15"`, `"departureDate": "2026-06-15"`, `"ratePlanCode": "AAC"`} {
			if !strings.Contains(body, want) {
				t.Errorf("day use: %s missing", want)
			}
		}
		if s.Operations.CheckIns.Planned != 1 {
			t.Errorf("check-ins %+v", s.Operations.CheckIns)
		}
	})
}

func TestDryRunBusinessDateReadFails(t *testing.T) {
	env, _ := dateFake(t, "")
	_, code, stderr, runs := dryRun(t, env, "", dryInput(t, map[string]func(string) string{"30081651": inHouse}))
	if code != exitError || !strings.Contains(stderr, "getBusinessDate") {
		t.Errorf("exit %d; %s", code, stderr)
	}
	if e, _ := os.ReadDir(runs); len(e) != 0 {
		t.Errorf("run folder written: %d entries", len(e))
	}
}

func TestDryRunNoEnv(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.env")
	s, code, stderr, _ := dryRun(t, missing, "", dryInput(t, map[string]func(string) string{"30081651": inHouse}))
	if code == exitError {
		t.Fatalf("exit %d; %s", code, stderr)
	}
	if s.BusinessDate != "" || s.Requests == 0 || !strings.Contains(stderr, "no business date") {
		t.Errorf("businessDate %q, %d requests; %s", s.BusinessDate, s.Requests, stderr)
	}
}
