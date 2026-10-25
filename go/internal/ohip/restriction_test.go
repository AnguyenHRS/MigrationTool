package ohip

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestRestrictionCalls: the reads go to the par and blk paths with the date range (and rate),
// parse the restriction sets and block restrictions, and treat 204 as none; the creates send
// the body as given.
func TestRestrictionCalls(t *testing.T) {
	var got, posted []string
	status := http.StatusOK
	// The shape UAT answered (2026-10-25): restrictionsByDateRange twice; start/end cut to the
	// query window, actualTimeSpan the restriction's own span.
	answer := `{"restrictionsByDateRange":{"restrictionsByDateRange":{"restrictionSets":[` +
		`{"restrictionControl":{"house":false,"ratePlanCode":"BNB"},"restrictionStatus":{"code":"Closed"},"actualTimeSpan":{"startDate":"2027-02-20","endDate":"2027-03-05"},"start":"2027-03-01","end":"2027-03-03","monday":true,"sunday":true},` +
		`{"restrictionControl":{"house":true},"restrictionStatus":{"code":"ClosedForArrival"},"start":"2027-03-02","end":"2027-03-02"}],"hotelId":"AJM","hasMore":false}}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+r.URL.Path+"?"+r.URL.Query().Encode()) // sorted parameters
		if r.Method == http.MethodPost {
			b, _ := io.ReadAll(r.Body)
			posted = append(posted, string(b))
			w.WriteHeader(http.StatusCreated)
			return
		}
		w.WriteHeader(status)
		if status == http.StatusOK {
			io.WriteString(w, answer)
		}
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, stubTokens{})
	ctx := context.Background()

	hits, err := c.GetRestrictions(ctx, "2027-03-01", "2027-03-03", "BNB")
	if err != nil || len(hits) != 2 {
		t.Fatalf("hits %+v err %v", hits, err)
	}
	if h := hits[0]; h.Code != "Closed" || h.RatePlanCode != "BNB" || h.House || h.Start != "2027-02-20" || h.End != "2027-03-05" ||
		h.Days != [7]bool{true, false, false, false, false, false, true} {
		t.Errorf("first %+v", h)
	}
	if h := hits[1]; h.Code != "ClosedForArrival" || !h.House || h.RatePlanCode != "" || h.Start != "2027-03-02" || h.End != "2027-03-02" { // no actualTimeSpan: start/end
		t.Errorf("second %+v", h)
	}

	answer = `{"blockRestrictions":{"blockRestriction":[{"restrictionDate":{"timeSpan":{"startDate":"2027-03-10","endDate":"2027-03-11"},"monday":true,"tuesday":true,"wednesday":true,"thursday":true,"friday":true,"saturday":true,"sunday":true},"blockRestrictionStatus":{"code":"Closed"}}]}}`
	bh, err := c.GetBlockRestrictions(ctx, "4711", "2027-03-10", "2027-03-11")
	if err != nil || len(bh) != 1 || bh[0].Code != "Closed" || bh[0].Start != "2027-03-10" || bh[0].End != "2027-03-11" || bh[0].RoomType != "" ||
		bh[0].Days != [7]bool{true, true, true, true, true, true, true} {
		t.Errorf("block hits %+v err %v", bh, err)
	}

	status = http.StatusNoContent
	if hits, err := c.GetRestrictions(ctx, "2027-03-01", "2027-03-01", ""); err != nil || hits != nil {
		t.Errorf("204: %+v %v", hits, err)
	}
	if hits, err := c.GetBlockRestrictions(ctx, "4711", "2027-03-10", "2027-03-10"); err != nil || hits != nil {
		t.Errorf("block 204: %+v %v", hits, err)
	}
	if err := c.CreateRestriction(ctx, []byte(`{"restriction":{}}`)); err != nil {
		t.Error(err)
	}
	if err := c.CreateBlockRestriction(ctx, "4711", []byte(`{"createBlockRestriction":{}}`)); err != nil {
		t.Error(err)
	}
	want := []string{
		"GET /par/v1/hotels/AJM/restrictions?end=2027-03-03&ratePlanCode=BNB&restrictionSearchCriteriaStartDate=2027-03-01",
		"GET /blk/v1/blocks/4711/restrictions?endDate=2027-03-11&hotelId=AJM&startDate=2027-03-10",
		"GET /par/v1/hotels/AJM/restrictions?end=2027-03-01&restrictionSearchCriteriaStartDate=2027-03-01",
		"GET /blk/v1/blocks/4711/restrictions?endDate=2027-03-10&hotelId=AJM&startDate=2027-03-10",
		"POST /par/v1/hotels/AJM/restrictions?",
		"POST /blk/v1/blocks/4711/restrictions?",
	}
	if len(got) != len(want) {
		t.Fatalf("calls %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("call %d = %s, want %s", i, got[i], want[i])
		}
	}
	if posted[0] != `{"restriction":{}}` || posted[1] != `{"createBlockRestriction":{}}` {
		t.Errorf("bodies %v", posted)
	}
	if _, err := c.GetRestrictions(ctx, "x", "2027-03-01", ""); err == nil {
		t.Error("a bad date is an error")
	}
}

// TestRestrictionWindows: OPERA reads at most 90 days per call (UAT OPERAWS-ODE09998), so a
// longer range is read in windows and a restriction that both windows return is kept once.
func TestRestrictionWindows(t *testing.T) {
	var windows []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		windows = append(windows, q.Get("restrictionSearchCriteriaStartDate")+".."+q.Get("end"))
		io.WriteString(w, `{"restrictionsByDateRange":{"restrictionsByDateRange":{"restrictionSets":[{"restrictionControl":{"house":true},"restrictionStatus":{"code":"Closed"},"actualTimeSpan":{"startDate":"2027-03-30","endDate":"2027-04-02"},"start":"2027-03-30","end":"2027-04-02"}]}}}`)
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, stubTokens{})
	hits, err := c.GetRestrictions(context.Background(), "2027-01-01", "2027-05-01", "")
	if err != nil || len(hits) != 1 {
		t.Fatalf("hits %+v err %v", hits, err)
	}
	if got := strings.Join(windows, ","); got != "2027-01-01..2027-03-31,2027-04-01..2027-05-01" {
		t.Errorf("windows %s", got)
	}
	if _, err := c.GetRestrictions(context.Background(), "2027-02-01", "2027-01-01", ""); err == nil {
		t.Error("end before start is an error")
	}
}
