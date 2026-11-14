package cli

import (
	"context"
	"fmt"
	"io"
	"time"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/postcheck"
)

// runSettings handles `settings check` (phase 23f): the Migration postings settings checked
// against OPERA Cloud's lists of values, read-only. Exit 1 when a value is not in OPERA Cloud;
// an empty value or a list that could not be read is reported and is not a failure.
func runSettings(ctx context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	const use = "usage: oxi2ohip settings check"
	if len(args) == 0 || args[0] != "check" {
		fmt.Fprintln(stderr, use)
		return exitError
	}
	fs := newFlagSet("settings check", g, stderr)
	if err := fs.Parse(args[1:]); err != nil {
		return exitError
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, use)
		return exitError
	}
	s, err := config.LoadSettings(g.settings)
	if err != nil {
		fmt.Fprintln(stderr, "settings check:", err)
		return exitError
	}
	lists := postcheck.Lists{}
	if need := postcheck.Needed(s); len(need) > 0 {
		client, err := connectReadOnly(g, stderr)
		if err != nil {
			fmt.Fprintln(stderr, "settings check:", err)
			return exitError
		}
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		lists = postcheck.Load(ctx, client, need)
		for _, name := range need {
			if e := lists.Errors[name]; e != "" {
				fmt.Fprintf(stderr, "warning: %s not read: %s\n", name, e)
			}
		}
	}
	out := postcheck.Check(s, lists)
	if err := writeJSON(stdout, out); err != nil {
		fmt.Fprintln(stderr, "settings check:", err)
		return exitError
	}
	if postcheck.HasNotInCloud(out) {
		return exitProblems
	}
	return exitOK
}
