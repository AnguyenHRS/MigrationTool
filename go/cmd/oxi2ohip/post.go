package main

import (
	"context"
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
)

const postUsage = "usage: oxi2ohip post --dry-run <folder>"

// runPost handles `post --dry-run <folder>`: it plans every request of the folder into a run
// folder next to the job store and prints the summary. Live posting is phase 8.
// Exit 1 when problems or waiting reservations were found.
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
	if !*dryRun {
		fmt.Fprintln(stderr, "post: live posting comes in phase 8; use --dry-run")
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
		Profile: profileOptions(in), Reservation: ropt, Workers: in.settings.Workers, Store: st,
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
