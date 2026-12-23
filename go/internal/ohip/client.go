// Package ohip wraps the generated OHIP clients in internal/ohip/gen. The wrappers add the
// standard headers, turn non-2xx answers into short errors and return plain values.
package ohip

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/ohip/gen/ars"
	"oxi2ohip/internal/ohip/gen/blk"
	"oxi2ohip/internal/ohip/gen/blkcfg"
	"oxi2ohip/internal/ohip/gen/bof"
	"oxi2ohip/internal/ohip/gen/crm"
	"oxi2ohip/internal/ohip/gen/crmcfg"
	"oxi2ohip/internal/ohip/gen/csh"
	"oxi2ohip/internal/ohip/gen/entcfg"
	"oxi2ohip/internal/ohip/gen/evm"
	"oxi2ohip/internal/ohip/gen/evmcfg"
	"oxi2ohip/internal/ohip/gen/fof"
	"oxi2ohip/internal/ohip/gen/fofcfg"
	"oxi2ohip/internal/ohip/gen/hsk"
	"oxi2ohip/internal/ohip/gen/inv"
	"oxi2ohip/internal/ohip/gen/lov"
	"oxi2ohip/internal/ohip/gen/par"
	"oxi2ohip/internal/ohip/gen/rsv"
	"oxi2ohip/internal/ohip/gen/rsvcfg"
	"oxi2ohip/internal/ohip/gen/rtp"
)

// TokenProvider is satisfied by *auth.TokenSource; tests can pass a stub.
type TokenProvider interface {
	Token(ctx context.Context) (string, error)
}

// Client sends the standard OHIP headers on every call.
type Client struct {
	cfg    config.Config
	tokens TokenProvider
	bof    *bof.Client
	lov    *lov.Client
	crmcfg *crmcfg.Client
	entcfg *entcfg.Client
	evm    *evm.Client
	evmcfg *evmcfg.Client
	rsvcfg *rsvcfg.Client
	rtp    *rtp.Client
	par    *par.Client
	fof    *fof.Client
	fofcfg *fofcfg.Client
	blkcfg *blkcfg.Client
	blk    *blk.Client
	inv    *inv.Client
	crm    *crm.Client
	ars    *ars.Client
	rsv    *rsv.Client
	csh    *csh.Client
	hsk    *hsk.Client

	arTypes codeCache // ARAccountTypes
}

// codeCache keeps one code list for the life of a client.
type codeCache struct {
	mu    sync.Mutex
	codes []string
}

