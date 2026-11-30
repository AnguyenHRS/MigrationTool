package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	"oxi2ohip/internal/auth"
	"oxi2ohip/internal/config"
	"oxi2ohip/internal/ohip"
)

// newHTTPClient builds the run's shared client. Tests replace it to trust an httptest TLS server.
var newHTTPClient = func() *http.Client {
	return &http.Client{Timeout: 60 * time.Second}
}

// runPing proves the connection: config valid, token issued, business date readable.
func runPing(ctx context.Context, g globals, stdout, stderr io.Writer) int {
	cfg, warnings, err := config.Load(g.env)
	for _, w := range warnings {
		fmt.Fprintln(stderr, "warning:", w)
	}
	if err != nil {
		fmt.Fprintln(stderr, "ping:", err)
		return exitError
	}
	if _, err := config.LoadSettings(g.settings); err != nil {
		fmt.Fprintln(stderr, "ping:", err)
		return exitError
	}

	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	hc := newHTTPClient()
	// GETs only (and the token request): Claude Code may run this on production (rule 10).
	hc.Transport = ohip.ReadOnly(hc.Transport)
	tokens := auth.New(cfg, hc)
	if _, err := tokens.Token(ctx); err != nil {
		fmt.Fprintln(stderr, "ping:", err)
		return exitError
	}
	client, err := ohip.New(cfg, tokens, hc)
	if err != nil {
		fmt.Fprintln(stderr, "ping:", err)
		return exitError
	}
	date, err := client.GetBusinessDate(ctx)
	if err != nil {
		fmt.Fprintln(stderr, "ping:", err)
		return exitError
	}

	out := map[string]any{"tokenOk": true, "businessDate": date, "hotelId": cfg.HotelID}
	if err := writeJSON(stdout, out); err != nil {
		fmt.Fprintln(stderr, "ping:", err)
		return exitError
	}
	return exitOK
}
