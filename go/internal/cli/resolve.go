package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/resolve"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/v5extract"
)

const resolveUsage = `usage: oxi2ohip resolve check <kind> <file.csv> [<extract>]
       oxi2ohip resolve apply --code <day code> <kind> <file.csv> [<extract>]
       oxi2ohip resolve template <kind> [<extract>]
kind: reservation (needs the V5 future reservations extract), block or ar`

// resolveToday is the system date of the day code; tests replace it.
var resolveToday = time.Now

// resolveSummary is the JSON printed by `resolve check` and `resolve apply`. Fields are in
// sorted key order.
type resolveSummary struct {
	Counts  resolve.Counts   `json:"counts"`
	Kind    resolve.Kind     `json:"kind"`
	Lines   []resolve.Result `json:"lines"`
	Written *int             `json:"written,omitempty"` // apply only
}

// runResolve handles `resolve` (phase 23c): records the user created by hand in OPERA Cloud are
// told to the job store from a CSV file. check and template are read-only; apply needs the day
// code, holds the run lock and sends nothing to OPERA Cloud (its client is read-only too).
func runResolve(ctx context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, resolveUsage)
		return exitError
	}
	sub := args[0]
	fs := newFlagSet("resolve "+sub, g, stderr)
	code := fs.String("code", "", "the day code (apply only; the code of the card-number switch)")
	if err := fs.Parse(args[1:]); err != nil {
		return exitError
	}
	fail := func(err error) int {
		fmt.Fprintln(stderr, "resolve:", err)
		return exitError
	}
	pos := fs.Args()
	switch {
	case sub == "template" && (len(pos) == 1 || len(pos) == 2):
	case (sub == "check" || sub == "apply") && (len(pos) == 2 || len(pos) == 3):
	default:
		fmt.Fprintln(stderr, resolveUsage)
		return exitError
	}
	if sub != "apply" && *code != "" {
		return fail(errors.New("--code belongs to apply"))
	}
	kind, err := resolve.ParseKind(pos[0])
	if err != nil {
		return fail(err)
	}
	extractAt := 2
	if sub == "template" {
		extractAt = 1
	}
	var extract []v5extract.Reservation
	if len(pos) > extractAt {
		if kind != resolve.KindReservation {
			return fail(errors.New("the extract belongs to kind reservation"))
		}
		if extract, err = v5extract.Load(pos[extractAt]); err != nil {
			return fail(err)
		}
	}

	if sub == "template" {
		return resolveTemplate(ctx, g, kind, extract, stdout, stderr)
	}
	if sub == "apply" {
		// The code first: a wrong code reads and writes nothing, and the right one is never shown.
		if err := config.CheckDayCode(*code, resolveToday()); err != nil {
			return fail(fmt.Errorf("%w: nothing written", err))
		}
	}
	f, err := os.Open(pos[1])
	if err != nil {
		return fail(err)
	}
	lines, err := resolve.ReadCSV(kind, f)
	f.Close()
	if err != nil {
		return fail(fmt.Errorf("%s: %w", pos[1], err))
	}
	var st *store.Store
	if sub == "apply" {
		st, err = store.Open(g.store) // holds the run lock until Close
	} else {
		st, err = store.OpenReadOnly(g.store)
	}
	if errors.Is(err, os.ErrNotExist) {
		return fail(fmt.Errorf("no job store at %s", g.store))
	}
	if err != nil {
		return fail(err)
	}
	defer st.Close()
	client, err := connectReadOnly(g, stderr)
	if err != nil {
		return fail(err)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	in := resolve.Input{Kind: kind, Lines: lines, Extract: extract, Store: st, Cloud: client}

	var s resolveSummary
	s.Kind = kind
	if sub == "check" {
		if s.Lines, err = resolve.Check(ctx, in); err != nil {
			return fail(err)
		}
	} else {
		var n int
		s.Lines, n, err = resolve.Apply(ctx, in, *code, resolveToday())
		s.Written = &n
		if err != nil {
			return fail(err)
		}
	}
	s.Counts = resolve.Count(s.Lines)
	if err := writeJSON(stdout, s); err != nil {
		return fail(err)
	}
	if s.Counts.Refused > 0 {
		if sub == "apply" {
			fmt.Fprintf(stderr, "resolve: %d line(s) refused, not written; %d written\n", s.Counts.Refused, *s.Written)
		}
		return exitProblems
	}
	return exitOK
}

// resolveTemplate prints the kind's CSV on stdout: the V5 column filled with the records whose
// create job is open in the job store (none when there is no store yet).
func resolveTemplate(ctx context.Context, g *globals, kind resolve.Kind, extract []v5extract.Reservation, stdout, stderr io.Writer) int {
	st, err := store.OpenReadOnly(g.store)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		fmt.Fprintln(stderr, "resolve:", err)
		return exitError
	}
	if st != nil {
		defer st.Close()
	}
	n, err := resolve.Template(ctx, stdout, kind, extract, st)
	if err != nil {
		fmt.Fprintln(stderr, "resolve:", err)
		return exitError
	}
	fmt.Fprintf(stderr, "resolve: %d line(s) to fill\n", n)
	return exitOK
}
