package capture

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"time"
)

// maxBody is the largest message accepted, as the parser's limit.
const maxBody = 64 << 20

// Logf writes one line of the probe's log. Message bodies are never logged.
type Logf func(format string, args ...any)

// Handler serves the OXI listener:
//
//	POST /oxi?propertyName=..&messageType=..&transactionId=..&status=..   (body: one OXI message)
//	GET  /status                                                           (counts, no XML)
//
// OXI's HTTP client resends a message after a delay on any status of 400 or more, so 200 is
// answered only once the message is committed to probe.db, and 500 on any failure before that.
// Clients outside allow get 403; with an empty allow list only loopback is accepted.
func Handler(in *Ingester, allow []netip.Prefix, logf Logf) http.Handler {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	mux := http.NewServeMux()
	guard := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !allowed(r.RemoteAddr, allow) {
				logf("refused %s: address not in PROBE_ALLOW", r.RemoteAddr)
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("POST /oxi", guard(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
		if err != nil {
			logf("read from %s: %v", r.RemoteAddr, err)
			http.Error(w, "read error", http.StatusInternalServerError)
			return
		}
		if len(body) > maxBody {
			logf("refused a message from %s: larger than 64 MB", r.RemoteAddr)
			http.Error(w, "too large", http.StatusRequestEntityTooLarge)
			return
		}
		q := r.URL.Query()
		txn, _ := strconv.ParseInt(q.Get("transactionId"), 10, 64)
		res, err := in.Ingest(r.Context(), Input{Body: body, Source: "http", SourceRef: r.RemoteAddr,
			Property: q.Get("propertyName"), MessageType: q.Get("messageType"), LabelStatus: q.Get("status"), TransactionID: txn})
		if err != nil {
			logf("message from %s (transaction %d) not stored: %v", r.RemoteAddr, txn, err)
			status := http.StatusInternalServerError
			if len(body) == 0 {
				status = http.StatusBadRequest
			}
			http.Error(w, "not stored", status)
			return
		}
		logLine(logf, "http", res)
		w.Header().Set("Content-Type", "text/plain")
		io.WriteString(w, "OK")
	}))
	mux.HandleFunc("GET /status", guard(func(w http.ResponseWriter, r *http.Request) {
		st, err := in.DB.Status(r.Context())
		if err != nil {
			http.Error(w, "status error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		enc.Encode(st)
	}))
	return mux
}

func logLine(logf Logf, src string, res Result) {
	switch {
	case res.Dup:
		logf("%s: message %d received again (%s %s), counted", src, res.ID, res.Kind, res.V5ID)
	case res.ParseErr != "":
		logf("%s: message %d stored, does not parse: %s", src, res.ID, res.ParseErr)
	default:
		logf("%s: message %d stored: %s %s", src, res.ID, res.Kind, res.V5ID)
	}
}

func allowed(remote string, allow []netip.Prefix) bool {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	a, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	a = a.Unmap()
	if len(allow) == 0 {
		return a.IsLoopback()
	}
	for _, p := range allow {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// Serve runs the listener until ctx ends. TLS when cert and key are given.
func Serve(ctx context.Context, addr, cert, key string, h http.Handler) error {
	srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 30 * time.Second,
		ReadTimeout: 5 * time.Minute, WriteTimeout: 5 * time.Minute, IdleTimeout: 2 * time.Minute}
	errc := make(chan error, 1)
	go func() {
		if cert != "" {
			errc <- srv.ListenAndServeTLS(cert, key)
		} else {
			errc <- srv.ListenAndServe()
		}
	}()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
		shut, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := srv.Shutdown(shut)
		if e := <-errc; !errors.Is(e, http.ErrServerClosed) && err == nil {
			err = e
		}
		return err
	}
}
