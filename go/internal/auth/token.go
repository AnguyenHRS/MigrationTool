// Package auth gets and caches the OHIP OAuth token (client_credentials with enterpriseId),
// as defined by getToken in docs/ohip-specs/security/v1/publishedoauth.json.
package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"oxi2ohip/internal/config"
)

// maxRefreshSkew: refresh this long before expiry so a token never expires mid-request.
const maxRefreshSkew = 60 * time.Second

// maxTokenAge caps how long a token is reused even if expires_in allows longer
// (docs/decisions.md). Tokens with a shorter expires_in are refreshed sooner.
const maxTokenAge = 5 * time.Hour

// TokenSource returns a cached token and refreshes it when it is about to expire.
// The mutex is held during a refresh so concurrent callers wait for one request
// instead of each fetching their own (the original tool's "already refreshing" lock).
type TokenSource struct {
	cfg  config.Config
	http *http.Client
	now  func() time.Time

	mu        sync.Mutex
	token     string
	refreshAt time.Time
}

// New returns a TokenSource that uses hc for the token request.
func New(cfg config.Config, hc *http.Client) *TokenSource {
	return &TokenSource{cfg: cfg, http: hc, now: time.Now}
}

// Token returns a valid access token, fetching a new one if needed.
func (ts *TokenSource) Token(ctx context.Context) (string, error) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.token != "" && ts.now().Before(ts.refreshAt) {
		return ts.token, nil
	}
	tok, lifetime, err := ts.fetch(ctx)
	if err != nil {
		return "", err
	}
	skew := maxRefreshSkew
	if lifetime/2 < skew {
		skew = lifetime / 2
	}
	reuse := lifetime - skew
	if reuse > maxTokenAge {
		reuse = maxTokenAge
	}
	ts.token = tok
	ts.refreshAt = ts.now().Add(reuse)
	return tok, nil
}

type tokenResponse struct {
	AccessToken string `json:"access_token"`
	ExpiresIn   int64  `json:"expires_in"`
	TokenType   string `json:"token_type"`
}

// errorResponse covers the OAuth ("error") and OHIP ("title") error shapes. Only these
// short fields are reported; the body is never echoed whole.
type errorResponse struct {
	Error string `json:"error"`
	Title string `json:"title"`
}

// TokenPath is the OAuth token operation's path (the call log knows it is no OPERA data write).
const TokenPath = "/oauth/v1/tokens"

func (ts *TokenSource) fetch(ctx context.Context) (string, time.Duration, error) {
	form := url.Values{"grant_type": {"client_credentials"}, "scope": {ts.cfg.Scope}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		ts.cfg.OHIPURL+TokenPath, strings.NewReader(form.Encode()))
	if err != nil {
		return "", 0, fmt.Errorf("token request: %w", err)
	}
	req.SetBasicAuth(ts.cfg.ClientID, ts.cfg.ClientSecret.Reveal())
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("x-app-key", ts.cfg.AppKey.Reveal())
	req.Header.Set("enterpriseId", ts.cfg.EnterpriseID)

	resp, err := ts.http.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("token request: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", 0, fmt.Errorf("token response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", 0, fmt.Errorf("token request failed: HTTP %d%s", resp.StatusCode, describe(body))
	}
	var tr tokenResponse
	if err := json.Unmarshal(body, &tr); err != nil {
		return "", 0, errors.New("token response is not valid JSON")
	}
	if tr.AccessToken == "" {
		return "", 0, errors.New("token response has no access_token")
	}
	if tr.ExpiresIn <= 0 {
		return "", 0, errors.New("token response has no positive expires_in")
	}
	return tr.AccessToken, time.Duration(tr.ExpiresIn) * time.Second, nil
}

func describe(body []byte) string {
	var e errorResponse
	if json.Unmarshal(body, &e) != nil {
		return ""
	}
	msg := e.Error
	if msg == "" {
		msg = e.Title
	}
	if msg == "" {
		return ""
	}
	if len(msg) > 200 {
		msg = msg[:200]
	}
	return " (" + msg + ")"
}
