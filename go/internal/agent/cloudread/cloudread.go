// Package cloudread lets the AI assistant read OPERA Cloud (phase 10d, decisions.md
// 2026-11-20): GET calls of the operations in docs/ohip-operations.md only, never a write.
//
// The guards, each on its own so one mistake does not open the others:
//   - the operation must be in the generated GET table (internal/ohip/gen/getops);
//   - the host and the hotel come from the selected hotel's .env, never from the assistant;
//   - the HTTP client runs on ohip.ReadOnly, which refuses anything but GET and the token POST;
//   - no parameter that searches by guest data and none with a side effect in OPERA Cloud;
//   - the reply is masked (mask.JSON) before the model sees it;
//   - a production host is read only when the connection allows it: the Claude API connection
//     of the app does, the MCP server (Claude Code / Codex on the PC) never does (CLAUDE.md rule 10);
//   - at most MaxCalls calls per conversation, each one logged without its body.
package cloudread

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"oxi2ohip/internal/agent/mask"
	"oxi2ohip/internal/auth"
	"oxi2ohip/internal/config"
	"oxi2ohip/internal/license"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/ohip/gen/getops"
)

// DefaultMaxCalls bounds one conversation: enough to troubleshoot, too few to download a hotel.
const DefaultMaxCalls = 50

// maxLimit caps a "limit" parameter: one page, never a bulk export.
const maxLimit = 200

// maxBody caps what is read of one reply before masking.
const maxBody = 4 << 20

// TokenProvider gives the OAuth token; *auth.TokenSource in the app, a stub in tests.
type TokenProvider interface {
	Token(ctx context.Context) (string, error)
}

// Options set up a Reader.
type Options struct {
	EnvFile string // the selected hotel's .env
	// AllowProduction: true only for the Claude API connection of the app. The MCP server
	// leaves it false, so Claude Code never reads production (CLAUDE.md rule 10).
	AllowProduction bool
	Guard           func() error // the app's check that the .env fits the selected hotel; nil = none
	LogDir          string       // the conversation's folder: cloud_get.log goes here ("" = no log)
	MaxCalls        int          // 0 = DefaultMaxCalls
	Transport       http.RoundTripper
	Tokens          TokenProvider  // nil = auth.TokenSource from the .env
	Config          *config.Config // tests: the connection itself instead of EnvFile
}

// Reader runs the assistant's GET calls of one conversation.
type Reader struct {
	opts   Options
	mu     sync.Mutex
	calls  int
	cfg    *config.Config
	hc     *http.Client
	tokens TokenProvider
}

// New returns a Reader; the .env is read on the first call.
func New(o Options) *Reader {
	if o.MaxCalls <= 0 {
		o.MaxCalls = DefaultMaxCalls
	}
	return &Reader{opts: o}
}

// blockedParams are query parameters the assistant may not use: they search by guest data
// (the model only sees masked data, so a value here came from somewhere else and would leave
// the PC in a URL), or they change something in OPERA Cloud although the call is a GET.
var blockedParams = map[string]string{}

func init() {
	personal := []string{"accountName", "addresseeName", "birthDate", "city", "communication", "contactNames",
		"email", "fromName", "givenName", "guestDisplayName", "identificationNo", "incognitoGivenName",
		"incognitoName", "keyTrack2", "keyword", "linkedName", "membershipCardNumber", "name", "phone",
		"playerId", "postalCode", "profileName", "relatedProfileName", "remark", "searchString",
		"streetAddress", "superSearch", "surname", "taxID", "text", "wildCard"}
	for _, p := range personal {
		blockedParams[strings.ToLower(p)] = "searches by guest data"
	}
	for _, p := range []string{"markAsRecentlyAccessed", "includeInSession", "logViewProfile"} {
		blockedParams[strings.ToLower(p)] = "changes something in OPERA Cloud"
	}
}

// hotelParams name the hotel in a query: only the configured hotel may be read.
var hotelParams = map[string]bool{"hotelid": true, "hotelids": true, "hotelcode": true, "hotelcodes": true,
	"searchhotelids": true, "multiplehotelssearchhotelids": true, "billinghotelid": true, "blockcriteriahotelcode": true}

// pathValue is one path parameter value: an ID or a code, never a path of its own.
var pathValue = regexp.MustCompile(`^[A-Za-z0-9 ._:@+-]{1,80}$`)

