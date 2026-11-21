package ohip

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type ctxKey struct{}

// TestRecord: under the retry layer every try is recorded (a GET: POSTs are never retried) with
// its status and the path without the query; a failed answer's problem text is taken while the
// caller still reads the full body; no header value is recorded.
func TestRecord(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.WriteHeader(503) // retried
			return
		}
		w.WriteHeader(400)
		io.WriteString(w, `{"title":"Invalid special requests","detail":"codes BD,B1 not configured"}`)
	}))
	defer srv.Close()
	var mu sync.Mutex
	var got []Recorded
	hc := &http.Client{Transport: Retry(Record(http.DefaultTransport, &testSink{read: func(c Recorded) {
		mu.Lock()
		got = append(got, c)
		mu.Unlock()
	}}), fastRetry)}
	ctx := context.WithValue(context.Background(), ctxKey{}, "job-1")
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/rsv/v1/hotels/X/reservations?surname=Smith", nil)
	req.Header.Set("Authorization", "Bearer secret-token")
	resp, err := hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), "codes BD,B1 not configured") {
		t.Errorf("caller lost the body: %q", body)
	}
	if len(got) != 2 || got[0].Status != 503 || got[1].Status != 400 {
		t.Fatalf("recorded %+v", got)
	}
	c := got[1]
	if c.Method != "GET" || c.Path != "/rsv/v1/hotels/X/reservations" || !strings.Contains(c.Problem, "Invalid special requests") ||
		c.Ctx.Value(ctxKey{}) != "job-1" || c.Duration < 0 {
		t.Errorf("call %+v", c)
	}
	for _, r := range got {
		if strings.Contains(r.Path+r.Problem, "Smith") || strings.Contains(r.Path+r.Problem, "secret-token") {
			t.Errorf("query or header value recorded: %+v", r)
		}
	}
}

// testSink records reads with read and writes in two steps, as the store's call log does.
type testSink struct {
	read     func(Recorded)
	startErr error
	events   []string
}

func (s *testSink) Record(c Recorded) {
	s.events = append(s.events, "read "+c.Method)
	if s.read != nil {
		s.read(c)
	}
}

func (s *testSink) Start(c Recorded) (func(Recorded), error) {
	if s.startErr != nil {
		return nil, s.startErr
	}
	s.events = append(s.events, "start "+c.Method)
	return func(c Recorded) { s.events = append(s.events, fmt.Sprintf("finish %s %d", c.Method, c.Status)) }, nil
}

// TestRecordWriteRowFirst: a write's row is started before the request reaches the server and
// finished with its answer; a read gets one row after its answer.
func TestRecordWriteRowFirst(t *testing.T) {
	sink := &testSink{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sink.events = append(sink.events, "server "+r.Method)
		w.WriteHeader(201)
	}))
	defer srv.Close()
	hc := &http.Client{Transport: Record(http.DefaultTransport, sink)}
	for _, m := range []string{http.MethodPost, http.MethodGet} {
		req, _ := http.NewRequest(m, srv.URL+"/crm/v1/profiles", strings.NewReader("{}"))
		resp, err := hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	want := "start POST|server POST|finish POST 201|server GET|read GET"
	if got := strings.Join(sink.events, "|"); got != want {
		t.Errorf("events %s, want %s", got, want)
	}
}

// TestRecordRefusesWhenRowFails: a write whose row cannot be written is never sent.
func TestRecordRefusesWhenRowFails(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	defer srv.Close()
	sink := &testSink{startErr: errors.New("disk I/O error")}
	hc := &http.Client{Transport: Record(http.DefaultTransport, sink)}
	req, _ := http.NewRequest(http.MethodPut, srv.URL+"/crm/v1/profiles/1", strings.NewReader("{}"))
	_, err := hc.Do(req)
	if !errors.Is(err, ErrNotLogged) || !strings.Contains(err.Error(), "disk I/O error") {
		t.Errorf("err %v", err)
	}
	if hits != 0 {
		t.Errorf("server got %d requests, want 0", hits)
	}
}
