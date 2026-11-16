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
// against OPERA Cloud's lists of values, and the child buckets against OPERA Controls (phase
// 26a), read-only. Exit 1 when a value is not in OPERA Cloud or loaded buckets differ; an empty
// value or a list that could not be read is reported and is not a failure.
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
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	// The child buckets are always read (phase 26a); the posting lists only for set fields. A
	// connection that fails is exit 2 only when a posting list is needed: alone, the buckets
	// item reports it, so the other fields still show.
	need := postcheck.Needed(s)
	client, connErr := connectReadOnly(g, stderr)
	if connErr != nil && len(need) > 0 {
		fmt.Fprintln(stderr, "settings check:", connErr)
		return exitError
	}
	lists := postcheck.Lists{}
	if len(need) > 0 {
		lists = postcheck.Load(ctx, client, need)
		for _, name := range need {
			if e := lists.Errors[name]; e != "" {
				fmt.Fprintf(stderr, "warning: %s not read: %s\n", name, e)
			}
		}
	}
	var cloud [][]int
	readErr := ""
	if connErr != nil {
		readErr = connErr.Error()
	} else if cloud, connErr = client.GetChildBuckets(ctx); connErr != nil {
		readErr = connErr.Error()
	}
	if readErr != "" {
		fmt.Fprintf(stderr, "warning: %s not read: %s\n", postcheck.ListChildBuckets, readErr)
	}
	out := append(postcheck.Check(s, lists), postcheck.CheckChildBuckets(s, cloud, readErr))
	if err := writeJSON(stdout, out); err != nil {
		fmt.Fprintln(stderr, "settings check:", err)
		return exitError
	}
	if postcheck.HasProblems(out) {
		return exitProblems
	}
	return exitOK
}