// New returns a Client. hc should be the run's shared http.Client.
func New(cfg config.Config, tokens TokenProvider, hc *http.Client) (*Client, error) {
	c := &Client{cfg: cfg, tokens: tokens}
	var err error
	// The generated paths already include each spec's basePath (cmd/specconv folds it in),
	// so the server is the bare OHIP host.
	// Each generated package has its own option types, hence one line per spec.
	if c.bof, err = bof.NewClient(cfg.OHIPURL, bof.WithHTTPClient(hc), bof.WithRequestEditorFn(c.addHeaders)); err != nil {
		return nil, fmt.Errorf("bof client: %w", err)
	}
	if c.lov, err = lov.NewClient(cfg.OHIPURL, lov.WithHTTPClient(hc), lov.WithRequestEditorFn(c.addHeaders)); err != nil {
		return nil, fmt.Errorf("lov client: %w", err)
	}
	if c.crmcfg, err = crmcfg.NewClient(cfg.OHIPURL, crmcfg.WithHTTPClient(hc), crmcfg.WithRequestEditorFn(c.addHeaders)); err != nil {
		return nil, fmt.Errorf("crmcfg client: %w", err)
	}
	if c.entcfg, err = entcfg.NewClient(cfg.OHIPURL, entcfg.WithHTTPClient(hc), entcfg.WithRequestEditorFn(c.addHeaders)); err != nil {
		return nil, fmt.Errorf("entcfg client: %w", err)
	}
	if c.evm, err = evm.NewClient(cfg.OHIPURL, evm.WithHTTPClient(hc), evm.WithRequestEditorFn(c.addHeaders)); err != nil {
		return nil, fmt.Errorf("evm client: %w", err)
	}
	if c.evmcfg, err = evmcfg.NewClient(cfg.OHIPURL, evmcfg.WithHTTPClient(hc), evmcfg.WithRequestEditorFn(c.addHeaders)); err != nil {
		return nil, fmt.Errorf("evmcfg client: %w", err)
	}
	if c.rsvcfg, err = rsvcfg.NewClient(cfg.OHIPURL, rsvcfg.WithHTTPClient(hc), rsvcfg.WithRequestEditorFn(c.addHeaders)); err != nil {
		return nil, fmt.Errorf("rsvcfg client: %w", err)
	}
	if c.rtp, err = rtp.NewClient(cfg.OHIPURL, rtp.WithHTTPClient(hc), rtp.WithRequestEditorFn(c.addHeaders)); err != nil {
		return nil, fmt.Errorf("rtp client: %w", err)
	}
	if c.par, err = par.NewClient(cfg.OHIPURL, par.WithHTTPClient(hc), par.WithRequestEditorFn(c.addHeaders)); err != nil {
		return nil, fmt.Errorf("par client: %w", err)
	}
	if c.fof, err = fof.NewClient(cfg.OHIPURL, fof.WithHTTPClient(hc), fof.WithRequestEditorFn(c.addHeaders)); err != nil {
		return nil, fmt.Errorf("fof client: %w", err)
	}
	if c.fofcfg, err = fofcfg.NewClient(cfg.OHIPURL, fofcfg.WithHTTPClient(hc), fofcfg.WithRequestEditorFn(c.addHeaders)); err != nil {
		return nil, fmt.Errorf("fofcfg client: %w", err)
	}
	if c.blkcfg, err = blkcfg.NewClient(cfg.OHIPURL, blkcfg.WithHTTPClient(hc), blkcfg.WithRequestEditorFn(c.addHeaders)); err != nil {
		return nil, fmt.Errorf("blkcfg client: %w", err)
	}
	if c.blk, err = blk.NewClient(cfg.OHIPURL, blk.WithHTTPClient(hc), blk.WithRequestEditorFn(c.addHeaders)); err != nil {
		return nil, fmt.Errorf("blk client: %w", err)
	}
	if c.inv, err = inv.NewClient(cfg.OHIPURL, inv.WithHTTPClient(hc), inv.WithRequestEditorFn(c.addHeaders)); err != nil {
		return nil, fmt.Errorf("inv client: %w", err)
	}
	if c.crm, err = crm.NewClient(cfg.OHIPURL, crm.WithHTTPClient(hc), crm.WithRequestEditorFn(c.addHeaders)); err != nil {
		return nil, fmt.Errorf("crm client: %w", err)
	}
	if c.ars, err = ars.NewClient(cfg.OHIPURL, ars.WithHTTPClient(hc), ars.WithRequestEditorFn(c.addHeaders)); err != nil {
		return nil, fmt.Errorf("ars client: %w", err)
	}
	if c.rsv, err = rsv.NewClient(cfg.OHIPURL, rsv.WithHTTPClient(hc), rsv.WithRequestEditorFn(c.addHeaders)); err != nil {
		return nil, fmt.Errorf("rsv client: %w", err)
	}
	if c.csh, err = csh.NewClient(cfg.OHIPURL, csh.WithHTTPClient(hc), csh.WithRequestEditorFn(c.addHeaders)); err != nil {
		return nil, fmt.Errorf("csh client: %w", err)
	}
	if c.hsk, err = hsk.NewClient(cfg.OHIPURL, hsk.WithHTTPClient(hc), hsk.WithRequestEditorFn(c.addHeaders)); err != nil {
		return nil, fmt.Errorf("hsk client: %w", err)
	}
	return c, nil
}

// HotelID is the configured hotel.
func (c *Client) HotelID() string { return c.cfg.HotelID }

// Host is the OHIP host with its port, if any, in lower case: with the hotel ID it names the
// OPERA Cloud hotel whose post record and lock the job store checks (phase 32m).
func (c *Client) Host() string { return HostOf(c.cfg.OHIPURL) }

// HostOf is the host of an OHIP URL with its port, if any, in lower case ("" when unreadable).
func HostOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Host)
}

// UAT reports whether the client talks to a UAT host (oc-test.com): a post then sends the
// industry test number of a card type, never a real card number (decisions.md 2026-10-31).
func (c *Client) UAT() bool {
	u, err := url.Parse(c.cfg.OHIPURL)
	return err == nil && config.IsUATHost(u.Hostname())
}

// addHeaders sets the headers cmd/specconv removed from every generated operation.
func (c *Client) addHeaders(ctx context.Context, req *http.Request) error {
	token, err := c.tokens.Token(ctx)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("x-app-key", c.cfg.AppKey.Reveal())
	req.Header.Set("x-hotelid", c.cfg.HotelID)
	if req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	return nil
}

// GetBusinessDate returns the open business date (YYYY-MM-DD) of the configured hotel.
// Operation getBusinessDate in docs/ohip-specs/property/v1/bof.json.
func (c *Client) GetBusinessDate(ctx context.Context) (string, error) {
	const op = "getBusinessDate"
	var body bof.BusinessDate
	if err := decode(op, &body)(c.bof.GetBusinessDate(ctx, c.cfg.HotelID)); err != nil {
		return "", err
	}
	if body.Hotels != nil {
		for _, h := range *body.Hotels {
			if h.HotelId != nil && *h.HotelId == c.cfg.HotelID && h.BusinessDate != nil {
				return h.BusinessDate.String(), nil
			}
		}
	}
	return "", fmt.Errorf("%s: no business date for hotel %s in the response", op, c.cfg.HotelID)
}

