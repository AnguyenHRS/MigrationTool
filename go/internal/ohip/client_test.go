package ohip

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"oxi2ohip/internal/config"
)

type stubTokens struct{ err error }

func (s stubTokens) Token(context.Context) (string, error) { return "tok", s.err }

func newTestClient(t *testing.T, url string, tokens TokenProvider) *Client {
	t.Helper()
	cfg := config.Config{OHIPURL: url, AppKey: "appkey", HotelID: "AJM"}
	c, err := New(cfg, tokens, http.DefaultClient)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestGetBusinessDate(t *testing.T) {
	var got *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		fmt.Fprint(w, `{"hotels":[{"hotelId":"OTHER","businessDate":"2026-01-01"},{"hotelId":"AJM","businessDate":"2026-10-07"}]}`)
	}))
	defer srv.Close()

	date, err := newTestClient(t, srv.URL, stubTokens{}).GetBusinessDate(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if date != "2026-10-07" {
		t.Errorf("date = %q", date)
	}
	if got.URL.Path != "/bof/v1/hotels/AJM/businessDate" {
		t.Errorf("path = %q", got.URL.Path)
	}
	for h, want := range map[string]string{
		"Authorization": "Bearer tok", "x-app-key": "appkey", "x-hotelid": "AJM", "Content-Type": "application/json", "Accept": "application/json",
	} {
		if v := got.Header.Get(h); v != want {
			t.Errorf("header %s = %q, want %q", h, v, want)
		}
	}
}

func TestGetBusinessDateErrors(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		tokens  TokenProvider
		wantErr string
	}{
		{"hotel missing", 200, `{"hotels":[{"hotelId":"OTHER","businessDate":"2026-01-01"}]}`, stubTokens{}, "no business date for hotel AJM"},
		{"empty", 200, `{}`, stubTokens{}, "no business date"},
		{"no content", 204, ``, stubTokens{}, "HTTP 204"},
		{"problem", 403, `{"title":"Hotel not authorized","status":403}`, stubTokens{}, "HTTP 403 (Hotel not authorized)"},
		{"bad json", 200, `nope`, stubTokens{}, "decode response"},
		{"token error", 200, `{}`, stubTokens{err: errors.New("token request failed: HTTP 401")}, "HTTP 401"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				fmt.Fprint(w, tt.body)
			}))
			defer srv.Close()
			_, err := newTestClient(t, srv.URL, tt.tokens).GetBusinessDate(context.Background())
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("err = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

// TestProblemTextShapes: the OHIP error shapes seen so far, and a masked excerpt otherwise.
func TestProblemTextShapes(t *testing.T) {
	for body, want := range map[string]string{
		`{"title":"Bad","o:errorCode":"RSV01314","detail":"Payment method for Window 1 is required."}`: "Bad; RSV01314; Payment method for Window 1 is required.",
		`{"o:errorDetails":[{"title":"Invalid room","o:errorCode":"X"}]}`:                              "Invalid room",
		`{"errors":[{"shortText":"Rate not available","code":"RSV1"}]}`:                                "Rate not available; RSV1",
		`{"warnings":{"warning":[{"shortText":"Room taken"}]}}`:                                        "Room taken",
		`<html>Bad Request 4111111111111111</html>`:                                                    "answer: <html>Bad Request [number]</html>",
	} {
		if got := problemText([]byte(body)); got != want {
			t.Errorf("%s: got %q, want %q", body, got, want)
		}
	}
}
