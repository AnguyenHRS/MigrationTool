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

// TestRateShow: `rate show` reads a rate plan with its schedules, reports an unknown code as
// not found (exit 1) and sends nothing but reads.
func TestRateShow(t *testing.T) {
	var writes atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/v1/tokens", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
	})
	mux.HandleFunc("GET /rtp/v1/hotels/AJM/ratePlans/BAR", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"ratePlans":[{"ratePlanCode":"BAR","advancedDailyBase":true,"daily":false,
			"primaryDetails":{"baseType":"Flat","startSellDate":"2020-01-01"},"ratePlanScheduleInfo":{"schedulesDefined":true},
			"classifications":{"sourceCode":"TRP"},"controls":{"sell":{"minimumOccupancy":1,"maximumOccupancy":3}}}]}`)
	})
	mux.HandleFunc("GET /rtp/v1/hotels/AJM/ratePlans/BAR/schedules", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"ratePlanScheduleList":{"ratePlanSchedule":[{"ratePlanScheduleDetail":{"start":"2026-01-01","end":"2026-12-31",
			"roomTypeList":["PM"],"monday":true,"advancedBaseRateOffset":{"offset":0,"flatOrPercentage":"F"}}}]}}`)
	})
	mux.HandleFunc("GET /rtp/v1/hotels/AJM/ratePlans/NONE", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"title":"Not found","status":404}`)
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

	var stdout, stderr bytes.Buffer
	args := []string{"--env", env, "--settings", filepath.Join(t.TempDir(), "none.json"), "rate", "show", "BAR", "NONE"}
	code := run(context.Background(), args, &stdout, &stderr)
	if code != exitProblems {
		t.Fatalf("exit %d; stderr %s", code, stderr.String())
	}
	var got []struct {
		Code  string
		Found bool
		Plan  *struct {
			AdvancedDailyBase *bool
			BaseType          string
			SchedulesDefined  *bool
			SourceCode        string
			MinimumOccupancy  *int
			MaximumOccupancy  *int
			Schedules         []struct {
				Start, End             string
				RoomTypeList           []string
				Weekdays               map[string]bool
				AdvancedBaseRateOffset map[string]any
			}
		}
	}
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("%v\n%s", err, stdout.String())
	}
	if len(got) != 2 || !got[0].Found || got[1].Found || got[1].Plan != nil {
		t.Fatalf("got %s", stdout.String())
	}
	// Phase 40a: the header's source code and occupancy are read back.
	if p := got[0].Plan; p.SourceCode != "TRP" || p.MinimumOccupancy == nil || *p.MinimumOccupancy != 1 || *p.MaximumOccupancy != 3 {
		t.Errorf("source/occupancy %s", stdout.String())
	}
	p := got[0].Plan
	if !*p.AdvancedDailyBase || p.BaseType != "Flat" || !*p.SchedulesDefined || len(p.Schedules) != 1 ||
		p.Schedules[0].End != "2026-12-31" || !p.Schedules[0].Weekdays["monday"] || p.Schedules[0].Weekdays["sunday"] ||
		p.Schedules[0].AdvancedBaseRateOffset["flatOrPercentage"] != "F" {
		t.Errorf("plan %s", stdout.String())
	}
	if writes.Load() != 0 {
		t.Errorf("%d writes reached the cloud", writes.Load())
	}
	stdout.Reset()
	if code := run(context.Background(), []string{"rate"}, &stdout, &stderr); code != exitError {
		t.Errorf("no subcommand: exit %d", code)
	}
}
