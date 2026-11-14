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

// fakeLists serves the token and the five lists of `settings check`, and records each call.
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
	serve("/lov/v1/listOfValues/hotels/AJM/paymentMethods", `{"listOfValues":{"items":[{"code":"CA"},{"code":"DF"}]}}`)
	serve("/lov/v1/listOfValues/hotels/AJM/transactionCodes", `{"listOfValues":{"items":[{"code":"9000"}]}}`)
	serve("/lov/v1/listOfValues/hotels/AJM/ratePlans", `{"listOfValues":{"items":[{"code":"CUTOFF"}]}}`)
	serve("/lov/v1/listOfValues/LanguageCodes", `{"listOfValues":{"items":[{"code":"E"},{"code":"EN"}]}}`)
	serve("/crm/config/v1/keywordTypes", `{"keywordTypes":[{"code":"HRSHK_V5"}]}`)
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	old := newHTTPClient
	newHTTPClient = srv.Client
	t.Cleanup(func() { newHTTPClient = old })
	return srv, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), calls...) }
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
	runCheck := func(path string) (int, []map[string]string, string) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"--env", env, "--settings", path, "settings", "check"}, &stdout, &stderr)
		var out []map[string]string
		if stdout.Len() > 0 {
			if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
				t.Fatalf("stdout %q: %v", stdout.String(), err)
			}
		}
		return code, out, stderr.String()
	}

	good := `{"cashierId":24,"migrationPaymentMethod":"DF","migrationTransactionCode":"9000","dueOutRatePlanCode":"CUTOFF","defaultPaymentMethod":"CA","defaultLanguage":"EN","v5IdKeywordType":"HRSHK_V5"}`
	code, out, stderr := runCheck(settings(good))
	if code != exitOK || len(out) != 7 {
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
	st := map[string]string{}
	for _, f := range out {
		st[f["key"]] = f["status"]
	}
	if st["cashierId"] != "notInCloud" || st["migrationPaymentMethod"] != "notInCloud" || st["defaultLanguage"] != "notInCloud" || st["dueOutRatePlanCode"] != "empty" {
		t.Errorf("statuses %v", st)
	}

	// Nothing set: no call at all, every field empty, exit 0.
	before := len(calls())
	code, out, _ = runCheck(settings(`{}`))
	if code != exitOK || len(out) != 7 || len(calls()) != before {
		t.Errorf("empty settings: exit %d, %d fields, %d calls", code, len(out), len(calls())-before)
	}

	if code, _, stderr := runCheck(settings(`{"cashierId":"x"}`)); code != exitError || !strings.Contains(stderr, "settings check:") {
		t.Errorf("bad settings: exit %d, %s", code, stderr)
	}
	var so, se bytes.Buffer
	if code := run(context.Background(), []string{"settings", "show"}, &so, &se); code != exitError || !strings.Contains(se.String(), "usage: oxi2ohip settings check") {
		t.Errorf("unknown subcommand: exit %d, %s", code, se.String())
	}
}
