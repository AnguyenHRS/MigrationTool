package ohip

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestBreakShare: the break is a DELETE on the reservation's shares with no body, the share list
// not returned, and the rate availability check overridden (UAT RSV01491, 2026-11-02).
func TestBreakShare(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Method + " " + r.URL.Path + "?" + r.URL.Query().Encode()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, stubTokens{})
	if err := c.BreakShare(context.Background(), "934856"); err != nil {
		t.Fatal(err)
	}
	if want := "DELETE /rsv/v1/hotels/AJM/reservations/934856/shares?overrideRateAvailabilityCheck=true&returnShareReservations=false"; got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
}