// decode reads a generated client's raw response into out. It works from the status code and
// body, not the Content-Type, because the generated Parse functions skip bodies whose
// Content-Type lacks "json". Usage: decode(op, &out)(c.x.Op(ctx, ...)).
func decode(op string, out any) func(*http.Response, error) error {
	return func(resp *http.Response, err error) error {
		if err != nil {
			return fmt.Errorf("%s: %w", op, err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		if err != nil {
			return fmt.Errorf("%s: read response: %w", op, err)
		}
		if resp.StatusCode == http.StatusNoContent {
			return fmt.Errorf("%s: HTTP 204, no content", op)
		}
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			return &HTTPError{Op: op, Status: resp.StatusCode, Detail: problemText(body)}
		}
		if err := json.Unmarshal(body, out); err != nil {
			return fmt.Errorf("%s: decode response: %w", op, err)
		}
		return nil
	}
}

// HTTPError is a non-2xx answer. A 4xx other than 429 is a definite "no"; the caller decides
// what a 5xx means for a create (decisions.md: verify, never retry blindly).
type HTTPError struct {
	Op     string
	Status int
	Detail string // title, error code and detail of the OHIP error body; may be empty
}

func (e *HTTPError) Error() string {
	if e.Detail == "" {
		return fmt.Sprintf("%s: HTTP %d", e.Op, e.Status)
	}
	return fmt.Sprintf("%s: HTTP %d (%s)", e.Op, e.Status, e.Detail)
}

// Definite reports whether the call surely did not change anything: a 4xx other than 429.
// A 5xx, a 429 after the retries and a network error leave the outcome unknown.
func Definite(err error) bool {
	var he *HTTPError
	return errors.As(err, &he) && he.Status >= 400 && he.Status < 500 && he.Status != http.StatusTooManyRequests
}

// problemText extracts the title, error code and detail of an OHIP exceptionDetailType
// error. It never returns the request body; OHIP error texts may quote a value, so callers
// storing it pass it through store.Scrub.
func problemText(body []byte) string {
	type item struct {
		Title     string `json:"title"`
		Detail    string `json:"detail"`
		Code      string `json:"code"`
		ShortText string `json:"shortText"`
		Value     string `json:"value"`
	}
	var p struct {
		Title   string `json:"title"`
		Detail  string `json:"detail"`
		Code    string `json:"o:errorCode"`
		Details []item `json:"o:errorDetails"`
		// OPERA's own shapes, seen on UAT for some 400s: errors / warnings lists.
		Errors   json.RawMessage `json:"errors"`
		Warnings json.RawMessage `json:"warnings"`
	}
	if json.Unmarshal(body, &p) != nil {
		return excerpt(body)
	}
	var parts []string
	add := func(vs ...string) {
		for _, v := range vs {
			if v = strings.TrimSpace(v); v != "" && !slices.Contains(parts, v) {
				parts = append(parts, v)
			}
		}
	}
	add(p.Title, p.Code, p.Detail)
	for _, d := range p.Details {
		add(d.Title, d.Code, d.Detail)
	}
	for _, raw := range []json.RawMessage{p.Errors, p.Warnings} {
		var list []item
		if json.Unmarshal(raw, &list) != nil {
			var wrapped struct {
				Error   []item `json:"error"`
				Warning []item `json:"warning"`
			}
			if json.Unmarshal(raw, &wrapped) == nil {
				list = append(wrapped.Error, wrapped.Warning...)
			}
		}
		for _, e := range list {
			add(e.Title, e.ShortText, e.Code, e.Value, e.Detail)
		}
	}
	if len(parts) == 0 {
		return excerpt(body)
	}
	out := strings.Join(parts, "; ")
	if len(out) > 500 {
		out = strings.ToValidUTF8(out[:500], "") + "..."
	}
	return out
}

// longDigits: runs that could be card numbers or tokens; an excerpt never shows them.
var longDigits = regexp.MustCompile(`\d{9,}`)

// excerpt is the start of an answer the parser does not know, so a refusal is never reported
// without its reason. Long digit runs are masked; OHIP answers do not carry request bodies.
func excerpt(body []byte) string {
	s := strings.Join(strings.Fields(string(body)), " ")
	if s == "" {
		return ""
	}
	if len(s) > 300 {
		s = strings.ToValidUTF8(s[:300], "") + "..."
	}
	return "answer: " + longDigits.ReplaceAllString(s, "[number]")
}
