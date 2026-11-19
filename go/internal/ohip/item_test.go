package ohip

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// itemServer answers getItemInventory with item BBC available 7 on every date of the asked
// window, and records the windows; failOn makes the window starting on that date fail.
func itemServer(t *testing.T, windows *[][2]string, failOn string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/inv/v1/hotels/AJM/itemInventory" || q.Get("sellInReservation") != "true" {
			t.Errorf("request %s", r.URL)
		}
		*windows = append(*windows, [2]string{q.Get("startDate"), q.Get("endDate")})
		if q.Get("startDate") == failOn {
			http.Error(w, `{"title":"The time span allowed by this API is 90 only"}`, http.StatusBadRequest)
			return
		}
		start, _ := time.Parse(time.DateOnly, q.Get("startDate"))
		end, _ := time.Parse(time.DateOnly, q.Get("endDate"))
		var inv []string
		for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
			inv = append(inv, fmt.Sprintf(`{"date":%q,"available":7}`, d.Format(time.DateOnly)))
		}
		fmt.Fprintf(w, `{"itemsInventory":[{"code":"BBC","name":"Baby cot","inventories":[%s]}]}`, strings.Join(inv, ","))
	}))
}

// TestItemAvailabilityWindows: a span over 90 days is asked in contiguous windows of at most 90
// days (OHIP refuses more) and the answers are merged; a short span is one call; a failed
// window fails the whole read.
func TestItemAvailabilityWindows(t *testing.T) {
	var windows [][2]string
	srv := itemServer(t, &windows, "")
	defer srv.Close()
	c := newTestClient(t, srv.URL, stubTokens{})

	// The PDXSIN case: 2026-11-19 .. 2028-04-01 is 500 dates: 5 windows of 90 and one of 50.
	got, err := c.ItemAvailability(context.Background(), "2026-11-19", "2028-04-01", []string{"BBC"})
	if err != nil {
		t.Fatal(err)
	}
	if len(windows) != 6 {
		t.Fatalf("%d windows, want 6: %v", len(windows), windows)
	}
	next := "2026-11-19"
	for _, w := range windows {
		start, _ := time.Parse(time.DateOnly, w[0])
		end, _ := time.Parse(time.DateOnly, w[1])
		if w[0] != next || end.Sub(start) > (itemMaxDays-1)*24*time.Hour {
			t.Errorf("window %v: want start %s and at most %d days", w, next, itemMaxDays)
		}
		next = end.AddDate(0, 0, 1).Format(time.DateOnly)
	}
	if windows[5][1] != "2028-04-01" {
		t.Errorf("last window %v must end on 2028-04-01", windows[5])
	}
	if n := len(got["BBC"]); n != 500 || got["BBC"]["2027-06-30"] != 7 || got["BBC"]["2028-04-01"] != 7 {
		t.Errorf("merged %d dates, want 500 with 7 available", n)
	}

	windows = nil
	if _, err := c.ItemAvailability(context.Background(), "2026-06-30", "2026-07-01", nil); err != nil || len(windows) != 1 {
		t.Errorf("short span: %d calls, err %v; want 1 call", len(windows), err)
	}
}

func TestItemAvailabilityWindowError(t *testing.T) {
	var windows [][2]string
	srv := itemServer(t, &windows, "2027-02-17") // the second window
	defer srv.Close()
	if _, err := newTestClient(t, srv.URL, stubTokens{}).ItemAvailability(context.Background(), "2026-11-19", "2028-04-01", nil); err == nil {
		t.Error("a failed window must fail the read")
	}
	if len(windows) != 2 {
		t.Errorf("stops at the failed window: %v", windows)
	}
}
