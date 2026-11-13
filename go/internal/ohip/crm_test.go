package ohip

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestSearchProfileIDsEncoding: known bug 6. A group name with * and / is URL-encoded and
// the wildcard stripped; empty fields are not sent.
func TestSearchProfileIDsEncoding(t *testing.T) {
	var raw string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw = r.URL.RawQuery
		io.WriteString(w, `{"profileSummaries":{"profileInfo":[
			{"profileIdList":[{"type":"CorporateId","id":"C1"},{"type":"Profile","id":"901"}]},
			{"profileIdList":[{"type":"Profile","id":"902"}]}]}}`)
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, stubTokens{})
	ids, err := c.SearchProfileIDs(context.Background(), ProfileQuery{
		ProfileType: "Group", Name: "Goldenbell / HK*180", BirthDate: "1980-02-03", Phone: "+66 1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(ids, ",") != "901,902" {
		t.Errorf("ids = %v", ids)
	}
	for _, want := range []string{"profileName=Goldenbell+%2F+HK180", "profileType=Group", "birthDate=1980-02-03", "phone=%2B66+1", "hotelId=AJM", "limit=20"} {
		if !strings.Contains(raw, want) {
			t.Errorf("query %q lacks %q", raw, want)
		}
	}
	for _, absent := range []string{"*", "%2A", "givenName", "email"} {
		if strings.Contains(raw, absent) {
			t.Errorf("query %q contains %q", raw, absent)
		}
	}
}

func TestSearchProfileIDsNoContent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	defer srv.Close()
	ids, err := newTestClient(t, srv.URL, stubTokens{}).SearchProfileIDs(context.Background(), ProfileQuery{Name: "X"})
	if err != nil || ids != nil {
		t.Errorf("ids %v err %v", ids, err)
	}
}

// TestSearchProfileIDsPages: the search reads the following pages while OPERA Cloud says
// there are more (phase 22a); more than 200 hits is an error, never a short list.
func TestSearchProfileIDsPages(t *testing.T) {
	page := func(first, n int, more bool) string {
		var infos []string
		for i := 0; i < n; i++ {
			infos = append(infos, fmt.Sprintf(`{"profileIdList":[{"type":"Profile","id":"%d"}]}`, first+i))
		}
		return fmt.Sprintf(`{"profileSummaries":{"profileInfo":[%s],"hasMore":%v}}`, strings.Join(infos, ","), more)
	}
	t.Run("three pages", func(t *testing.T) {
		var offsets []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			o := r.URL.Query().Get("offset")
			offsets = append(offsets, o)
			switch o {
			case "":
				io.WriteString(w, page(1, 20, true))
			case "20":
				io.WriteString(w, page(21, 20, true))
			default:
				io.WriteString(w, page(41, 3, false))
			}
		}))
		defer srv.Close()
		ids, err := newTestClient(t, srv.URL, stubTokens{}).SearchProfileIDs(context.Background(), ProfileQuery{Name: "Nguyen"})
		if err != nil || len(ids) != 43 || ids[0] != "1" || ids[42] != "43" || strings.Join(offsets, ",") != ",20,40" {
			t.Errorf("%d ids, offsets %v, err %v", len(ids), offsets, err)
		}
	})
	t.Run("more than 200", func(t *testing.T) {
		calls := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			io.WriteString(w, page(calls*20, 20, true))
		}))
		defer srv.Close()
		ids, err := newTestClient(t, srv.URL, stubTokens{}).SearchProfileIDs(context.Background(), ProfileQuery{Name: "Nguyen"})
		if err == nil || ids != nil || calls != 10 || !strings.Contains(err.Error(), "more than 200 profiles") {
			t.Errorf("%d ids, %d calls, err %v", len(ids), calls, err)
		}
	})
}

// TestSearchProfileIDsKeyword: the V5 ID stamp search sends the keyword value (phase 22b).
func TestSearchProfileIDsKeyword(t *testing.T) {
	var raw string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw = r.URL.RawQuery
		w.WriteHeader(204)
	}))
	defer srv.Close()
	if _, err := newTestClient(t, srv.URL, stubTokens{}).SearchProfileIDs(context.Background(), ProfileQuery{ProfileType: "Guest", Keyword: "49463"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"keyword=49463", "profileType=Guest"} {
		if !strings.Contains(raw, want) {
			t.Errorf("query %q lacks %q", raw, want)
		}
	}
	if strings.Contains(raw, "profileName") {
		t.Errorf("query %q has a name", raw)
	}
}

