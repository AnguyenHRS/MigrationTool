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
	// The app's Check passes one card cache to both its parts (phase 56b): the online part
	// opens only the files that changed since the offline part. Review and Post never use it.
	if _, _, err := withCardNumbers(ctx, &ropt, files, in.settings, oxi.CardCacheFrom(ctx), stderr); err != nil {
		return nil, nil, facts, err
	}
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
		changed, older := orchestrator.ChangedFilesStamped(ctx, st, files, ropt, stampType(in.settings) != "")
		facts.Changed = map[string]bool{}
		// The older messages of a profile or block set aside leave the check with it, for
		// Ignore (phase 59a): checked alone, an older file would look like the one to post.
		olderFile := map[string]bool{}
		for _, i := range older {
			olderFile[i.File] = true
		}
		aside = append(aside, older...)
		checked = nil
		for _, f := range files {
			if why, ok := changed[f]; ok {
				facts.Changed[filepath.ToSlash(f)] = true
				aside = append(aside, preflight.Issue{File: f, Severity: transform.SeverityWarning, Problem: orchestrator.ChangedProblem(why)})
			} else if !olderFile[f] {
				checked = append(checked, f)
			}
		}
		facts.Older = map[string]bool{}
		for f := range olderFile {
			facts.Older[filepath.ToSlash(f)] = true
		}
	}
	// An export older than the version in OPERA Cloud is not sent (phase 59b): Ignore, not checked,
	// with its own older messages, whichever Update changed records is.
	olderIssues, olderFiles, err := orchestrator.OlderThanCloud(ctx, st, checked, ropt)
	if err != nil {
		return nil, nil, facts, err
	}
	if len(olderFiles) > 0 {
		aside = append(aside, olderIssues...)
		rest := checked[:0:0]
		for _, f := range checked {
			if !olderFiles[f] {
				rest = append(rest, f)
			}
		}
		checked = rest
		if facts.Older == nil {
			facts.Older = map[string]bool{}
		}
		for f := range olderFiles {
			facts.Older[filepath.ToSlash(f)] = true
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
	if len(more.Older) > 0 && facts.Older == nil {
		facts.Older = map[string]bool{}
	}
	for f := range more.Older {
		facts.Older[f] = true
	}
	issues = append(aside, issues...)
	// A file copied into the wrong hotel folder (phase 50): warnings only, on every file.
	recorded := ""
	if st != nil {
		if recorded, err = st.V5Resort(ctx); err != nil {
			return nil, nil, facts, err
		}
	}
	issues = append(issues, preflight.ResortIssues(ctx, files, recorded)...)
	if err := ctx.Err(); err != nil {
		return nil, nil, facts, err
	}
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
