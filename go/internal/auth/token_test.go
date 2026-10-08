package auth

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"oxi2ohip/internal/config"
)

const testSecret = "s3cr3t-value-xyz"

type fakeOAuth struct {
	hits      atomic.Int32
	status    int
	expiresIn int
	delay     time.Duration
}

func (f *fakeOAuth) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	n := f.hits.Add(1)
	time.Sleep(f.delay)
	w.Header().Set("Content-Type", "application/json")
	if f.status != 0 && f.status != http.StatusOK {
		w.WriteHeader(f.status)
		fmt.Fprint(w, `{"error":"invalid_client"}`)
		return
	}
	fmt.Fprintf(w, `{"access_token":"tok-%d","expires_in":%d,"token_type":"Bearer"}`, n, f.expiresIn)
}

func testConfig(url string) config.Config {
	return config.Config{OHIPURL: url, ClientID: "client", ClientSecret: testSecret,
		AppKey: "appkey", EnterpriseID: "ENT123", HotelID: "AJM", Scope: config.DefaultScope}
}

func TestTokenRequestShape(t *testing.T) {
	var got *http.Request
	var form string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		_ = r.ParseForm()
		form = r.PostForm.Encode()
		fmt.Fprint(w, `{"access_token":"tok","expires_in":3600}`)
	}))
	defer srv.Close()

	tok, err := New(testConfig(srv.URL), srv.Client()).Token(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if tok != "tok" {
		t.Errorf("token = %q", tok)
	}
	if got.Method != http.MethodPost || got.URL.Path != "/oauth/v1/tokens" {
		t.Errorf("request = %s %s", got.Method, got.URL.Path)
	}
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("client:"+testSecret))
	checks := map[string]string{
		"Authorization": wantAuth,
		"x-app-key":     "appkey",
		"enterpriseId":  "ENT123",
		"Content-Type":  "application/x-www-form-urlencoded",
	}
	for h, want := range checks {
		if v := got.Header.Get(h); v != want {
			t.Errorf("header %s = %q, want %q", h, v, want)
		}
	}
	if form != "grant_type=client_credentials&scope=urn%3Aopc%3Ahgbu%3Aws%3A__myscopes__" {
		t.Errorf("form = %q", form)
	}
}

func TestTokenCachedAcrossConcurrentCallers(t *testing.T) {
	f := &fakeOAuth{expiresIn: 3600, delay: 50 * time.Millisecond}
	srv := httptest.NewServer(f)
	defer srv.Close()
	ts := New(testConfig(srv.URL), srv.Client())

	var wg sync.WaitGroup
	errs := make(chan error, 50)
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if tok, err := ts.Token(context.Background()); err != nil || tok != "tok-1" {
				errs <- fmt.Errorf("tok=%q err=%v", tok, err)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if n := f.hits.Load(); n != 1 {
		t.Errorf("token endpoint hit %d times, want 1", n)
	}
}

func TestTokenRefreshedNearExpiry(t *testing.T) {
	f := &fakeOAuth{expiresIn: 3600}
	srv := httptest.NewServer(f)
	defer srv.Close()
	ts := New(testConfig(srv.URL), srv.Client())
	now := time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)
	ts.now = func() time.Time { return now }

	steps := []struct {
		advance  time.Duration
		wantTok  string
		wantHits int32
	}{
		{0, "tok-1", 1},
		{58 * time.Minute, "tok-1", 1}, // still more than 60 s left
		{90 * time.Second, "tok-2", 2}, // inside the 60 s skew: refresh
		{10 * time.Minute, "tok-2", 2}, // new token cached
		{50 * time.Minute, "tok-3", 3}, // past expiry: refresh
	}
	for i, s := range steps {
		now = now.Add(s.advance)
		tok, err := ts.Token(context.Background())
		if err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
		if tok != s.wantTok || f.hits.Load() != s.wantHits {
			t.Errorf("step %d: token %q hits %d, want %q hits %d", i, tok, f.hits.Load(), s.wantTok, s.wantHits)
		}
	}
}

func TestTokenNeverKeptLongerThanFiveHours(t *testing.T) {
	f := &fakeOAuth{expiresIn: 24 * 3600}
	srv := httptest.NewServer(f)
	defer srv.Close()
	ts := New(testConfig(srv.URL), srv.Client())
	now := time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)
	ts.now = func() time.Time { return now }

	steps := []struct {
		advance  time.Duration
		wantHits int32
	}{
		{0, 1},
		{5*time.Hour - time.Second, 1}, // just under 5 h: reused
		{time.Second, 2},               // 5 h reached: refreshed although expires_in is 24 h
	}
	for i, s := range steps {
		now = now.Add(s.advance)
		if _, err := ts.Token(context.Background()); err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
		if got := f.hits.Load(); got != s.wantHits {
			t.Errorf("step %d: hits %d, want %d", i, got, s.wantHits)
		}
	}
}

func TestTokenErrors(t *testing.T) {
	tests := []struct {
		name    string
		handler http.HandlerFunc
		wantErr string
	}{
		{"401", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":"invalid_client","echo":"`+testSecret+`"}`)
		}, "HTTP 401 (invalid_client)"},
		{"no token", func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"expires_in":3600}`)
		}, "no access_token"},
		{"no expiry", func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"access_token":"tok"}`)
		}, "expires_in"},
		{"not json", func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `<html>`)
		}, "not valid JSON"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(tt.handler)
			defer srv.Close()
			_, err := New(testConfig(srv.URL), srv.Client()).Token(context.Background())
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want %q", err, tt.wantErr)
			}
			if strings.Contains(err.Error(), testSecret) {
				t.Errorf("error leaks the secret: %v", err)
			}
		})
	}
}
