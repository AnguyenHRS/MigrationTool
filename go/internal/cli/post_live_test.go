package cli

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"oxi2ohip/internal/store"
)

// liveFake is a minimal OPERA Cloud for `post`: token, profile search/get/create and AR
// accounts, keeping what was created.
type liveFake struct {
	mu       sync.Mutex
	profiles map[string]json.RawMessage
	accounts []string // accountNo:profileId
	posts    []string // method + path of every write
	next     int
	resv     map[string]string   // cloud ID -> PMSID
	resBody  []string            // reservation create bodies as received
	routing  map[string][]string // cloud reservation ID -> folio routings as received (OPERA adds)
}

func newLiveFake(t *testing.T) (*httptest.Server, *liveFake) {
	t.Helper()
	mux, f := liveFakeHandler()
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	old := newHTTPClient
	newHTTPClient = srv.Client
	t.Cleanup(func() { newHTTPClient = old })
	return srv, f
}

// liveFakeHandler is liveFake's handler, for tests that put something in front of it.
func liveFakeHandler() (http.Handler, *liveFake) {
	f := &liveFake{profiles: map[string]json.RawMessage{}, next: 500, resv: map[string]string{}, routing: map[string][]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/v1/tokens", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
	})
	mux.HandleFunc("GET /bof/v1/hotels/AJM/businessDate", func(w http.ResponseWriter, r *http.Request) {
		// Before every sample trace, so none is left out.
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
			f.mu.Lock()
			defer f.mu.Unlock()
			f.posts = append(f.posts, r.Method+" "+r.URL.Path)
			var body map[string]json.RawMessage
			json.NewDecoder(r.Body).Decode(&body)
			// Like OPERA, give every stored address an ID.
			var d map[string]any
			json.Unmarshal(body[key], &d)
			if a, ok := d["addresses"].(map[string]any); ok {
				for i, ai := range a["addressInfo"].([]any) {
					ai.(map[string]any)["id"] = fmt.Sprint("ADDR", i+1)
				}
			}
			f.next++
			id := fmt.Sprint(f.next)
			f.profiles[id], _ = json.Marshal(d)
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
		f.mu.Lock()
		defer f.mu.Unlock()
		f.posts = append(f.posts, r.Method+" "+r.URL.Path)
		b, _ := io.ReadAll(r.Body)
		var body struct {
			Criteria struct {
				AccountNo string
				ProfileID struct{ ID string }
			}
		}
		json.Unmarshal(b, &body)
		f.accounts = append(f.accounts, body.Criteria.AccountNo+":"+body.Criteria.ProfileID.ID)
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
		f.mu.Lock()
		defer f.mu.Unlock()
		f.posts = append(f.posts, r.Method+" "+r.URL.Path)
		b, _ := io.ReadAll(r.Body)
		f.resBody = append(f.resBody, string(b))
		var body struct {
			Reservations struct {
				Reservation []struct {
					ExternalReferences []struct{ ID, IDContext string }
				}
			}
		}
		json.Unmarshal(b, &body)
		f.next++
		id := fmt.Sprint(f.next)
		for _, e := range body.Reservations.Reservation[0].ExternalReferences {
			if e.IDContext == "PMSID" {
				f.resv[id] = e.ID
			}
		}
		w.Header().Set("Location", "https://"+r.Host+r.URL.Path+"/"+id)
		w.WriteHeader(201)
	})
	mux.HandleFunc("GET /rsv/v1/hotels/AJM/reservations/{id}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		var routing []string
		for _, folio := range f.routing[r.PathValue("id")] {
			routing = append(routing, `{"folio":`+folio+`}`)
		}
		fmt.Fprint(w, `{"reservations":{"reservation":[{"routingInstructions":[`+strings.Join(routing, ",")+`]}]}}`)
	})
	mux.HandleFunc("PUT /csh/v1/hotels/AJM/reservations/{id}/routingInstructions/create", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.posts = append(f.posts, r.Method+" routingInstructions")
		var body struct {
			Criteria struct{ Folio json.RawMessage }
		}
		json.NewDecoder(r.Body).Decode(&body)
		f.routing[r.PathValue("id")] = append(f.routing[r.PathValue("id")], string(body.Criteria.Folio))
		w.WriteHeader(201)
	})
	return mux, f
}

