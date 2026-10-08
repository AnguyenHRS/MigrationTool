package ohip

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestReadOnly(t *testing.T) {
	var reached atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
	}))
	defer srv.Close()
	hc := &http.Client{Transport: ReadOnly(nil)}

	tests := []struct {
		method, path string
		allowed      bool
	}{
		{http.MethodGet, "/lov/v1/listOfValues/MarketCodes", true},
		{http.MethodHead, "/x", true},
		{http.MethodPost, "/oauth/v1/tokens", true},
		{http.MethodPost, "/crm/v1/profiles", false},
		{http.MethodPut, "/rsv/v1/hotels/AJM/reservations/1", false},
		{http.MethodDelete, "/crm/v1/profiles/1", false},
		{http.MethodPatch, "/x", false},
		{http.MethodPost, "/oauth/v1/tokens/../../crm/v1/profiles", false},
	}
	for _, tt := range tests {
		reached.Store(0)
		req, err := http.NewRequest(tt.method, srv.URL+tt.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := hc.Do(req)
		if resp != nil {
			resp.Body.Close()
		}
		if tt.allowed && (err != nil || reached.Load() != 1) {
			t.Errorf("%s %s: err = %v, reached = %d; want allowed", tt.method, tt.path, err, reached.Load())
		}
		if !tt.allowed && (err == nil || !strings.Contains(err.Error(), "read-only mode") || reached.Load() != 0) {
			t.Errorf("%s %s: err = %v, reached = %d; want refused before the network", tt.method, tt.path, err, reached.Load())
		}
	}
}
