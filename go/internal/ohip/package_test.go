package ohip

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestPackageCalls: getPackage counts only an exact code (404 and another code are "not
// found"), postPackage puts the code in the path with the body as given, and the forecast
// groups list keeps active codes only.
func TestPackageCalls(t *testing.T) {
	var got []string
	var posted string
	status, answer := 200, `{"packageCode":{"code":"BFADV","header":{}}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+r.URL.Path)
		switch {
		case r.Method == http.MethodPost:
			b, _ := io.ReadAll(r.Body)
			posted = string(b)
			w.WriteHeader(201)
		case strings.HasSuffix(r.URL.Path, "/packageForecastGroups"):
			if r.URL.Query().Get("limit") != "1000" {
				w.WriteHeader(400) // UAT: "The maximum limit for this API is 1000"
				return
			}
			io.WriteString(w, `{"hotelPackageForecastGroups":[{"code":"BKF"},{"code":"OLD","inactive":true},{"code":"DIN","inactive":false}]}`)
		default:
			w.WriteHeader(status)
			io.WriteString(w, answer)
		}
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, stubTokens{})
	ctx := context.Background()
	if found, err := c.GetPackage(ctx, "BFADV"); !found || err != nil {
		t.Errorf("exact code: %v %v", found, err)
	}
	answer = `{"packageCode":{"code":"BFADV2"}}`
	if found, err := c.GetPackage(ctx, "BFADV"); found || err != nil {
		t.Errorf("other code: %v %v", found, err)
	}
	status, answer = 404, `{}`
	if found, err := c.GetPackage(ctx, "BFADV"); found || err != nil {
		t.Errorf("404: %v %v", found, err)
	}
	if err := c.CreatePackage(ctx, "BFADV", []byte(`{"packageCode":{}}`)); err != nil || posted != `{"packageCode":{}}` {
		t.Errorf("create: %v %q", err, posted)
	}
	groups, err := c.GetPackageForecastGroups(ctx)
	if err != nil || len(groups) != 2 || !groups["BKF"] || !groups["DIN"] {
		t.Errorf("groups %v %v", groups, err)
	}
	want := "POST /rtp/v1/hotels/AJM/packages/BFADV"
	if len(got) != 5 || got[0] != "GET /rtp/v1/hotels/AJM/packages/BFADV" || got[3] != want || got[4] != "GET /rtp/v1/hotels/AJM/packageForecastGroups" {
		t.Errorf("calls %v", got)
	}
}
