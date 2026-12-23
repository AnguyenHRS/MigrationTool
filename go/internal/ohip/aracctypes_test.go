package ohip

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

// TestARAccountTypes (phase 62e): the hotel's active codes, read once per client; a failed or
// empty read is not kept.
func TestARAccountTypes(t *testing.T) {
	var calls []string
	answer := `{"listOfValues":{"items":[]}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		io.WriteString(w, answer)
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, stubTokens{})
	ctx := context.Background()
	if got, err := c.ARAccountTypes(ctx); err == nil {
		t.Errorf("empty list: %v", got)
	}
	answer = `{"listOfValues":{"items":[{"code":"COM"},{"code":"OLD","active":false},{"code":"DFT","active":true}]}}`
	for range 2 {
		got, err := c.ARAccountTypes(ctx)
		if err != nil || !slices.Equal(got, []string{"COM", "DFT"}) {
			t.Fatalf("types %v %v", got, err)
		}
	}
	want := "GET /lov/v1/listOfValues/hotels/AJM/arAccountTypes"
	if len(calls) != 2 || calls[1] != want {
		t.Errorf("calls %v, want two of %s", calls, want)
	}
}