// Find returns the operation for "getX" or "spec/getX" (an ID listed in two specs needs the spec).
func Find(name string) (getops.Op, error) {
	spec, id, ok := strings.Cut(strings.TrimSpace(name), "/")
	if !ok {
		spec, id = "", spec
	}
	var hits []getops.Op
	for _, o := range getops.All {
		if strings.EqualFold(o.ID, id) && (spec == "" || strings.EqualFold(o.Spec, spec)) {
			hits = append(hits, o)
		}
	}
	switch len(hits) {
	case 0:
		return getops.Op{}, fmt.Errorf("%q is not a GET operation of docs/ohip-operations.md: the assistant may call only those (list them with describe)", name)
	case 1:
		return hits[0], nil
	}
	var names []string
	for _, h := range hits {
		names = append(names, h.Spec+"/"+h.ID)
	}
	return getops.Op{}, fmt.Errorf("%q is in several specs; name one of: %s", name, strings.Join(names, ", "))
}

// Describe is the operation's path and parameters, or the list of operations when name is "".
func Describe(name string) (string, error) {
	if strings.TrimSpace(name) == "" {
		var b strings.Builder
		b.WriteString("GET operations the assistant may call (spec/operation: summary):\n")
		for _, o := range getops.All {
			fmt.Fprintf(&b, "%s/%s: %s\n", o.Spec, o.ID, o.Summary)
		}
		return b.String(), nil
	}
	o, err := Find(name)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s/%s: GET %s\n%s\n", o.Spec, o.ID, o.Path, o.Summary)
	var path []string
	for _, p := range o.PathParams {
		if p != "hotelId" {
			path = append(path, p)
		}
	}
	fmt.Fprintf(&b, "path parameters (hotelId is always the selected hotel): %s\n", orNone(path))
	b.WriteString("query parameters (name type; * = required; arrays as a comma-separated list):\n")
	for _, q := range o.Query {
		if why, bad := blockedParams[strings.ToLower(q.Name)]; bad {
			fmt.Fprintf(&b, "  %s - not allowed: %s\n", q.Name, why)
			continue
		}
		req := ""
		if q.Required {
			req = " *"
		}
		fmt.Fprintf(&b, "  %s %s%s\n", q.Name, q.Type, req)
	}
	return b.String(), nil
}

func orNone(l []string) string {
	if len(l) == 0 {
		return "none"
	}
	return strings.Join(l, ", ")
}

// Get calls one GET operation and returns a header line and the masked reply.
func (r *Reader) Get(ctx context.Context, name string, params map[string]string) (string, error) {
	op, err := Find(name)
	if err != nil {
		return "", err
	}
	if r.opts.Guard != nil {
		if err := r.opts.Guard(); err != nil {
			return "", err
		}
	}
	// The host is checked before the credentials are even read: on the MCP path a production
	// hotel stops here.
	host, err := r.host()
	if err != nil {
		return "", err
	}
	prod := !config.IsUATHost(host)
	if prod && !r.opts.AllowProduction {
		return "", errors.New("this hotel is production: OPERA Cloud reads of a production hotel work only through the Claude API connection of the app, never through Claude Code or Codex on this PC")
	}
	cfg, err := r.config()
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(hostOf(cfg.OHIPURL), host) {
		return "", errors.New("the .env changed during the conversation: start a new conversation")
	}
	u, err := buildURL(cfg, op, params)
	if err != nil {
		return "", err
	}
	r.mu.Lock()
	if r.calls >= r.opts.MaxCalls {
		r.mu.Unlock()
		return "", fmt.Errorf("the limit of %d OPERA Cloud reads in this conversation is reached: start a new conversation", r.opts.MaxCalls)
	}
	r.calls++
	n := r.calls
	r.mu.Unlock()

	status, body, err := r.send(ctx, cfg, u)
	r.log(op, u, status, err)
	if err != nil {
		return "", errors.New(mask.Text(err.Error()))
	}
	system := "UAT"
	if prod {
		system = "PRODUCTION, read only"
	}
	head := fmt.Sprintf("%s/%s on hotel %s (%s): HTTP %d (read %d of %d in this conversation; personal and card data masked)\n",
		op.Spec, op.ID, cfg.HotelID, system, status, n, r.opts.MaxCalls)
	return head + mask.JSON(dropLinks(body)), nil
}

// dropLinks removes OHIP's "links" lists: they name the PUT, POST and DELETE operations of the
// record, which the assistant cannot call and should not suggest. A body that is not JSON is
// returned as it is.
func dropLinks(body []byte) []byte {
	var v any
	if json.Unmarshal(body, &v) != nil {
		return body
	}
	var walk func(any)
	walk = func(n any) {
		switch t := n.(type) {
		case map[string]any:
			delete(t, "links")
			for _, e := range t {
				walk(e)
			}
		case []any:
			for _, e := range t {
				walk(e)
			}
		}
	}
	walk(v)
	out, err := json.Marshal(v)
	if err != nil {
		return body
	}
	return out
}

