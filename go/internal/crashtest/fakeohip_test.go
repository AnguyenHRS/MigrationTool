//go:build crashtest

package crashtest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// killAt names the write at which the fake kills the child: the nth write whose "METHOD path"
// contains match, before it is stored or after it is stored but before the answer (the record
// exists in the cloud, the child never learns its ID).
type killAt struct {
	match      string
	nth        int
	afterStore bool
}

// fakeOHIP is a minimal OPERA Cloud for `post` (adapted from cli's liveFake): token, business
// date, profile search/get/create, AR accounts, reservations and their routing. It keeps what
// was created, so a re-run can find it, and counts every write it received.
type fakeOHIP struct {
	mu       sync.Mutex
	profiles map[string]json.RawMessage
	accounts []string // accountNo:profileId
	resv     map[string]string
	routing  map[string]string
	next     int
	writes   []string // "METHOD path" of every write received (the token excluded)

	kill   *killAt
	seen   int    // writes matching kill.match so far
	killed bool   // the fake killed the child
	onKill func() // kills the child and waits until it is gone (set per child)
}

// state is what the fake holds: compared with a run that was never killed.
type state struct {
	Profiles, Accounts, Reservations, Routings int
}

func (f *fakeOHIP) state() state {
	f.mu.Lock()
	defer f.mu.Unlock()
	return state{len(f.profiles), len(f.accounts), len(f.resv), len(f.routing)}
}

func (f *fakeOHIP) writeLog() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.writes...)
}

// arm sets the kill point for the next child (nil: none).
func (f *fakeOHIP) arm(k *killAt, onKill func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.kill, f.seen, f.killed, f.onKill = k, 0, false, onKill
}

// write counts a write and runs store unless the kill point says otherwise. It returns false
// when the child was killed: the handler then sends no answer.
func (f *fakeOHIP) write(r *http.Request, store func()) bool {
	f.mu.Lock()
	line := r.Method + " " + r.URL.Path
	f.writes = append(f.writes, line)
	hit := false
	if k := f.kill; k != nil && !f.killed && strings.Contains(line, k.match) {
		f.seen++
		hit = f.seen == k.nth
	}
	if hit && !f.kill.afterStore {
		f.killed = true
		kill := f.onKill
		f.mu.Unlock()
		kill()
		return false
	}
	store()
	if hit {
		f.killed = true
		kill := f.onKill
		f.mu.Unlock()
		kill()
		return false
	}
	f.mu.Unlock()
	return true
}

func newFakeOHIP(t *testing.T) (*httptest.Server, *fakeOHIP) {
	t.Helper()
	f := &fakeOHIP{profiles: map[string]json.RawMessage{}, next: 500, resv: map[string]string{}, routing: map[string]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/v1/tokens", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
	})
	mux.HandleFunc("GET /bof/v1/hotels/AJM/businessDate", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"hotels":[{"hotelId":"AJM","businessDate":"2026-01-01"}]}`)
	})
	mux.HandleFunc("GET /crm/v1/profiles", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		var info []string
		for id := range f.profiles {
			info = append(info, `{"profileIdList":[{"type":"Profile","id":"`+id+`"}]}`)
		}
		fmt.Fprint(w, `{"profileSummaries":{"profileInfo":[`+strings.Join(info, ",")+`]}}`)
	})
	mux.HandleFunc("GET /crm/v1/profiles/{id}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		fmt.Fprintf(w, `{"profileDetails":%s}`, f.profiles[r.PathValue("id")])
	})
	create := func(key string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			var body map[string]json.RawMessage
			json.NewDecoder(r.Body).Decode(&body)
			var d map[string]any
			json.Unmarshal(body[key], &d)
			if a, ok := d["addresses"].(map[string]any); ok {
				for i, ai := range a["addressInfo"].([]any) {
					ai.(map[string]any)["id"] = fmt.Sprint("ADDR", i+1)
				}
			}
			var id string
			if !f.write(r, func() {
				f.next++
				id = fmt.Sprint(f.next)
				f.profiles[id], _ = json.Marshal(d)
			}) {
				return
			}
			w.Header().Set("Location", "https://"+r.Host+r.URL.Path+"/"+id)
			w.WriteHeader(201)
		}
	}
	mux.HandleFunc("POST /crm/v1/profiles", create("profileDetails"))
	mux.HandleFunc("POST /crm/v1/companies", create("companyDetails"))
	mux.HandleFunc("GET /ars/v1/accounts", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		var out []string
		for _, a := range f.accounts {
			no, pid, _ := strings.Cut(a, ":")
			if no == r.URL.Query().Get("accountNo") {
				out = append(out, `{"accountId":{"id":"A`+no+`"},"accountNo":"`+no+`","profileId":{"id":"`+pid+`"}}`)
			}
		}
		fmt.Fprint(w, `{"accountsDetails":[`+strings.Join(out, ",")+`]}`)
	})
	mux.HandleFunc("POST /ars/v1/hotels/AJM/accounts", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body struct {
			Criteria struct {
				AccountNo string
				ProfileID struct{ ID string }
			}
		}
		json.Unmarshal(b, &body)
		if !f.write(r, func() { f.accounts = append(f.accounts, body.Criteria.AccountNo+":"+body.Criteria.ProfileID.ID) }) {
			return
		}
		w.Header().Set("Location", "https://"+r.Host+r.URL.Path+"/9")
		w.WriteHeader(201)
	})
	mux.HandleFunc("GET /rsv/v1/hotels/AJM/reservations", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		var info []string
		for id, pms := range f.resv {
			if pms == r.URL.Query().Get("externalReferenceIds") {
				info = append(info, `{"reservationIdList":[{"type":"Reservation","id":"`+id+`"}],"externalReferences":[{"id":"`+pms+`","idContext":"PMSID"}]}`)
			}
		}
		fmt.Fprint(w, `{"reservations":{"reservationInfo":[`+strings.Join(info, ",")+`]}}`)
	})
	mux.HandleFunc("POST /rsv/v1/hotels/AJM/reservations", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body struct {
			Reservations struct {
				Reservation []struct {
					ExternalReferences []struct{ ID, IDContext string }
				}
			}
		}
		json.Unmarshal(b, &body)
		var id string
		if !f.write(r, func() {
			f.next++
			id = fmt.Sprint(f.next)
			for _, e := range body.Reservations.Reservation[0].ExternalReferences {
				if e.IDContext == "PMSID" {
					f.resv[id] = e.ID
				}
			}
		}) {
			return
		}
		w.Header().Set("Location", "https://"+r.Host+r.URL.Path+"/"+id)
		w.WriteHeader(201)
	})
	mux.HandleFunc("GET /rsv/v1/hotels/AJM/reservations/{id}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		routing := ""
		if folio, ok := f.routing[r.PathValue("id")]; ok {
			routing = `{"folio":` + folio + `}`
		}
		fmt.Fprint(w, `{"reservations":{"reservation":[{"routingInstructions":[`+routing+`]}]}}`)
	})
	mux.HandleFunc("PUT /csh/v1/hotels/AJM/reservations/{id}/routingInstructions/create", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Criteria struct{ Folio json.RawMessage }
		}
		json.NewDecoder(r.Body).Decode(&body)
		if !f.write(r, func() { f.routing[r.PathValue("id")] = string(body.Criteria.Folio) }) {
			return
		}
		w.WriteHeader(201)
	})
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	return srv, f
}