// TestPostLive: `post <folder>` creates a guest and a company with its AR account, prints
// the summary, and a re-run writes nothing.
// TestPostLiveRunLock: while another run holds the job store, a live post stops before any
// write with "another run is using this job store", and a dry run still works.
func TestPostLiveRunLock(t *testing.T) {
	srv, fake := newLiveFake(t)
	env := writeEnv(t, srv.URL, "ALLOW_PRODUCTION=true\n")
	dir := t.TempDir()
	in := filepath.Join(dir, "in")
	os.MkdirAll(in, 0o755)
	os.WriteFile(filepath.Join(in, "49463.xml"), mustReadFile(t, "../../../testdata/samples/profile/49463.xml"), 0o644)
	storePath := filepath.Join(dir, "runs", "store.db")
	held, err := store.Open(storePath) // the other run
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	settings := filepath.Join(dir, "settings.json")
	os.WriteFile(settings, []byte(`{"hotelTimeZone": "Asia/Bangkok"}`), 0o644)
	base := []string{"--env", env, "--settings", settings, "--store", storePath,
		"--mapping", "../../../mapping", "--catalogue", "../../../testdata/catalogue"}
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), append(base, "post", in), &stdout, &stderr)
	if code != exitError || !strings.Contains(stderr.String(), "another run is using this job store") || len(fake.posts) != 0 {
		t.Errorf("exit %d, %d writes; stderr %s", code, len(fake.posts), stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := run(context.Background(), append(base, "post", "--dry-run", in), &stdout, &stderr); code != exitOK {
		t.Errorf("dry run while the store is held: exit %d; stderr %s", code, stderr.String())
	}
}

func TestPostLive(t *testing.T) {
	srv, fake := newLiveFake(t)
	env := writeEnv(t, srv.URL, "ALLOW_PRODUCTION=true\n")
	dir := t.TempDir()
	in := filepath.Join(dir, "in")
	os.MkdirAll(in, 0o755)
	for _, id := range []string{"49463", "11214"} {
		os.WriteFile(filepath.Join(in, id+".xml"), mustReadFile(t, "../../../testdata/samples/profile/"+id+".xml"), 0o644)
	}
	storePath := filepath.Join(dir, "runs", "store.db")
	settings := filepath.Join(dir, "settings.json")
	os.WriteFile(settings, []byte(`{"hotelTimeZone": "Asia/Bangkok", "workers": 2}`), 0o644)
	args := []string{
		"--env", env, "--settings", settings, "--store", storePath,
		"--mapping", "../../../mapping", "--catalogue", "../../../testdata/catalogue",
		"post", in,
	}

	type summary struct {
		Mode       string
		Out        string
		Profiles   struct{ Created, Skipped, Failed, Invalid int }
		ARAccounts struct{ Created, Existing, Failed int }
	}
	runPost := func() (summary, int, string) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), args, &stdout, &stderr)
		var s summary
		if err := json.Unmarshal(stdout.Bytes(), &s); err != nil {
			t.Fatalf("summary: %v\n%s\n%s", err, stdout.String(), stderr.String())
		}
		return s, code, stderr.String()
	}

	s, code, stderr := runPost()
	if code != exitOK || s.Mode != "post" || s.Profiles.Created != 2 || s.ARAccounts.Created != 1 {
		t.Fatalf("first run exit %d %+v; stderr %s; problems %s", code, s, stderr, mustReadFile(t, filepath.Join(s.Out, "problems.json")))
	}
	want := "POST /crm/v1/companies,POST /crm/v1/profiles,POST /ars/v1/hotels/AJM/accounts"
	if got := strings.Join(sortedFirstTwo(fake.posts), ","); got != want {
		t.Errorf("writes %s, want %s", got, want)
	}
	// Every call is in the store's HttpRequest log, the profile ones tagged with their V5 ID;
	// the profiles are in the Profile view.
	sdb, err := sql.Open("sqlite", "file:"+filepath.ToSlash(storePath)+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	var calls, tagged, posted int
	sdb.QueryRow(`SELECT COUNT(*), COUNT(ProfileSrcId) FROM HttpRequest`).Scan(&calls, &tagged)
	sdb.QueryRow(`SELECT COUNT(*) FROM Profile WHERE CreateStatus = 'Success' AND DstId IS NOT NULL`).Scan(&posted)
	sdb.Close()
	if calls == 0 || tagged == 0 || tagged == calls || posted != 2 {
		t.Errorf("HttpRequest %d calls, %d tagged with a profile; Profile view %d done", calls, tagged, posted)
	}
	for _, f := range []string{"summary.json", "problems.json"} {
		if _, err := os.Stat(filepath.Join(s.Out, f)); err != nil {
			t.Error(err)
		}
	}
	if strings.Contains(stderr, pingSecret) {
		t.Error("stderr shows the client secret")
	}

	s, code, _ = runPost()
	if code != exitOK || s.Profiles.Skipped != 2 || s.Profiles.Created != 0 || s.ARAccounts.Existing != 1 || len(fake.posts) != 3 {
		t.Errorf("re-run exit %d %+v, %d writes", code, s, len(fake.posts))
	}

	// The store holds IDs and statuses only: no request body (hard rule 2).
	db := mustReadFile(t, storePath)
	for id, raw := range fake.profiles {
		var d struct {
			Emails struct {
				EmailInfo []struct{ Email struct{ EmailAddress string } }
			}
		}
		json.Unmarshal(raw, &d)
		for _, e := range d.Emails.EmailInfo {
			if bytes.Contains(db, []byte(e.Email.EmailAddress)) {
				t.Errorf("store holds the email of profile %s", id)
			}
		}
	}
}

