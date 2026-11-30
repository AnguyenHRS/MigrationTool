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
	"time"

	"oxi2ohip/internal/catalogue/catalogtest"
)

// TestValidateOffline: `validate <folder> --offline` on the samples prints a sorted JSON
// list in the contract's shape. Without a token file every posted card is reported; the
// samples have warnings only, so the exit code is 0.
func TestValidateOffline(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	os.WriteFile(settings, []byte(`{"hotelTimeZone": "Asia/Bangkok", "defaultLanguage": "E"}`), 0o644)
	args := []string{
		"--env", filepath.Join(dir, "missing.env"), "--settings", settings, "--tokens", filepath.Join(dir, "none.csv"),
		"--mapping", "../../../mapping", "--catalogue", "../../../testdata/catalogue",
		"validate", nonRateSamples(t), "--offline", "--subfolders",
	}
	var stdout, stderr bytes.Buffer
	// An explicitly named token file must exist.
	if code := run(context.Background(), args, &stdout, &stderr); code != exitError {
		t.Fatalf("missing --tokens file: exit %d", code)
	}
	args[5] = "tokens.csv" // the default name, absent here: allowed, every card is reported
	stdout.Reset()
	stderr.Reset()
	code := run(context.Background(), args, &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("exit %d; stderr %s", code, stderr.String())
	}
	var issues []map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &issues); err != nil {
		t.Fatalf("output: %v\n%s", err, stdout.String())
	}
	allowed := map[string]bool{"code": true, "entity": true, "field": true, "file": true, "problem": true, "severity": true, "srcId": true}
	cards, commission := 0, false
	for _, i := range issues {
		for k := range i {
			if !allowed[k] {
				t.Fatalf("key %q is not in the contract: %v", k, i)
			}
		}
		if i["severity"] != "warning" {
			t.Errorf("samples have warnings only: %v", i)
		}
		// field is left out when empty (the folder-level resort warning of phase 50 has none:
		// the samples hold exports of several V5 resorts).
		if f, _ := i["field"].(string); strings.HasPrefix(f, "ResCreditCard") {
			cards++
		}
		commission = commission || i["code"] == "18%"
	}
	if cards != 40 || !commission {
		t.Errorf("want 40 cards without a token and the 18%% commission warning; cards=%d commission=%v", cards, commission)
	}
	// Any issue with a code (the first one sorted is the folder-level resort warning, phase 50).
	if !strings.HasPrefix(stdout.String(), "[\n  {\n    \"") || !strings.Contains(stdout.String(), "\n  {\n    \"code\"") {
		t.Errorf("want sorted keys and 2-space indent:\n%.80s", stdout.String())
	}

}

// An error-severity issue gives exit 1.
func TestValidateExitOnError(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "bad.xml"), []byte("<nope/>"), 0o644)
	os.WriteFile(filepath.Join(dir, "ok.xml"), []byte(`<Profile xmlns="profile.fidelio.5.0" profileType="GUEST">`+
		`<IndividualName><nameSur>Phua</nameSur></IndividualName><mfResort>AJM</mfResort><mfResortProfileID>1</mfResortProfileID></Profile>`), 0o644)
	var stdout, stderr bytes.Buffer
	args := []string{"--env", filepath.Join(dir, "missing.env"), "--settings", filepath.Join(dir, "none.json"),
		"--mapping", "../../../mapping", "validate", dir, "--offline"}
	if code := run(context.Background(), args, &stdout, &stderr); code != exitProblems || !strings.Contains(stdout.String(), `"entity": "file"`) {
		t.Errorf("exit %d, out %s, err %s", code, stdout.String(), stderr.String())
	}
}

// TestValidateStopped: a cancelled context (Stop in the app) ends validate with an error and no
// list, rather than checking every file to the end.
func TestValidateStopped(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var stdout, stderr bytes.Buffer
	args := []string{"--env", filepath.Join(dir, "missing.env"), "--settings", filepath.Join(dir, "none.json"),
		"--mapping", "../../../mapping", "--catalogue", "../../../testdata/catalogue", "validate", nonRateSamples(t), "--offline"}
	if code := run(ctx, args, &stdout, &stderr); code != exitError || stdout.Len() != 0 {
		t.Errorf("exit %d, out %.80s, err %s", code, stdout.String(), stderr.String())
	}
}

