package ohip

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// TestFindReservations: the query carries the external reference and its system, and a
// result whose references show another PMSID is not a match. A result listing no PMSID at
// all (UAT without resvExternalReferencesToFetch) is trusted to the server's filter.
func TestFindReservations(t *testing.T) {
	var got *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		io.WriteString(w, `{"reservations":{"reservationInfo":[
			{"reservationIdList":[{"type":"Confirmation","id":"C1"},{"type":"Reservation","id":"501"}],
			 "externalReferences":[{"id":"29525401","idContext":"PMSID"}]},
			{"reservationIdList":[{"type":"Reservation","id":"502"}],
			 "externalReferences":[{"id":"99999999","idContext":"PMSID"}]},
			{"reservationIdList":[{"type":"Reservation","id":"503"}],
			 "externalReferences":[{"id":"26685629","idContext":"OPERA"},{"id":"G1","idContext":"GUESTID"}]}]}}`)
	}))
	defer srv.Close()
	ids, err := newTestClient(t, srv.URL, stubTokens{}).FindReservations(context.Background(), "PMSID", "29525401")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(ids, ",") != "501,503" {
		t.Errorf("ids = %v", ids)
	}
	if got.Method != http.MethodGet || got.URL.Path != "/rsv/v1/hotels/AJM/reservations" {
		t.Errorf("%s %s", got.Method, got.URL.Path)
	}
	for _, want := range []string{"externalReferenceIds=29525401", "externalSystemCodes=PMSID", "resvExternalReferencesToFetch=PMSID", "limit=20"} {
		if !strings.Contains(got.URL.RawQuery, want) {
			t.Errorf("query %q lacks %q", got.URL.RawQuery, want)
		}
	}
}

func TestFindReservationsNoContent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	defer srv.Close()
	ids, err := newTestClient(t, srv.URL, stubTokens{}).FindReservations(context.Background(), "PMSID", "1")
	if err != nil || ids != nil {
		t.Errorf("ids %v err %v", ids, err)
	}
}

// TestCreateReservation: ID from the Location header; 4xx definite, 5xx not.
func TestCreateReservation(t *testing.T) {
	tests := []struct {
		name     string
		status   int
		location string
		wantID   string
		definite bool
		wantErr  bool
	}{
		{"created", 201, "https://h/rsv/v1/hotels/AJM/reservations/777", "777", false, false},
		{"rejected", 400, "", "", true, true},
		{"server error", 502, "", "", false, true},
		{"no location", 201, "", "", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got *http.Request
			var body []byte
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = r
				body, _ = io.ReadAll(r.Body)
				if tt.location != "" {
					w.Header().Set("Location", tt.location)
				}
				w.WriteHeader(tt.status)
			}))
			defer srv.Close()
			id, err := newTestClient(t, srv.URL, stubTokens{}).CreateReservation(context.Background(), []byte(`{"reservations":{}}`))
			if id != tt.wantID || (err != nil) != tt.wantErr || Definite(err) != tt.definite {
				t.Errorf("id %q err %v definite %v", id, err, Definite(err))
			}
			if got.Method != http.MethodPost || got.URL.Path != "/rsv/v1/hotels/AJM/reservations" || string(body) != `{"reservations":{}}` {
				t.Errorf("%s %s %s", got.Method, got.URL.Path, body)
			}
		})
	}
}

// TestRouting: existing folio routings are read with fetchInstructions=RoutingInstructions;
// a routing is PUT to the cashiering routingInstructions/create and a 4xx is definite.
func TestRouting(t *testing.T) {
	var got []*http.Request
	var posted []byte
	status := 201
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r)
		if r.Method == http.MethodPut {
			posted, _ = io.ReadAll(r.Body)
			w.WriteHeader(status)
			return
		}
		io.WriteString(w, `{"reservations":{"reservation":[{"routingInstructions":[
			{"folio":{"folioWindowNo":2,"payeeInfo":{"payeeId":{"id":"7678974","type":"Profile"}}}},
			{"room":{"roomId":"101"}}]}]}}`)
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, stubTokens{})
	have, err := c.ReservationRouting(context.Background(), "870948")
	if err != nil || len(have) != 1 || have[0] != (RoutedFolio{PayeeID: "7678974", Window: 2}) {
		t.Errorf("have %v err %v", have, err)
	}
	if got[0].URL.Path != "/rsv/v1/hotels/AJM/reservations/870948" || got[0].URL.Query().Get("fetchInstructions") != "RoutingInstructions" {
		t.Errorf("GET %s", got[0].URL)
	}
	if err := c.CreateRouting(context.Background(), "870948", []byte(`{"criteria":{}}`)); err != nil {
		t.Error(err)
	}
	if got[1].Method != http.MethodPut || got[1].URL.Path != "/csh/v1/hotels/AJM/reservations/870948/routingInstructions/create" || string(posted) != `{"criteria":{}}` {
		t.Errorf("%s %s %s", got[1].Method, got[1].URL.Path, posted)
	}
	status = 400
	if err := c.CreateRouting(context.Background(), "870948", []byte(`{}`)); !Definite(err) {
		t.Errorf("400: %v", err)
	}
}