// TestPostLiveCallRows (phase 55c): read rows are logged in batches, yet after a post every GET
// OPERA Cloud answered has its HttpRequest row; each write has its row with its answer, none
// left at -1 (sent, no answer); a re-run that only reads logs its reads too.
func TestPostLiveCallRows(t *testing.T) {
	mux, _ := liveFakeHandler()
	var mu sync.Mutex
	seen := map[string]int{} // "GET" or "write" -> requests the fake answered (token aside)
	env := breakerHost(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/oauth/v1/tokens") {
			kind := "write"
			if r.Method == http.MethodGet {
				kind = "GET"
			}
			mu.Lock()
			seen[kind]++
			mu.Unlock()
		}
		mux.ServeHTTP(w, r)
	}))
	dir := t.TempDir()
	in := filepath.Join(dir, "in")
	os.MkdirAll(in, 0o755)
	for _, id := range []string{"49463", "11214"} {
		os.WriteFile(filepath.Join(in, id+".xml"), mustReadFile(t, "../../../testdata/samples/profile/"+id+".xml"), 0o644)
	}
	storePath := filepath.Join(dir, "runs", "store.db")
	settings := filepath.Join(dir, "settings.json")
	os.WriteFile(settings, []byte(`{"hotelTimeZone": "Asia/Bangkok", "workers": 4}`), 0o644)
	args := []string{"--env", env, "--settings", settings, "--store", storePath,
		"--mapping", "../../../mapping", "--catalogue", "../../../testdata/catalogue", "post", in}

	rows := func() (reads, writes, pending int) {
		db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(storePath)+"?mode=ro")
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		db.QueryRow(`SELECT COUNT(*) FROM HttpRequest WHERE RequestMethod = 'GET'`).Scan(&reads)
		db.QueryRow(`SELECT COUNT(*) FROM HttpRequest WHERE RequestMethod <> 'GET' AND EndPoint NOT LIKE '%/oauth/v1/tokens'`).Scan(&writes)
		db.QueryRow(`SELECT COUNT(*) FROM HttpRequest WHERE HttpResponseCode = -1`).Scan(&pending)
		return
	}
	firstWrites := 0
	for try := range 2 {
		var stdout, stderr bytes.Buffer
		if code := run(context.Background(), args, &stdout, &stderr); code != exitOK {
			t.Fatalf("run %d: exit %d; stderr %s", try+1, code, stderr.String())
		}
		mu.Lock()
		gets, sent := seen["GET"], seen["write"]
		mu.Unlock()
		reads, writes, pending := rows()
		if reads != gets || writes != sent || pending != 0 || gets == 0 {
			t.Errorf("run %d: HttpRequest %d reads, %d writes, %d pending; OPERA answered %d GETs, %d writes",
				try+1, reads, writes, pending, gets, sent)
		}
		if try == 0 {
			firstWrites = sent
			if sent == 0 {
				t.Error("the first run sent no write")
			}
		} else if sent != firstWrites {
			t.Errorf("the re-run sent %d writes", sent-firstWrites)
		}
	}
}

