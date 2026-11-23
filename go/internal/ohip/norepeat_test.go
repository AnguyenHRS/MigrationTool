package ohip

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"oxi2ohip/internal/config"
)

// TestRetryNoRepeat (phase 32l, review H2): a PUT marked NoRepeat is sent once after a 5xx, a
// try's timeout or a broken connection (OPERA may have stored it); 429 and 409 are still
// repeated (nothing was stored). Without the mark a PUT is repeated as before.
func TestRetryNoRepeat(t *testing.T) {
	tests := []struct {
		name     string
		noRepeat bool
		answer   string // status code, "timeout" or "drop"
		calls    int32  // with Attempts 3
	}{
		{"504 marked", true, "504", 1},
		{"500 marked", true, "500", 1},
		{"timeout marked", true, "timeout", 1},
		{"dropped marked", true, "drop", 1},
		{"429 marked", true, "429", 3},
		{"409 marked", true, "409", 3},
		{"504 unmarked", false, "504", 3},
		{"timeout unmarked", false, "timeout", 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				io.ReadAll(r.Body)
				switch tt.answer {
				case "timeout":
					time.Sleep(200 * time.Millisecond)
				case "drop":
					conn, _, _ := w.(http.Hijacker).Hijack()
					conn.Close()
				case "504":
					w.WriteHeader(504)
				case "500":
					w.WriteHeader(500)
				case "429":
					w.WriteHeader(429)
				case "409":
					w.WriteHeader(409)
				}
			}))
			defer srv.Close()
			p := fastRetry
			p.PerAttempt = 50 * time.Millisecond
			hc := &http.Client{Transport: Retry(&http.Transport{}, p)}
			ctx := context.Background()
			if tt.noRepeat {
				ctx = NoRepeat(ctx)
			}
			req, _ := http.NewRequestWithContext(ctx, "PUT", srv.URL, strings.NewReader(`{"a":1}`))
			resp, err := hc.Do(req)
			if err == nil {
				resp.Body.Close()
			}
			if calls.Load() != tt.calls {
				t.Errorf("%d calls, want %d (err %v)", calls.Load(), tt.calls, err)
			}
		})
	}
}

// TestAdditivePutsNoRepeat: each PUT that adds is marked NoRepeat by its wrapper (one call
// after a 504); a PUT that replaces (putBlock header) is still repeated.
func TestAdditivePutsNoRepeat(t *testing.T) {
	ctx := context.Background()
	body := []byte(`{}`)
	tests := []struct {
		name  string
		call  func(c *Client) error
		calls int32
	}{
		{"putRoutingInstructions", func(c *Client) error { return c.CreateRouting(ctx, "1", body) }, 1},
		{"keyword putProfile", func(c *Client) error { return c.AddProfileKeywords(ctx, "1", body) }, 1},
		{"note putProfile", func(c *Client) error { return c.AddProfileNote(ctx, "1", body) }, 1},
		{"note putBlock", func(c *Client) error { return c.AddBlockNote(ctx, "1", body) }, 1},
		{"comment putReservation", func(c *Client) error { return c.AddReservationComment(ctx, "1", body) }, 1},
		{"putBlockStatus", func(c *Client) error { return c.ChangeBlockStatus(ctx, "1", body) }, 1},
		{"putBlock header (repeated)", func(c *Client) error { return c.UpdateBlock(ctx, "1", body) }, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.WriteHeader(504)
			}))
			defer srv.Close()
			cfg := config.Config{OHIPURL: srv.URL, AppKey: "appkey", HotelID: "AJM"}
			c, err := New(cfg, stubTokens{}, &http.Client{Transport: Retry(http.DefaultTransport, fastRetry)})
			if err != nil {
				t.Fatal(err)
			}
			err = tt.call(c)
			var he *HTTPError
			if !errors.As(err, &he) || he.Status != 504 {
				t.Fatalf("err %v, want the 504", err)
			}
			if calls.Load() != tt.calls {
				t.Errorf("%d calls, want %d", calls.Load(), tt.calls)
			}
		})
	}
}