// host is the OHIP host of the hotel, read without the credentials. Anything that is not known
// to be UAT counts as production (CLAUDE.md rule 10).
func (r *Reader) host() (string, error) {
	if r.opts.Config != nil {
		return hostOf(r.opts.Config.OHIPURL), nil
	}
	st, err := config.ReadEnvStatus(r.opts.EnvFile)
	if err != nil {
		return "", err
	}
	if st.Host == "" {
		return "", errors.New("no OHIP_URL in the hotel's .env: set the connection in Step 1 Connect")
	}
	return st.Host, nil
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

func (r *Reader) config() (config.Config, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cfg != nil {
		return *r.cfg, nil
	}
	var cfg config.Config
	if r.opts.Config != nil {
		cfg = *r.opts.Config
	} else {
		var err error
		if cfg, _, err = config.Load(r.opts.EnvFile); err != nil {
			return config.Config{}, err
		}
	}
	r.hc = &http.Client{Transport: ohip.ReadOnly(license.ServerDate(r.opts.Transport)), Timeout: 90 * time.Second}
	r.tokens = r.opts.Tokens
	if r.tokens == nil {
		r.tokens = auth.New(cfg, r.hc)
	}
	r.cfg = &cfg
	return cfg, nil
}

// buildURL fills the path from the operation's template and checks every parameter.
func buildURL(cfg config.Config, op getops.Op, params map[string]string) (*url.URL, error) {
	path := op.Path
	isPath := map[string]bool{}
	for _, p := range op.PathParams {
		isPath[p] = true
		v := params[p]
		if p == "hotelId" {
			if v != "" && !strings.EqualFold(v, cfg.HotelID) {
				return nil, fmt.Errorf("only the selected hotel %s can be read, not %q", cfg.HotelID, v)
			}
			v = cfg.HotelID
		}
		if !pathValue.MatchString(v) {
			return nil, fmt.Errorf("path parameter %s: give an ID or code (letters, digits, . _ - : @ +), got %q", p, v)
		}
		path = strings.ReplaceAll(path, "{"+p+"}", url.PathEscape(v))
	}
	known := map[string]getops.Param{}
	for _, q := range op.Query {
		known[strings.ToLower(q.Name)] = q
	}
	query := url.Values{}
	names := make([]string, 0, len(params))
	for k := range params {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		if isPath[k] {
			continue
		}
		q, ok := known[strings.ToLower(k)]
		if !ok {
			return nil, fmt.Errorf("%s has no query parameter %q (describe it to see its parameters)", op.ID, k)
		}
		if why, bad := blockedParams[strings.ToLower(k)]; bad {
			return nil, fmt.Errorf("parameter %s is not allowed: it %s", q.Name, why)
		}
		v := strings.TrimSpace(params[k])
		if hotelParams[strings.ToLower(k)] {
			if v != "" && !strings.EqualFold(v, cfg.HotelID) {
				return nil, fmt.Errorf("only the selected hotel %s can be read, not %q", cfg.HotelID, v)
			}
			v = cfg.HotelID
		}
		if strings.EqualFold(k, "limit") {
			var n int
			if _, err := fmt.Sscan(v, &n); err != nil || n < 1 || n > maxLimit {
				return nil, fmt.Errorf("limit must be 1-%d", maxLimit)
			}
		}
		if q.Type == "array" {
			for _, e := range strings.Split(v, ",") {
				if e = strings.TrimSpace(e); e != "" {
					query.Add(q.Name, e)
				}
			}
			continue
		}
		query.Set(q.Name, v)
	}
	// A required hotel parameter the assistant left out is the selected hotel.
	for _, q := range op.Query {
		if q.Required && hotelParams[strings.ToLower(q.Name)] && query.Get(q.Name) == "" {
			query.Set(q.Name, cfg.HotelID)
		}
	}
	u, err := url.Parse(cfg.OHIPURL + path)
	if err != nil {
		return nil, err
	}
	u.RawQuery = query.Encode()
	return u, nil
}

func (r *Reader) send(ctx context.Context, cfg config.Config, u *url.URL) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return 0, nil, err
	}
	token, err := r.tokens.Token(ctx)
	if err != nil {
		return 0, nil, fmt.Errorf("token: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("x-app-key", cfg.AppKey.Reveal())
	req.Header.Set("x-hotelid", cfg.HotelID)
	req.Header.Set("Accept", "application/json")
	resp, err := r.hc.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	return resp.StatusCode, body, err
}

// log appends one line per call: time, operation, path and query, status. Never a body or a
// header (the token and app key stay out).
func (r *Reader) log(op getops.Op, u *url.URL, status int, callErr error) {
	if r.opts.LogDir == "" {
		return
	}
	line := fmt.Sprintf("%s\t%s/%s\t%s\t%d", time.Now().Format(time.RFC3339), op.Spec, op.ID, u.RequestURI(), status)
	if callErr != nil {
		line += "\t" + mask.Text(callErr.Error())
	}
	f, err := os.OpenFile(filepath.Join(r.opts.LogDir, "cloud_get.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintln(f, line)
}