// sortedFirstTwo sorts the two profile creates (worker order varies) and keeps the rest.
func sortedFirstTwo(posts []string) []string {
	out := append([]string(nil), posts...)
	if len(out) >= 2 && out[0] > out[1] {
		out[0], out[1] = out[1], out[0]
	}
	// The AR account is created right after its company; with two workers the guest create
	// may come in between, so order the AR post last for the comparison.
	for i, p := range out {
		if strings.Contains(p, "/ars/") && i != len(out)-1 {
			out = append(append(out[:i:i], out[i+1:]...), p)
			break
		}
	}
	if len(out) >= 2 && out[0] > out[1] {
		out[0], out[1] = out[1], out[0]
	}
	return out
}

// TestPostLiveReservation: `post` creates the reservation's profiles, then the reservation
// with the provider token in the request only; a re-run writes nothing.
func TestPostLiveReservation(t *testing.T) {
	const tok = "tok_live_5e4d3c2b1a"
	srv, fake := newLiveFake(t)
	env := writeEnv(t, srv.URL, "ALLOW_PRODUCTION=true\n")
	dir := t.TempDir()
	in := filepath.Join(dir, "in")
	os.MkdirAll(in, 0o755)
	os.WriteFile(filepath.Join(in, "29525401.xml"), mustReadFile(t, "../../../testdata/samples/reservation/29525401.xml"), 0o644)
	tokens := filepath.Join(dir, "tokens.csv")
	os.WriteFile(tokens, []byte("reservationId,last4,expiry,token\n29525401,1799,2027-12,"+tok+"\n"), 0o644)
	storePath := filepath.Join(dir, "runs", "store.db")
	settings := filepath.Join(dir, "settings.json")
	os.WriteFile(settings, []byte(`{"createProfileFromReservationXML": true, "hotelTimeZone": "Asia/Bangkok", "defaultLanguage": "E"}`), 0o644)
	args := []string{
		"--env", env, "--settings", settings, "--store", storePath, "--tokens", tokens,
		"--mapping", "../../../mapping", "--catalogue", "../../../testdata/catalogue",
		"post", in,
	}
	type summary struct {
		Out          string
		Profiles     struct{ Created, Skipped int }
		Reservations struct{ Created, Skipped, Failed, Invalid, Waiting int }
		Routing      struct{ Created, Existing, Failed int }
	}
	post := func() (summary, int, string) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), args, &stdout, &stderr)
		var s summary
		if err := json.Unmarshal(stdout.Bytes(), &s); err != nil {
			t.Fatalf("summary: %v\n%s\n%s", err, stdout.String(), stderr.String())
		}
		return s, code, stdout.String() + stderr.String()
	}

	s, code, out := post()
	if code != exitOK || s.Profiles.Created != 2 || s.Reservations.Created != 1 || s.Routing.Created != 1 || len(fake.resBody) != 1 || len(fake.routing) != 1 {
		t.Fatalf("first run exit %d %+v; %s; problems %s", code, s, out, mustReadFile(t, filepath.Join(s.Out, "problems.json")))
	}
	if !strings.Contains(fake.resBody[0], `"cardNumber":"`+tok+`"`) {
		t.Error("the request does not carry the token")
	}
	leaks := map[string][]byte{"output": []byte(out), "store": mustReadFile(t, storePath)}
	for _, f := range []string{"summary.json", "problems.json"} {
		leaks[f] = mustReadFile(t, filepath.Join(s.Out, f))
	}
	for name, b := range leaks {
		if bytes.Contains(b, []byte(tok)) {
			t.Errorf("%s holds the token", name)
		}
	}

	s, code, _ = post()
	if code != exitOK || s.Reservations.Skipped != 1 || s.Routing.Existing != 1 || s.Profiles.Skipped != 2 || len(fake.posts) != 4 {
		t.Errorf("re-run exit %d %+v, %d writes", code, s, len(fake.posts))
	}
}

