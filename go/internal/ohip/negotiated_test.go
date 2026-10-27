package ohip

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestNegotiatedRates: a profile's negotiated rates are read for the hotel (dates from
// start/end or newTimeSpan) and created with a POST to the hotel's negotiatedRates; 4xx is
// definite.
func TestNegotiatedRates(t *testing.T) {
	var got []*http.Request
	var posted []byte
	post := 201
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r)
		if r.Method == http.MethodPost {
			posted, _ = io.ReadAll(r.Body)
			w.WriteHeader(post)
			return
		}
		io.WriteString(w, `{"negotiatedRates":[{"ratePlanCode":"RACK","hotelId":"AJM","negotiatedProfile":[{"rateInfoList":[
			{"start":"2022-10-19","end":"2026-12-31"},{"newTimeSpan":{"startDate":"2027-01-01"}}]}]}]}`)
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, stubTokens{})
	have, err := c.ProfileNegotiatedRates(context.Background(), "7832585")
	want := []NegotiatedKey{{RatePlan: "RACK", Start: "2022-10-19", End: "2026-12-31"}, {RatePlan: "RACK", Start: "2027-01-01"}}
	if err != nil || len(have) != 2 || have[0] != want[0] || have[1] != want[1] {
		t.Errorf("have %v err %v", have, err)
	}
	if got[0].URL.Path != "/rtp/v1/profiles/7832585/negotiatedRates" || got[0].URL.Query().Get("hotelCode") != "AJM" {
		t.Errorf("GET %s", got[0].URL)
	}
	if err := c.CreateNegotiatedRates(context.Background(), []byte(`{"negotiatedRates":[]}`)); err != nil {
		t.Error(err)
	}
	if last := got[len(got)-1]; last.Method != http.MethodPost || last.URL.Path != "/rtp/v1/hotels/AJM/negotiatedRates" || string(posted) != `{"negotiatedRates":[]}` {
		t.Errorf("%s %s %s", last.Method, last.URL.Path, posted)
	}
	post = 400
	if err := c.CreateNegotiatedRates(context.Background(), []byte(`{}`)); err == nil || !Definite(err) {
		t.Errorf("400 must be a definite error: %v", err)
	}
}
