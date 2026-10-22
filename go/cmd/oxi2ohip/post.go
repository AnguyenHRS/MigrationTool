package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"oxi2ohip/internal/orchestrator"
	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/tokens"
)

const postUsage = "usage: oxi2ohip post [--dry-run] <folder>"

// runPost handles `post [--dry-run] <folder>`. With --dry-run it plans every request of the
// folder into a run folder next to the job store and prints the summary; exit 1 when
// problems or waiting reservations were found. Without it, it posts (see runLivePost).
func runPost(ctx context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	fset := newFlagSet("post", g, stderr)
	dryRun := fset.Bool("dry-run", false, "write the planned requests instead of posting")
	if err := fset.Parse(args); err != nil {
		return exitError
	}
	if fset.NArg() == 0 {
		fmt.Fprintln(stderr, postUsage)
		return exitError
	}
	folder := fset.Arg(0)
	if err := fset.Parse(fset.Args()[1:]); err != nil { // flags after the folder
		return exitError
	}
	if fset.NArg() != 0 {
		fmt.Fprintln(stderr, postUsage)
		return exitError
	}
	files, err := xmlFiles(folder)
	if err != nil {
		fmt.Fprintln(stderr, "post:", err)
		return exitError
	}
	if len(files) == 0 {
		fmt.Fprintf(stderr, "post: no .xml files in %s\n", folder)
		return exitError
	}
	if !*dryRun {
		return runLivePost(ctx, files, g, stdout, stderr)
	}
	in, err := loadCommonInput(g, firstResort(files), stderr)
	if err != nil {
		fmt.Fprintln(stderr, "post:", err)
		return exitError
	}
	ropt, err := reservationOptions(in, g, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "post:", err)
		return exitError
	}

	// A dry run reads the job store when there is one and never creates or changes it.
	st, err := store.OpenReadOnly(g.store)
	switch {
	case errors.Is(err, os.ErrNotExist):
		st = nil
	case err != nil:
		fmt.Fprintln(stderr, "post:", err)
		return exitError
	default:
		defer st.Close()
	}

	plan, err := orchestrator.BuildPlan(ctx, files, orchestrator.Options{
		Profile: profileOptions(in), Reservation: ropt, Block: blockOptions(in), Workers: in.settings.Workers, Store: st,
	})
	if err != nil {
		fmt.Fprintln(stderr, "post:", err)
		return exitError
	}
	summary, err := orchestrator.WriteDryRun(plan, filepath.Dir(g.store), time.Now())
	if err != nil {
		fmt.Fprintln(stderr, "post:", err)
		return exitError
	}
	if err := writeJSON(stdout, summary); err != nil {
		fmt.Fprintln(stderr, "post:", err)
		return exitError
	}
	if summary.Problems.Errors > 0 || len(summary.Waiting) > 0 {
		return exitProblems
	}
	return exitOK
}

