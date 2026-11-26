package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/orchestrator"
	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/preflight"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

const validateUsage = "usage: oxi2ohip validate <folder> [--offline] [--subfolders] [--files <path>]"

// runValidate handles `validate <folder> [--offline]`: it prints every problem of the folder
// as a JSON list and changes nothing. Online it also checks the blocks and the availability
// in the cloud, read-only, with codes resolved against the live catalogue unless
// --catalogue names a snapshot. Exit 1 when a problem blocks posting; warnings alone exit 0,
// as with `post --dry-run`. --files also writes each file's outcome (Ready, Failed, Ignore;
// preflight.FileOutcomes) as JSON, for sorting the folder before the post; {} when an error
// names no file, so nothing can be sorted.
func runValidate(ctx context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	fset := newFlagSet("validate", g, stderr)
	offline := fset.Bool("offline", false, "skip the cloud checks (blocks, availability)")
	subfolders := fset.Bool("subfolders", false, "also the XML files of subfolders (never Success, Failed, Failed_update, Pending, Ignore)")
	filesOut := fset.String("files", "", "also write each file's outcome (Ready, Failed, Ignore, Update) to this JSON file")
	if err := fset.Parse(args); err != nil {
		return exitError
	}
	if fset.NArg() == 0 {
		fmt.Fprintln(stderr, validateUsage)
		return exitError
	}
	folder := fset.Arg(0)
	if err := fset.Parse(fset.Args()[1:]); err != nil { // flags after the folder
		return exitError
	}
	if fset.NArg() != 0 {
		fmt.Fprintln(stderr, validateUsage)
		return exitError
	}
	issues, files, facts, err := validate(ctx, folder, *offline, *subfolders, g, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "validate:", err)
		return exitError
	}
	// A version Failed by another version's error says which version and what (2026-11-26).
	issues = append(issues, preflight.VersionNotes(issues, facts)...)
	if issues == nil {
		issues = []preflight.Issue{} // print [] rather than null
	}
	if *filesOut != "" {
		outcomes := preflight.FileOutcomes(files, issues, facts)
		if outcomes == nil {
			outcomes = map[string]string{}
		}
		var b bytes.Buffer
		if err := writeJSON(&b, outcomes); err == nil {
			err = os.WriteFile(*filesOut, b.Bytes(), 0o644)
		}
		if err != nil {
			fmt.Fprintln(stderr, "validate:", err)
			return exitError
		}
	}
	if err := writeJSON(stdout, issues); err != nil {
		fmt.Fprintln(stderr, "validate:", err)
		return exitError
	}
	if preflight.HasErrors(issues) {
		return exitProblems
	}
	return exitOK
}

