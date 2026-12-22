package ohip

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// TestGetRatePlans (phase 61a): every rate with its sell period, over the pages as UAT serves
// them (hasMore, totalResults, the next offset; an offset past the end repeats the last page). An
// incomplete list is an error.
func TestGetRatePlans(t *testing.T) {
	const page = 2 // the fake cloud's page size, smaller than the limit asked for
	total, codes := 5, []string{"A", "B", "C", "D", "PROMO"}
	next := func(at int) string { return strconv.Itoa(at + page) }
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.Method != http.MethodGet || r.URL.Path != "/rtp/v1/ratePlans" || q.Get("hotelId") != "AJM" || q.Get("includeInactive") != "true" || q.Get("limit") != "100" {
			t.Errorf("%s %s", r.Method, r.URL)
		}
		asked = append(asked, q.Get("offset"))
		at, _ := strconv.Atoi(q.Get("offset"))
		if at >= len(codes) {
			at = (len(codes) - 1) / page * page
		}
		var rates []string
		for _, c := range codes[at:min(at+page, len(codes))] {
			rates = append(rates, fmt.Sprintf(`{"ratePlanCode":%q,"purgeDate":"2025-01-01 00:00:00.0","primaryDetails":{"description":{"defaultText":"Rate %s"},"startSellDate":"2025-03-01","endSellDate":"2025-03-31"}}`, c, c))
		}
		fmt.Fprintf(w, `{"ratePlanShortInfoList":{"ratePlanShortInfo":[%s],"hasMore":%v,"totalResults":%d,"offset":%s}}`,
			strings.Join(rates, ","), at+page < len(codes), total, next(at))
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, stubTokens{})

	got, err := c.GetRatePlans(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 5 || strings.Join(asked, ",") != "0,2,4" {
		t.Errorf("%d rates, offsets %v", len(got), asked)
	}
	if last := got[len(got)-1]; last.Code != "PROMO" || last.Description != "Rate PROMO" || last.SellStart != "2025-03-01" || last.SellEnd != "2025-03-31" {
		t.Errorf("last rate %+v", last)
	}

	total = 6 // OPERA Cloud counts one more than it gave
	if _, err := c.GetRatePlans(context.Background()); err == nil || !strings.Contains(err.Error(), "5 of 6 rates read") {
		t.Errorf("incomplete list: %v", err)
	}
	total, next = 5, func(at int) string { return strconv.Itoa(at) }
	if _, err := c.GetRatePlans(context.Background()); err == nil || !strings.Contains(err.Error(), "does not follow offset 0") {
		t.Errorf("paging that stands still: %v", err)
	}
}