// runLivePost posts the folder's profiles to OPERA Cloud (UAT unless ALLOW_PRODUCTION),
// each with its AR account, then its reservations, resolving codes against the live
// catalogue unless --catalogue is given. It prints the summary; exit 1 when anything failed,
// was invalid, waits or is unfinished.
func runLivePost(ctx context.Context, files []string, g *globals, stdout, stderr io.Writer) int {
	fail := func(err error) int {
		fmt.Fprintln(stderr, "post:", err)
		return exitError
	}
	client, err := connect(g, false, stderr)
	if err != nil {
		return fail(err)
	}
	in, err := onlineInput(ctx, client, g, files, stderr)
	if err != nil {
		return fail(err)
	}
	if in.hotel != client.HotelID() {
		return fail(fmt.Errorf("hotel %q from the export does not match the configured hotel %q", in.hotel, client.HotelID()))
	}
	ropt := baseReservationOptions(in)
	token, err := liveTokens(g, stderr)
	if err != nil {
		return fail(err)
	}
	// Only cards with a token are kept in the body; the token goes into the request alone.
	ropt.HasToken = func(rid, last4 string) bool { _, ok := token(rid, last4); return ok }
	st, err := store.Open(g.store)
	if err != nil {
		return fail(err)
	}
	defer st.Close()
	dir, run, err := orchestrator.NewRunFolder(filepath.Dir(g.store), time.Now())
	if err != nil {
		return fail(err)
	}
	if err := st.StartRun(ctx, run, "post"); err != nil {
		return fail(err)
	}

	logf := func(format string, args ...any) {
		if g.verbose {
			fmt.Fprintf(stderr, format+"\n", args...)
		}
	}
	res, err := orchestrator.Post(ctx, files, orchestrator.PostOptions{
		Profile: profileOptions(in), Reservation: ropt, Block: blockOptions(in), Token: token,
		Workers: in.settings.Workers, Store: st, Cloud: client,
		MatchFields: in.settings.ProfileMatchFields,
		ARAccounts:  in.settings.ARAccounts, ARType: in.settings.ARAccountType,
		CombineShares: in.settings.CombineShares,
		CheckIn:       in.settings.CheckIn,
		Log:           logf,
	})
	if err != nil {
		return fail(err)
	}
	summary, err := orchestrator.WritePost(res, dir, run)
	if err != nil {
		return fail(err)
	}
	if b, err := json.Marshal(summary); err == nil {
		st.FinishRun(ctx, run, string(b))
	}
	if err := writeJSON(stdout, summary); err != nil {
		return fail(err)
	}
	p, a, r := summary.Profiles, summary.ARAccounts, summary.Reservations
	if summary.Problems.Errors > 0 || p.Failed+p.Invalid+p.Unfinished+a.Failed+a.Unfinished > 0 ||
		r.Failed+r.Invalid+r.Unfinished+r.Waiting+summary.Routing.Failed+summary.Routing.Unfinished > 0 {
		return exitProblems
	}
	if s := summary.Shares; s != nil && s.Failed+s.Invalid+s.Unfinished+s.Waiting > 0 {
		return exitProblems
	}
	if b := summary.Blocks; b != nil && b.Failed+b.Invalid+b.Unfinished+b.Waiting > 0 {
		return exitProblems
	}
	if l := summary.BlockLinks; l != nil && l.Failed+l.Unfinished+l.Waiting > 0 {
		return exitProblems
	}
	if c := summary.CheckIns; c != nil && c.Failed+c.Invalid+c.Unfinished+c.Waiting > 0 {
		return exitProblems
	}
	return exitOK
}

// liveTokens loads the token file for a live post. Without one no card is posted (each is
// reported as a warning by the transformer), never a placeholder.
func liveTokens(g *globals, stderr io.Writer) (orchestrator.TokenFunc, error) {
	tf, err := tokens.Load(g.tokens)
	switch {
	case err == nil:
		return func(rid, last4 string) (string, bool) {
			e, ok := tf.Lookup(rid, last4)
			return e.Token.Reveal(), ok
		}, nil
	case errors.Is(err, os.ErrNotExist) && g.tokens == defaultTokens:
		fmt.Fprintf(stderr, "warning: no %s: reservations are posted without cards\n", g.tokens)
		return func(string, string) (string, bool) { return "", false }, nil
	}
	return nil, err
}

// xmlFiles lists the .xml files under folder, sorted.
func xmlFiles(folder string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(folder, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.EqualFold(filepath.Ext(path), ".xml") {
			out = append(out, path)
		}
		return nil
	})
	sort.Strings(out)
	return out, err
}

// firstResort is the V5 resort code of the first readable file: the hotel ID fallback when
// there is no .env (a dry run works offline).
func firstResort(files []string) string {
	for _, f := range files {
		if parsed, err := oxi.ParseFile(f); err == nil {
			if r := strings.TrimSpace(fileResort(parsed)); r != "" {
				return r
			}
		}
	}
	return ""
}