// TestShares: sharers are read with fetchInstructions=Shares (the reservation itself left
// out); a combine is POSTed to the main leg's shares and a 4xx is definite.
func TestShares(t *testing.T) {
	var got []*http.Request
	var posted []byte
	status := 201
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r)
		if r.Method == http.MethodPost {
			posted, _ = io.ReadAll(r.Body)
			w.WriteHeader(status)
			return
		}
		// sharedGuests is what UAT returns (2026-10-16); shares is the spec's shape.
		io.WriteString(w, `{"reservations":{"reservation":[{
			"sharedGuests":[{"firstName":"A","profileId":{"id":"870950","type":"Reservation"}},{"profileId":{"id":"7709048","type":"Profile"}}],
			"shares":{"reservation":[
			{"reservationIdList":[{"id":"870948","type":"Reservation"}]},
			{"reservationIdList":[{"id":"5501","type":"Confirmation"},{"id":"870949","type":"Reservation"}]}]}}]}}`)
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, stubTokens{})
	have, err := c.ReservationShares(context.Background(), "870948")
	if err != nil || !slices.Equal(have, []string{"870950", "870949"}) {
		t.Errorf("have %v err %v", have, err)
	}
	if got[0].URL.Path != "/rsv/v1/hotels/AJM/reservations/870948" || !slices.Equal(got[0].URL.Query()["fetchInstructions"], []string{"Reservation", "Shares"}) {
		t.Errorf("GET %s", got[0].URL)
	}
	if err := c.CombineShares(context.Background(), "870948", []byte(`{"criteria":{}}`)); err != nil {
		t.Error(err)
	}
	if got[1].Method != http.MethodPost || got[1].URL.Path != "/rsv/v1/hotels/AJM/reservations/870948/shares" || string(posted) != `{"criteria":{}}` {
		t.Errorf("%s %s %s", got[1].Method, got[1].URL.Path, posted)
	}
	status = 400
	if err := c.CombineShares(context.Background(), "870948", []byte(`{}`)); !Definite(err) {
		t.Errorf("400: %v", err)
	}
}

// TestReinstateReservation (phase 59f): putReinstateReservation is a PUT on the reservation's
// cancellations path with the body as given; a 2xx answer comes back as sent, a 4xx is definite.
func TestReinstateReservation(t *testing.T) {
	var got *http.Request
	var body string
	status := 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		w.WriteHeader(status)
		if status == 200 {
			io.WriteString(w, `{"warnings":[{"code":"RSV01491"}]}`)
		} else {
			io.WriteString(w, `{"title":"No pricing schedule found"}`)
		}
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, stubTokens{})
	sent := `{"hotelId":"AJM","overrideInventory":true,"overrideRates":true,"reservationIdList":[{"id":"501","type":"Reservation"}]}`
	raw, err := c.ReinstateReservation(context.Background(), "501", []byte(sent))
	if err != nil || !strings.Contains(string(raw), "RSV01491") {
		t.Fatalf("answer %s err %v", raw, err)
	}
	if got.Method != http.MethodPut || got.URL.Path != "/rsv/v1/hotels/AJM/reservations/501/cancellations" || body != sent {
		t.Errorf("%s %s %s", got.Method, got.URL.Path, body)
	}
	status = 400
	if _, err := c.ReinstateReservation(context.Background(), "501", []byte(sent)); err == nil || !Definite(err) {
		t.Errorf("400: err %v, want a definite error", err)
	}
}
