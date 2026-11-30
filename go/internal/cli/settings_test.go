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

// fakeLists serves the token, the lists of `settings check` and the child buckets (OPERA
// Controls, phase 26a: 0-6, 7-12, 13-18 as on HRSSG), and records each call.
func fakeLists(t *testing.T) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var calls []string
	mux := http.NewServeMux()
	serve := func(pattern, body string) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			calls = append(calls, r.Method+" "+r.URL.Path)
			mu.Unlock()
			fmt.Fprint(w, body)
		})
	}
	serve("/oauth/v1/tokens", `{"access_token":"tok","expires_in":3600}`)
	serve("/lov/v1/listOfValues/Cashiers", `{"listOfValues":{"items":[{"code":"24","description":"MIGRATION"}]}}`)
	serve("/fof/config/v1/cashierDetails/cashiers", `{"cashiers":[]}`) // a cashier not in the list is looked up by ID (decisions.md 2026-11-30)
	serve("/lov/v1/listOfValues/hotels/AJM/paymentMethods", `{"listOfValues":{"items":[{"code":"CA"},{"code":"DF"}]}}`)
	serve("/lov/v1/listOfValues/hotels/AJM/transactionCodes", `{"listOfValues":{"items":[{"code":"9000"}]}}`)
	serve("/lov/v1/listOfValues/hotels/AJM/ratePlans", `{"listOfValues":{"items":[{"code":"CUTOFF"}]}}`)
	serve("/lov/v1/listOfValues/LanguageCodes", `{"listOfValues":{"items":[{"code":"E"},{"code":"EN"}]}}`)
	serve("/crm/config/v1/keywordTypes", `{"keywordTypes":[{"code":"HRSHK_V5"}]}`)
	serve("/ent/config/v1/settings", `{"groups":[{"groupName":"Rate Management","appSettings":[{"name":"CHILD_RATES","type":"Function","value":"Y","settings":[`+
		`{"name":"MIN_CHILD_AGE_BUCKET1","value":"0"},{"name":"MAX_CHILD_AGE_BUCKET1","value":"6"},{"name":"MIN_CHILD_AGE_BUCKET2","value":"7"},`+
		`{"name":"MAX_CHILD_AGE_BUCKET2","value":"12"},{"name":"MIN_CHILD_AGE_BUCKET3","value":"13"},{"name":"MAX_CHILD_AGE_BUCKET3","value":"18"}]}]}]}`)
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	old := newHTTPClient
	newHTTPClient = srv.Client
	t.Cleanup(func() { newHTTPClient = old })
	return srv, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), calls...) }
}

// TestSettingsCheckStampType (phase 48): a Keyword Type other than the one the job store's
// profiles are stamped with is a problem row (differs, exit 1), also when OPERA Cloud has it.
func TestSettingsCheckStampType(t *testing.T) {
	srv, _ := fakeLists(t)
	env := writeEnv(t, srv.URL, "ALLOW_PRODUCTION=true\n")
	dir := t.TempDir()
	path := filepath.Join(dir, "store.db")
	ctx := context.Background()
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	j, err := st.Enqueue(ctx, store.EntityProfile, "49463", store.StepCreate, "p.xml", "h")
	if err == nil {
		j, err = st.Begin(ctx, j)
	}
	if err == nil {
		_, err = st.Done(ctx, j, "900")
	}
	if err == nil {
		err = st.SetStampType(ctx, "OLD_V5")
	}
	st.Close()
	if err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(dir, "settings.json")
	os.WriteFile(settings, []byte(`{"v5IdKeywordType":"HRSHK_V5"}`), 0o600)
	var stdout, stderr bytes.Buffer
	code := run(ctx, []string{"--env", env, "--settings", settings, "--store", path, "settings", "check"}, &stdout, &stderr)
	var out []map[string]any
	json.Unmarshal(stdout.Bytes(), &out)
	var row map[string]any
	for _, f := range out {
		if f["key"] == "v5IdKeywordType" {
			row = f
		}
	}
	if code != exitProblems || row == nil || row["status"] != "differs" || !strings.Contains(fmt.Sprint(row["message"]), "1 profiles are stamped with OLD_V5") {
		t.Errorf("exit %d, row %v, stderr %s", code, row, stderr.String())
	}
}