// fakePreflightOHIP serves the token, the business date, getBlocks and inventoryStatistics
// over TLS, with every other path going to the fake catalogue. Every room type has
// availableRooms rooms on every night. It records the method and path of each call.
func fakePreflightOHIP(t *testing.T, availableRooms int) (string, *[]string) {
	t.Helper()
	var calls []string
	var mu sync.Mutex
	record := func(r *http.Request) {
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path)
		mu.Unlock()
	}
	// Every cloud room type the samples map to.
	var rtMap struct{ Collection map[string][]string }
	if err := json.Unmarshal(mustReadFile(t, "../../../mapping/RoomTypesMapping.json"), &rtMap); err != nil {
		t.Fatal(err)
	}
	var roomTypes []string
	for rt := range rtMap.Collection {
		roomTypes = append(roomTypes, rt)
	}
	fake := &catalogtest.Server{}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { record(r); fake.Handler().ServeHTTP(w, r) })
	mux.HandleFunc("POST /oauth/v1/tokens", func(w http.ResponseWriter, r *http.Request) {
		record(r)
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
	})
	// Package forecast groups (phase 15): DIN only, so the BFADV sample's BKF is unknown.
	mux.HandleFunc("GET /rtp/v1/hotels/AJM/packageForecastGroups", func(w http.ResponseWriter, r *http.Request) {
		record(r)
		fmt.Fprint(w, `{"hotelPackageForecastGroups":[{"code":"DIN"}]}`)
	})
	mux.HandleFunc("GET /bof/v1/hotels/AJM/businessDate", func(w http.ResponseWriter, r *http.Request) {
		record(r)
		fmt.Fprint(w, `{"hotels":[{"hotelId":"AJM","businessDate":"2026-01-01"}]}`)
	})
	mux.HandleFunc("GET /blk/v1/blocks", func(w http.ResponseWriter, r *http.Request) {
		record(r)
		fmt.Fprint(w, `{"blockSummaries":{"blockInfo":[]}}`)
	})
	mux.HandleFunc("GET /inv/v1/hotels/AJM/inventoryStatistics", func(w http.ResponseWriter, r *http.Request) {
		record(r)
		q := r.URL.Query()
		start, _ := time.Parse(time.DateOnly, q.Get("dateRangeStart"))
		end, _ := time.Parse(time.DateOnly, q.Get("dateRangeEnd"))
		var days []string
		for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
			days = append(days, fmt.Sprintf(`{"statisticDate":%q,"inventory":[{"code":"AvailableRooms","value":%d}]}`, d.Format(time.DateOnly), availableRooms))
		}
		all := strings.Join(days, ",")
		rows := []string{fmt.Sprintf(`{"statCategoryCode":"HotelCode","statCode":"AJM","statisticDate":[%s]}`, all)}
		for _, rt := range roomTypes {
			rows = append(rows, fmt.Sprintf(`{"statCategoryCode":"HotelRoomCode","statCode":%q,"statisticDate":[%s]}`, rt, all))
		}
		fmt.Fprintf(w, `[{"reportCode":"RoomsAvailabilitySummary","statistics":[%s]}]`, strings.Join(rows, ","))
	})
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	old := newHTTPClient
	newHTTPClient = srv.Client
	t.Cleanup(func() { newHTTPClient = old })
	// httptest listens on 127.0.0.1, which is not a UAT host.
	return writeEnv(t, srv.URL, "ALLOW_PRODUCTION=true\n"), &calls
}