// TestPostLiveLimit: `post --limit 1` creates the first profile file in plan order (11214
// before 49463) and reports the other as not sent; the next run creates it; a dry run
// refuses the flag.
func TestPostLiveLimit(t *testing.T) {
	srv, fake := newLiveFake(t)
	env := writeEnv(t, srv.URL, "ALLOW_PRODUCTION=true\n")
	dir := t.TempDir()
	in := filepath.Join(dir, "in")
	os.MkdirAll(in, 0o755)
	for _, id := range []string{"49463", "11214"} {
		os.WriteFile(filepath.Join(in, id+".xml"), mustReadFile(t, "../../../testdata/samples/profile/"+id+".xml"), 0o644)
	}
	settings := filepath.Join(dir, "settings.json")
	os.WriteFile(settings, []byte(`{"hotelTimeZone": "Asia/Bangkok", "workers": 2}`), 0o644)
	base := []string{"--env", env, "--settings", settings, "--store", filepath.Join(dir, "runs", "store.db"),
		"--mapping", "../../../mapping", "--catalogue", "../../../testdata/catalogue"}
	type summary struct {
		Limit    int
		NotSent  map[string]int
		Profiles struct{ Created, Skipped int }
	}
	post := func(args ...string) (summary, int, string) {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), append(append([]string{}, base...), args...), &stdout, &stderr)
		var s summary
		json.Unmarshal(stdout.Bytes(), &s)
		return s, code, stderr.String()
	}
	if _, code, stderr := post("post", "--dry-run", "--limit", "1", in); code != exitError || !strings.Contains(stderr, "--limit") {
		t.Errorf("dry run with --limit: exit %d, %s", code, stderr)
	}
	s, code, stderr := post("post", "--limit", "1", in)
	if code != exitOK || s.Limit != 1 || s.Profiles.Created != 1 || s.NotSent["profiles"] != 1 {
		t.Fatalf("first run exit %d %+v; %s", code, s, stderr)
	}
	if got := strings.Join(fake.posts, ","); got != "POST /crm/v1/companies,POST /ars/v1/hotels/AJM/accounts" {
		t.Errorf("writes %s: want the company 11214 and its AR account (its own extra step) only", got)
	}
	s, code, stderr = post("post", "--limit", "1", in)
	if code != exitOK || s.Profiles.Created != 1 || s.Profiles.Skipped != 1 || s.NotSent != nil {
		t.Errorf("second run exit %d %+v; %s", code, s, stderr)
	}
}
