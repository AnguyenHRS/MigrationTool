package ohip

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// TestOSEMListCounts: every list is one GET with the page limit UAT takes; totalResults counts a
// paged list, a 204 is an empty list, an error stays on its own list.
func TestOSEMListCounts(t *testing.T) {
	var mu sync.Mutex
	queries := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		queries[r.Method+" "+r.URL.Path] = r.URL.RawQuery
		mu.Unlock()
		switch r.URL.Path {
		case "/evm/config/v1/cateringEventTypes":
			fmt.Fprint(w, `{"eventTypes":[{"code":"BRK"},{"code":"LUN"}]}`)
		case "/evm/config/v1/hotels/AJM/cateringMenuItems":
			fmt.Fprint(w, `{"cateringMenuItems":[{},{}],"hasMore":true,"totalResults":50}`)
		case "/evm/config/v1/hotels/AJM/cateringMenus":
			fmt.Fprint(w, `{"menuList":[{}],"hasMore":true}`)
		case "/evm/config/v1/itemClasses":
			// Unfiltered, as UAT answers it: only the run's hotel is counted.
			fmt.Fprint(w, `{"itemClasses":[{"hotelId":"AJM","code":"BQT"},{"hotelId":"OTHER","code":"BQT"},{"hotelId":"AJM","code":"FB"}]}`)
		case "/evm/config/v1/hotels/AJM/cateringPackages":
			w.WriteHeader(http.StatusNoContent)
		case "/evm/config/v1/revenueTypes":
			http.Error(w, `{"title":"boom"}`, http.StatusBadRequest)
		default:
			fmt.Fprint(w, `{}`)
		}
	}))
	defer srv.Close()

	got := newTestClient(t, srv.URL, stubTokens{}).OSEMListCounts(context.Background())
	if len(got) != len(osemLists) {
		t.Fatalf("%d lists, want %d", len(got), len(osemLists))
	}
	by := map[string]OSEMList{}
	for _, l := range got {
		by[l.Name] = l
	}
	check := func(name string, count int, more bool, errPart string) {
		t.Helper()
		l := by[name]
		if l.Count != count || l.More != more || (errPart == "") != (l.Error == "") || !strings.Contains(l.Error, errPart) {
			t.Errorf("%s = %+v, want count %d more %v error %q", name, l, count, more, errPart)
		}
	}
	check("event types", 2, false, "")
	check("menu items", 50, false, "")
	check("menus", 1, true, "")
	check("item classes", 2, false, "")
	check("catering packages", 0, false, "")
	check("revenue types", 0, false, "getRevenueTypes: HTTP 400")
	check("rental codes", 0, false, "")

	for key := range queries {
		if !strings.HasPrefix(key, "GET ") {
			t.Errorf("non-GET call %s", key)
		}
	}
	for path, want := range map[string]string{
		"GET /evm/config/v1/hotels/AJM/functionSpaces":    "limit=100",
		"GET /evm/config/v1/hotels/AJM/cateringPackages":  "limit=25",
		"GET /evm/config/v1/hotels/AJM/cateringMenuItems": "limit=25",
	} {
		if q, ok := queries[path]; !ok || !strings.Contains(q, want) {
			t.Errorf("%s query %q, want %s", path, q, want)
		}
	}
	// The hotelId filter returns nothing on UAT: getItemClasses is sent without it.
	if q, ok := queries["GET /evm/config/v1/itemClasses"]; !ok || q != "" {
		t.Errorf("getItemClasses query %q (sent %v), want none", q, ok)
	}
}

func TestListCount(t *testing.T) {
	tests := []struct {
		body  string
		count int
		more  bool
		err   bool
	}{
		{`{"menuList":[{},{}]}`, 2, false, false},
		{`{}`, 0, false, false},
		{`{"menuList":null}`, 0, false, false},
		{`{"menuList":[{}],"totalResults":9}`, 9, false, false},
		{`{"menuList":[{},{}],"totalResults":1}`, 2, false, false},
		{`{"menuList":[{}],"hasMore":true}`, 1, true, false},
		{`{"menuList":{"a":1}}`, 0, false, true},
	}
	for _, tt := range tests {
		var body map[string]json.RawMessage
		if err := json.Unmarshal([]byte(tt.body), &body); err != nil {
			t.Fatal(err)
		}
		n, more, err := listCount(body, "menuList", "")
		if n != tt.count || more != tt.more || (err != nil) != tt.err {
			t.Errorf("%s: %d %v %v", tt.body, n, more, err)
		}
	}
	var body map[string]json.RawMessage
	json.Unmarshal([]byte(`{"menuList":[{"hotelId":"AJM"},{"hotelId":"X"},{}],"totalResults":40}`), &body)
	if n, more, err := listCount(body, "menuList", "AJM"); n != 1 || more || err != nil {
		t.Errorf("own hotel: %d %v %v", n, more, err)
	}
}

// TestGetEventRaw: getEvent asks for every part of the event; getEventsResources filters on the
// event ID. Both answers are kept as OPERA sent them.
func TestGetEventRaw(t *testing.T) {
	var eventQuery, resQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/evm/v1/hotels/AJM/events/123":
			eventQuery = r.URL.RawQuery
			fmt.Fprint(w, `{"event":{"x":1}}`)
		case "/evm/v1/hotels/AJM/eventsResources":
			resQuery = r.URL.RawQuery
			fmt.Fprint(w, `{"eventsResourcesList":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, stubTokens{})
	ev, err := c.GetEventRaw(context.Background(), "123")
	if err != nil || string(ev) != `{"event":{"x":1}}` {
		t.Fatalf("event %s %v", ev, err)
	}
	for _, want := range []string{"EventDetails", "Notes", "Revenues", "BlocksInfo", "SubEventsInfo"} {
		if !strings.Contains(eventQuery, "fetchInstructions="+want) {
			t.Errorf("getEvent query %q lacks %s", eventQuery, want)
		}
	}
	res, err := c.GetEventResourcesRaw(context.Background(), "123")
	if err != nil || string(res) != `{"eventsResourcesList":[]}` || resQuery != "eventIds=123" {
		t.Fatalf("resources %s %v query %q", res, err, resQuery)
	}
}