// TestProfileStayCount: past and future reservations of the profile are counted from
// getProfile with the two stay fetch instructions; a profile without any gives 0.
func TestProfileStayCount(t *testing.T) {
	var raw string
	body := `{"profileDetails":{"stayReservationInfoList":{
		"historyList":{"reservationInfo":[{},{}],"totalResults":5},
		"futureList":{"reservationInfo":[{}]}}}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw = r.URL.Path + "?" + r.URL.RawQuery
		io.WriteString(w, body)
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, stubTokens{})
	n, err := c.ProfileStayCount(context.Background(), "901")
	if err != nil || n != 6 {
		t.Errorf("n = %d, err %v", n, err)
	}
	for _, want := range []string{"/profiles/901?", "fetchInstructions=HistoryReservation", "fetchInstructions=FutureReservation", "hotelId=AJM"} {
		if !strings.Contains(raw, want) {
			t.Errorf("request %q lacks %q", raw, want)
		}
	}
	body = `{"profileDetails":{}}`
	if n, err := c.ProfileStayCount(context.Background(), "901"); err != nil || n != 0 {
		t.Errorf("no history: n = %d, err %v", n, err)
	}
}

// TestCreateProfile: the ID comes from the Location header; a 4xx is definite, a 5xx or a
// 201 without Location is not (the caller must verify).
func TestCreateProfile(t *testing.T) {
	tests := []struct {
		name, op, path string
		status         int
		location, body string
		wantID         string
		definite       bool
		wantErr        string
	}{
		{"guest", "postProfile", "/crm/v1/profiles", 201, "https://h/crm/v1/profiles/123456", "", "123456", false, ""},
		{"company", "postCompanyProfile", "/crm/v1/companies", 201, "/crm/v1/companies/77/", "", "77", false, ""},
		{"rejected", "postProfile", "/crm/v1/profiles", 400, "", `{"title":"Invalid value of: givenName","o:errorCode":"OPERAWS-GEN01346"}`, "", true, "HTTP 400 (Invalid value of: givenName; OPERAWS-GEN01346)"},
		{"server error", "postProfile", "/crm/v1/profiles", 500, "", `{"title":"boom"}`, "", false, "HTTP 500"},
		{"no location", "postProfile", "/crm/v1/profiles", 201, "", "", "", false, "Location"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got *http.Request
			var gotBody []byte
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = r
				gotBody, _ = io.ReadAll(r.Body)
				if tt.location != "" {
					w.Header().Set("Location", tt.location)
				}
				w.WriteHeader(tt.status)
				io.WriteString(w, tt.body)
			}))
			defer srv.Close()
			id, err := newTestClient(t, srv.URL, stubTokens{}).CreateProfile(context.Background(), tt.op, []byte(`{"x":1}`))
			if got.Method != "POST" || got.URL.Path != tt.path || string(gotBody) != `{"x":1}` || got.Header.Get("Content-Type") != "application/json" {
				t.Errorf("request %s %s %q %q", got.Method, got.URL.Path, gotBody, got.Header.Get("Content-Type"))
			}
			if id != tt.wantID {
				t.Errorf("id = %q", id)
			}
			if tt.wantErr == "" && err != nil || tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("err = %v, want %q", err, tt.wantErr)
			}
			if err != nil && Definite(err) != tt.definite {
				t.Errorf("Definite = %v", Definite(err))
			}
		})
	}
}

func TestGetProfileDetails(t *testing.T) {
	var raw string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw = r.URL.Path + "?" + r.URL.RawQuery
		io.WriteString(w, `{"profileDetails":{"profileType":"Guest"}}`)
	}))
	defer srv.Close()
	d, err := newTestClient(t, srv.URL, stubTokens{}).GetProfileDetails(context.Background(), "901")
	if err != nil || string(d) != `{"profileType":"Guest"}` {
		t.Fatalf("details %s err %v", d, err)
	}
	for _, want := range []string{"/crm/v1/profiles/901?", "fetchInstructions=Address", "fetchInstructions=Membership", "fetchInstructions=Profile", "fetchInstructions=Communication"} {
		if !strings.Contains(raw, want) {
			t.Errorf("request %q lacks %q", raw, want)
		}
	}
}

func TestARAccounts(t *testing.T) {
	var reqs []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqs = append(reqs, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		if r.Method == "POST" {
			w.Header().Set("Location", "https://h/ars/v1/hotels/AJM/accounts/5001")
			w.WriteHeader(201)
			return
		}
		io.WriteString(w, `{"accountsDetails":[{"accountId":{"id":"5000","type":"AccountId"},"accountNo":"CC0001","profileId":{"id":"901","type":"Profile"}}]}`)
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, stubTokens{})
	accs, err := c.FindARAccounts(context.Background(), "CC0001")
	if err != nil || len(accs) != 1 || accs[0] != (ARAccount{ID: "5000", AccountNo: "CC0001", ProfileID: "901"}) {
		t.Errorf("accounts %+v err %v", accs, err)
	}
	id, err := c.CreateARAccount(context.Background(), []byte(`{}`))
	if err != nil || id != "5001" {
		t.Errorf("id %q err %v", id, err)
	}
	if !strings.Contains(reqs[0], "GET /ars/v1/accounts?") || !strings.Contains(reqs[0], "accountNo=CC0001") || !strings.Contains(reqs[0], "hotelIds=AJM") || reqs[1] != "POST /ars/v1/hotels/AJM/accounts?" {
		t.Errorf("requests %v", reqs)
	}
}
