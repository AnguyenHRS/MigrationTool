package main

import (
	"bytes"
	"context"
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
)

// liveFake is a minimal OPERA Cloud for `post`: token, profile search/get/create and AR
// accounts, keeping what was created.
type liveFake struct {
	mu       sync.Mutex
	profiles map[string]json.RawMessage
	accounts []string // accountNo:profileId
	posts    []string // method + path of every write
	next     int
}

func newLiveFake(t *testing.T) (*httptest.Server, *liveFake) {
	t.Helper()
	f := &liveFake{profiles: map[string]json.RawMessage{}, next: 500}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/v1/tokens", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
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
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	old := newHTTPClient
	newHTTPClient = srv.Client
	t.Cleanup(func() { newHTTPClient = old })
	return srv, f
}

// TestPostLive: `post <folder>` creates a guest and a company with its AR account, prints
// the summary, and a re-run writes nothing.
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
