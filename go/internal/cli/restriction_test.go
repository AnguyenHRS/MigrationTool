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

// TestRestrictionShow: `restriction show` reads the hotel restrictions (with --rate) and a
// block's (found by code), and sends nothing but reads.
func TestRestrictionShow(t *testing.T) {
	var writes atomic.Int32
	var rateParam string
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/v1/tokens", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
	})
	mux.HandleFunc("GET /par/v1/hotels/AJM/restrictions", func(w http.ResponseWriter, r *http.Request) {
		rateParam = r.URL.Query().Get("ratePlanCode")
		fmt.Fprint(w, `{"restrictionsByDateRange":{"restrictionsByDateRange":{"restrictionSets":[{"restrictionControl":{"ratePlanCode":"BNB"},
			"restrictionStatus":{"code":"Closed"},"actualTimeSpan":{"startDate":"2027-03-01","endDate":"2027-03-02"},"start":"2027-03-01","end":"2027-03-02","monday":true}]}}}`)
	})
	mux.HandleFunc("GET /blk/v1/blocks", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"blockSummaries":{"blockInfo":[{"block":{"blockCode":"GRP1","hotelId":"AJM"},"blockIdList":[{"id":"9001","type":"Block"}]}]}}`)
	})
	mux.HandleFunc("GET /blk/v1/blocks/9001/restrictions", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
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
	base := []string{"--env", env, "--settings", filepath.Join(t.TempDir(), "none.json"), "restriction", "show"}

	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), append(base, "2027-03-01", "2027-03-02", "--rate", "BNB"), &stdout, &stderr); code != exitOK {
		t.Fatalf("exit %d; stderr %s", code, stderr.String())
	}
	var got struct {
		Rate, Start, End string
		Restrictions     []struct {
			Code, RatePlanCode, Start, End string
			Days                           []bool
		}
	}
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("%v\n%s", err, stdout.String())
	}
	if rateParam != "BNB" || got.Rate != "BNB" || len(got.Restrictions) != 1 || got.Restrictions[0].Code != "Closed" ||
		got.Restrictions[0].RatePlanCode != "BNB" || !got.Restrictions[0].Days[0] {
		t.Errorf("hotel: %s", stdout.String())
	}

	stdout.Reset()
	if code := run(context.Background(), append(base, "--block", "GRP1", "2027-03-10", "2027-03-11"), &stdout, &stderr); code != exitOK {
		t.Fatalf("block: exit %d; stderr %s", code, stderr.String())
	}
	var blk struct {
		Block, BlockID string
		Restrictions   []any
	}
	if err := json.Unmarshal(stdout.Bytes(), &blk); err != nil || blk.BlockID != "9001" || blk.Restrictions == nil || len(blk.Restrictions) != 0 {
		t.Errorf("block: %v %s", err, stdout.String())
	}
	if writes.Load() != 0 {
		t.Errorf("%d writes reached the cloud", writes.Load())
	}
	for _, bad := range [][]string{{"2027-03-01"}, {"x", "2027-03-01"}, {"2027-03-01", "2027-03-02", "--rate", "A", "--block", "B"}} {
		if code := run(context.Background(), append(append([]string{}, base...), bad...), &stdout, &stderr); code != exitError {
			t.Errorf("%v: exit %d", bad, code)
		}
	}
}