// TestValidateOnline: phase 7b acceptance. `validate <folder>` adds the availability
// shortfalls of the run, per night, for the house and per room type, and only reads.
func TestValidateOnline(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	os.WriteFile(settings, []byte(`{"hotelTimeZone": "Asia/Bangkok", "defaultLanguage": "E"}`), 0o644)
	base := []string{"--settings", settings, "--store", filepath.Join(dir, "runs", "store.db"), "--mapping", "../../../mapping"}

	t.Run("shortfalls with the snapshot catalogue", func(t *testing.T) {
		env, calls := fakePreflightOHIP(t, 0)
		args := append(append([]string{"--env", env}, base...), "--catalogue", "../../../testdata/catalogue", "validate", nonRateSamples(t), "--subfolders")
		var stdout, stderr bytes.Buffer
		if code := run(context.Background(), args, &stdout, &stderr); code != exitProblems {
			t.Fatalf("exit %d; stderr %s", code, stderr.String())
		}
		var issues []map[string]any
		if err := json.Unmarshal(stdout.Bytes(), &issues); err != nil {
			t.Fatal(err)
		}
		fields := map[string]int{}
		for _, i := range issues {
			if i["entity"] == "availability" {
				fields[i["field"].(string)]++
				if i["severity"] != "error" || !strings.HasPrefix(i["problem"].(string), "2026-") {
					t.Errorf("availability finding: %v", i)
				}
			}
		}
		if fields["house"] == 0 || fields["roomType"] == 0 {
			t.Errorf("want house and room-type shortfalls, got %v", fields)
		}
		inv := 0
		for _, c := range *calls {
			if !strings.HasPrefix(c, "GET ") && c != "POST /oauth/v1/tokens" {
				t.Errorf("validate changed the cloud: %s", c)
			}
			if strings.HasPrefix(c, "GET /blk/") {
				t.Errorf("no sample has a block, yet %s", c)
			}
			if strings.Contains(c, "inventoryStatistics") {
				inv++
			}
		}
		if inv == 0 {
			t.Error("availability not read")
		}
		if _, err := os.Stat(filepath.Join(dir, "runs", "store.db")); !os.IsNotExist(err) {
			t.Error("validate created the job store")
		}
	})

	t.Run("enough rooms", func(t *testing.T) {
		env, _ := fakePreflightOHIP(t, 999)
		args := append(append([]string{"--env", env}, base...), "--catalogue", "../../../testdata/catalogue", "validate", nonRateSamples(t), "--subfolders")
		var stdout, stderr bytes.Buffer
		if code := run(context.Background(), args, &stdout, &stderr); code != exitOK || strings.Contains(stdout.String(), `"availability"`) {
			t.Errorf("exit %d; %s", code, stderr.String())
		}
	})

	t.Run("live catalogue without --catalogue", func(t *testing.T) {
		env, calls := fakePreflightOHIP(t, 999)
		args := append(append([]string{"--env", env}, base...), "validate", nonRateSamples(t), "--subfolders")
		var stdout, stderr bytes.Buffer
		// The fake cloud's lists differ from the snapshot, so some sample codes fail to
		// resolve (exit 1); the GETs on /lov/ show the live lists were used.
		if code := run(context.Background(), args, &stdout, &stderr); code != exitProblems || strings.Contains(stderr.String(), "no --catalogue") {
			t.Errorf("exit %d; %s", code, stderr.String())
		}
		lov := false
		for _, c := range *calls {
			lov = lov || strings.HasPrefix(c, "GET /lov/")
		}
		if !lov {
			t.Error("live catalogue not fetched")
		}
	})
}

// TestValidateFiles: --files writes each file's outcome; the issue list on stdout is the
// same. The package samples online: one forecast group is not in the cloud (Failed), the other
// packages are Ready (each has a detail left after the business date).
func TestValidateFiles(t *testing.T) {
	env, _ := fakePreflightOHIP(t, 0)
	folder := packageSampleFolder(t)
	out := filepath.Join(t.TempDir(), "files.json")
	args := packageArgs(t, packageCatalogue(t), "validate", folder, "--files", out)
	args[1] = env
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), args, &stdout, &stderr); code != exitProblems {
		t.Fatalf("exit %d; stderr %s", code, stderr.String())
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var files map[string]string
	if err := json.Unmarshal(raw, &files); err != nil {
		t.Fatal(err)
	}
	count := map[string]int{}
	for f, o := range files {
		count[o]++
		if !strings.HasSuffix(f, ".xml") {
			t.Errorf("not a file: %s", f)
		}
	}
	if len(files) != 4 || count["Failed"] != 1 || count["Ready"] != 3 {
		t.Errorf("outcomes %s", raw)
	}
}
