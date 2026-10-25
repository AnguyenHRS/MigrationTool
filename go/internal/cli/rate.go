package cli

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"oxi2ohip/internal/ohip"
)

const rateUsage = "usage: oxi2ohip rate show <rate plan code>..."

// rateShowItem is one line of `rate show`. Fields are in sorted key order.
type rateShowItem struct {
	Code  string                `json:"code"`
	Found bool                  `json:"found"`
	Plan  *ohip.RatePlanDetails `json:"plan,omitempty"`
}

// runRate handles `rate show <code>...` (phase 13c): it reads rate plans and their schedules
// from OPERA Cloud with the read-only transport, to check a parent rate before posting and to
// read back what a post stored. Exit 1 when a code is not found.
func runRate(ctx context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "show" {
		fmt.Fprintln(stderr, rateUsage)
		return exitError
	}
	fs := newFlagSet("rate show", g, stderr)
	if err := fs.Parse(args[1:]); err != nil {
		return exitError
	}
	if fs.NArg() == 0 {
		fmt.Fprintln(stderr, rateUsage)
		return exitError
	}
	client, err := connectReadOnly(g, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "rate:", err)
		return exitError
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	out := []rateShowItem{}
	missing := false
	for _, code := range fs.Args() {
		code = strings.TrimSpace(code)
		plan, err := client.ReadRatePlan(ctx, code)
		if err != nil {
			fmt.Fprintln(stderr, "rate:", err)
			return exitError
		}
		missing = missing || plan == nil
		out = append(out, rateShowItem{Code: code, Found: plan != nil, Plan: plan})
	}
	if err := writeJSON(stdout, out); err != nil {
		fmt.Fprintln(stderr, "rate:", err)
		return exitError
	}
	if missing {
		return exitProblems
	}
	return exitOK
}
