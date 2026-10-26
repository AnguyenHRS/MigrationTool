package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
)

// TestARAccounts: `ar accounts` reads every page of getAccounts for the hotel (GET only), passes the
// filters and prints the accounts sorted by number; none found = exit 1.
func TestARAccounts(t *testing.T) {
	var writes atomic.Int32
	var offsets []string
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/v1/tokens", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
	})
	mux.HandleFunc("GET /ars/v1/accounts", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("hotelIds") != "AJM" || q.Get("limit") != "20" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if q.Get("accountNo") == "NONE" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if q.Get("accountNo") == "CO002" {
			fmt.Fprint(w, `{"accountsDetails":[{"accountId":{"id":"12"},"accountNo":"CO002","accountName":"Beta","profileId":{"id":"702"}}],"hasMore":false}`)
			return
		}
		offsets = append(offsets, q.Get("offset"))
		// Page 1 is full (20 accounts) and says hasMore; page 2 ends the list.
		var details []string
		if q.Get("offset") == "" {
			for i := 20; i >= 1; i-- {
				details = append(details, fmt.Sprintf(`{"accountId":{"id":"%d"},"accountNo":"CO%03d","accountName":"N%d","profileId":{"id":"7%02d"}}`, i, i, i, i))
			}
			fmt.Fprintf(w, `{"accountsDetails":[%s],"hasMore":true}`, join(details))
			return
		}
		fmt.Fprint(w, `{"accountsDetails":[{"accountId":{"id":"99"},"accountNo":"AA1","accountName":"First","profileId":{"id":"799"}}],"hasMore":false}`)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writes.Add(1)
		}
		w.WriteHeader(http.StatusNotFound)
	})
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	old := newHTTPClient
	newHTTPClient = srv.Client
	t.Cleanup(func() { newHTTPClient = old })
	env := writeEnv(t, srv.URL, "ALLOW_PRODUCTION=true\n")

	runAR := func(args ...string) (int, []arAccountItem, string) {
		var stdout, stderr bytes.Buffer
		base := []string{"--env", env, "--settings", filepath.Join(t.TempDir(), "none.json"), "ar", "accounts"}
		code := run(context.Background(), append(base, args...), &stdout, &stderr)
		var out []arAccountItem
		json.Unmarshal(stdout.Bytes(), &out)
		return code, out, stderr.String()
	}
	code, out, errOut := runAR()
	if code != exitOK || len(out) != 21 || fmt.Sprint(offsets) != "[ 20]" {
		t.Fatalf("exit %d, %d accounts, offsets %v: %s", code, len(out), offsets, errOut)
	}
	if out[0] != (arAccountItem{AccountID: "99", AccountName: "First", AccountNo: "AA1", ProfileID: "799"}) || out[1].AccountNo != "CO001" {
		t.Errorf("not sorted by number: %+v %+v", out[0], out[1])
	}
	if code, out, _ := runAR("--no", "CO002"); code != exitOK || len(out) != 1 || out[0].AccountName != "Beta" {
		t.Errorf("--no: exit %d %+v", code, out)
	}
	if code, out, _ := runAR("--no", "NONE"); code != exitProblems || len(out) != 0 {
		t.Errorf("none: exit %d %+v", code, out)
	}
	if writes.Load() != 0 {
		t.Errorf("%d write calls", writes.Load())
	}
}

func join(parts []string) string {
	var b bytes.Buffer
	for i, p := range parts {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(p)
	}
	return b.String()
}
