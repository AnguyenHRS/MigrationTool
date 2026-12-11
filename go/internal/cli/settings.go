package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/postcheck"
	"oxi2ohip/internal/store"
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
	if err == nil {
		err = s.CheckCLI()
	}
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
		postcheck.AddCashier(ctx, client, s, &lists)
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
	if err := checkStampType(ctx, g.store, s, out); err != nil {
		fmt.Fprintln(stderr, "settings check:", err)
		return exitError
	}
	if err := writeJSON(stdout, out); err != nil {
		fmt.Fprintln(stderr, "settings check:", err)
		return exitError
	}
	if postcheck.HasProblems(out) {
		return exitProblems
	}
	return exitOK
}

// checkStampType (phase 48): a v5IdKeywordType other than the one the job store's profiles
// are stamped with turns its row into a problem (status differs, exit 1), since a post would
// create those profiles again (the post refuses it too). No store = nothing to check.
func checkStampType(ctx context.Context, storePath string, s config.Settings, out []postcheck.Field) error {
	st, err := store.OpenReadOnly(storePath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer st.Close()
	why, err := st.StampTypeChange(ctx, "", stampType(s))
	if err != nil || why == "" {
		return err
	}
	for i := range out {
		if out[i].Key == "v5IdKeywordType" {
			out[i].Status, out[i].Message = postcheck.StatusDiffers, why
			out[i].Fix = "Set the Keyword Type back, or remove the V5 ID keywords first (Post migration, Update OPERA Cloud, Remove V5 ID keywords)."
		}
	}
	return nil
}