func validate(ctx context.Context, folder string, offline, subfolders bool, g *globals, stderr io.Writer) ([]preflight.Issue, []string, preflight.Facts, error) {
	var facts preflight.Facts
	files, err := xmlFiles(folder, subfolders)
	if err != nil {
		return nil, nil, facts, err
	}
	if len(files) == 0 {
		return nil, nil, facts, fmt.Errorf("no .xml files in %s", folder)
	}

	var client *ohip.Client
	var in transformInput
	if offline {
		in, err = loadCommonInput(g, firstResort(files), stderr)
	} else {
		if client, err = connectReadOnly(g, stderr); err != nil {
			return nil, nil, facts, err
		}
		in, err = onlineInput(ctx, client, g, files, stderr)
	}
	if err != nil {
		return nil, nil, facts, err
	}
	ropt, err := reservationOptions(in, g, stderr)
	if err != nil {
		return nil, nil, facts, err
	}
	if ropt.HasToken == nil {
		// No token file: no card can be posted, so each one is reported (cli-contract.md).
		ropt.HasToken = func(string, string) bool { return false }
	}
	withCardNumbers(&ropt, files, in.settings, stderr)
	opt := preflight.Options{Profile: profileOptions(in), Reservation: ropt, Block: blockOptions(in), Package: packageOptions(in), Rate: rateOptions(in), Restriction: restrictionOptions(in), Workers: in.settings.Workers}

	// Every stage below reads the files: each is parsed once, on every core (phase 29c).
	ctx = oxi.WithParsed(ctx, files, runtime.NumCPU())
	// Stop (the app's Cancel) ends the check here and between the stages below: WithParsed
	// returns early on a cancel, and the stages would otherwise parse the rest themselves.
	if err := ctx.Err(); err != nil {
		return nil, nil, facts, err
	}

	// Read-only: validate never creates or changes the job store. Reservations already posted
	// hold their rooms in the cloud already; and with Update changed records = No, files whose
	// records are in the cloud and changed are set aside unvalidated (UPDATE, phase 19).
	st, err := store.OpenReadOnly(g.store)
	switch {
	case errors.Is(err, os.ErrNotExist):
		st = nil
	case err != nil:
		return nil, nil, facts, err
	default:
		defer st.Close()
	}
	opt.Store = st
	checked := files
	var aside []preflight.Issue
	if !in.settings.UpdateChangedRecords && st != nil {
		changed := orchestrator.ChangedFiles(ctx, st, files, ropt)
		facts.Changed = map[string]bool{}
		checked = nil
		for _, f := range files {
			if why, ok := changed[f]; ok {
				facts.Changed[filepath.ToSlash(f)] = true
				aside = append(aside, preflight.Issue{File: f, Severity: transform.SeverityWarning, Problem: orchestrator.ChangedProblem(why)})
			} else {
				checked = append(checked, f)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, facts, err
	}
	issues, more := preflight.OfflineFiles(ctx, checked, opt)
	if err := ctx.Err(); err != nil {
		return nil, nil, facts, err
	}
	facts.Past, facts.Groups = more.Past, more.Groups
	issues = append(aside, issues...)
	if offline {
		preflight.Sort(issues)
		return issues, files, facts, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	online, err := preflight.Online(ctx, checked, opt, st, client)
	if err != nil {
		return nil, nil, facts, err
	}
	issues = append(issues, online...)
	if err := ctx.Err(); err != nil {
		return nil, nil, facts, err
	}
	if in.settings.UpdateChangedRecords {
		// Phase 19f: a block the post will shift needs the exports of the reservations it holds
		// in the same run (the post's own check, so the two never disagree).
		shifts, err := orchestrator.CheckBlockShifts(ctx, client, st, checked, ropt, opt.Block)
		if err != nil {
			return nil, nil, facts, err
		}
		issues = append(issues, shifts...)
	}
	preflight.Sort(issues)
	return issues, files, facts, nil
}

// onlineInput resolves codes against the live catalogue, as posting will, unless
// --catalogue names a snapshot.
// It also reads the business date: traces dated before it are not migrated.
func onlineInput(ctx context.Context, client *ohip.Client, g *globals, files []string, stderr io.Writer) (transformInput, error) {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	date, err := client.GetBusinessDate(cctx)
	if err != nil {
		return transformInput{}, err
	}
	var in transformInput
	if g.catalogue != "" {
		in, err = loadCommonInput(g, firstResort(files), stderr)
	} else {
		var cat *catalogue.Catalogue
		if cat, err = catalogue.Fetch(cctx, client); err == nil {
			in, err = loadCommonInputWith(g, firstResort(files), cat, stderr)
		}
	}
	in.businessDate = date
	if err == nil && hasPackageFiles(files) {
		// Package forecast groups have no mapping file: the cloud list decides (decisions.md
		// 2026-10-25). Read only when the run has packages.
		in.forecastGroups, err = client.GetPackageForecastGroups(cctx)
		// Package group members (phase 39): each code is read once (getPackage). A read that
		// fails is not taken as an absent package; the post checks again.
		// The check runs after onlineInput returns (in the offline stage of validate), so each
		// read takes its own timeout from the caller's ctx: cctx is cancelled by then (39c).
		// The same read gives the member's description, sent in the dry run's body as in the post's.
		type member struct {
			desc  string
			found bool
		}
		seen := map[string]member{}
		read := func(code string) member {
			if v, ok := seen[code]; ok {
				return v
			}
			pctx, pcancel := context.WithTimeout(ctx, 2*time.Minute)
			desc, found, gerr := client.PackageDescription(pctx, code)
			pcancel()
			if gerr != nil {
				fmt.Fprintf(stderr, "warning: package %s: %v; not checked\n", code, gerr)
				found = true
			}
			seen[code] = member{desc, found}
			return seen[code]
		}
		in.packageExists = func(code string) bool { return read(code).found }
		in.packageDescription = func(code string) string { return read(code).desc }
	}
	if err == nil {
		// A rate package code that is no package may be a package group OPERA Cloud has (phase
		// 40f): one getPackageGroups per code, each with its own timeout (see above).
		groups := map[string]bool{}
		in.packageGroupExists = func(code string) bool {
			if v, ok := groups[code]; ok {
				return v
			}
			gctx, gcancel := context.WithTimeout(ctx, 2*time.Minute)
			_, found, gerr := client.GetPackageGroup(gctx, code)
			gcancel()
			if gerr != nil {
				fmt.Fprintf(stderr, "warning: package group %s: %v; not checked\n", code, gerr)
			}
			groups[code] = found && gerr == nil
			return groups[code]
		}
	}
	return in, err
}

func hasPackageFiles(files []string) bool {
	for _, f := range files {
		if oxi.IsPackageFile(f) {
			return true
		}
	}
	return false
}