func TestSettingsCheckCLI(t *testing.T) {
	srv, calls := fakeLists(t)
	env := writeEnv(t, srv.URL, "ALLOW_PRODUCTION=true\n")
	dir := t.TempDir()
	settings := func(body string) string {
		p := filepath.Join(dir, fmt.Sprintf("s%d.json", len(body)))
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	runCheck := func(path string) (int, []map[string]any, string) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"--env", env, "--settings", path, "settings", "check"}, &stdout, &stderr)
		var out []map[string]any
		if stdout.Len() > 0 {
			if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
				t.Fatalf("stdout %q: %v", stdout.String(), err)
			}
		}
		return code, out, stderr.String()
	}

	good := `{"cashierId":24,"migrationPaymentMethod":"DF","migrationTransactionCode":"9000","dueOutRatePlanCode":"CUTOFF","defaultPaymentMethod":"CA","defaultLanguage":"EN","v5IdKeywordType":"HRSHK_V5",` +
		`"childBuckets":[[0,6],[7,12],[13,18]],"childBucketsLoaded":"2026-11-16T10:30:00+07:00"}`
	code, out, stderr := runCheck(settings(good))
	if code != exitOK || len(out) != 8 || out[7]["key"] != "childBuckets" {
		t.Fatalf("exit %d, %d fields, stderr %s", code, len(out), stderr)
	}
	for _, f := range out {
		if f["status"] != "ok" {
			t.Errorf("%v", f)
		}
	}
	for _, c := range calls() {
		if !strings.HasPrefix(c, "GET ") && c != "POST /oauth/v1/tokens" {
			t.Errorf("not read-only: %s", c)
		}
	}

	code, out, _ = runCheck(settings(`{"cashierId":99,"migrationPaymentMethod":"XX","defaultLanguage":"FR"}`))
	if code != exitProblems {
		t.Fatalf("wrong values: exit %d", code)
	}
	st := map[string]any{}
	for _, f := range out {
		st[f["key"].(string)] = f["status"]
	}
	if st["cashierId"] != "notInCloud" || st["migrationPaymentMethod"] != "notInCloud" || st["defaultLanguage"] != "notInCloud" || st["dueOutRatePlanCode"] != "empty" || st["childBuckets"] != "notLoaded" {
		t.Errorf("statuses %v", st)
	}

	// Nothing set: no list read, only the child buckets (phase 26a); default buckets not loaded, exit 0.
	before := len(calls())
	code, out, _ = runCheck(settings(`{}`))
	if got := calls()[before:]; code != exitOK || len(out) != 8 || out[7]["status"] != "notLoaded" || strings.Contains(strings.Join(got, " "), "/lov/") || !strings.Contains(strings.Join(got, " "), "GET /ent/config/v1/settings") {
		t.Errorf("empty settings: exit %d, %d fields, calls %v", code, len(out), got)
	}

	// Loaded buckets that OPERA Cloud no longer has: differs, exit 1, OPERA Cloud's buckets given.
	code, out, _ = runCheck(settings(`{"childBuckets":[[0,5],[6,11]],"childBucketsLoaded":"2026-11-01T09:00:00Z"}`))
	if code != exitProblems || out[7]["status"] != "differs" || fmt.Sprint(out[7]["cloud"]) != "[[0 6] [7 12] [13 18]]" {
		t.Errorf("differs: exit %d, %v", code, out[7])
	}

	if code, _, stderr := runCheck(settings(`{"cashierId":"x"}`)); code != exitError || !strings.Contains(stderr, "settings check:") {
		t.Errorf("bad settings: exit %d, %s", code, stderr)
	}
	var so, se bytes.Buffer
	if code := run(context.Background(), []string{"settings", "show"}, &so, &se); code != exitError || !strings.Contains(se.String(), "usage: oxi2ohip settings check") {
		t.Errorf("unknown subcommand: exit %d, %s", code, se.String())
	}
}
