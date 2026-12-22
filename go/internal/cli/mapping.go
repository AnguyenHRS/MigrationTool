package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/config"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/preflight"
	"oxi2ohip/internal/utility"
)

// runMapping handles `mapping check [--offline]`:
//   - no flag: fetch the cloud lists (read-only) and report cloud codes missing in the cloud;
//   - --offline --catalogue <dir>: the same check against a snapshot, no network;
//   - --offline alone: only the checks that need no catalogue.
func runMapping(ctx context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "codes" {
		return runMappingCodes(ctx, args[1:], g, stdout, stderr)
	}
	if len(args) == 0 || args[0] != "check" {
		fmt.Fprintln(stderr, "usage: oxi2ohip mapping check [--offline] | mapping codes <folder>")
		return exitError
	}
	fs := newFlagSet("mapping check", g, stderr)
	offline := fs.Bool("offline", false, "no cloud calls; with --catalogue, check against the snapshot (--catalogue alone also reads the snapshot instead of the cloud)")
	if err := fs.Parse(args[1:]); err != nil {
		return exitError
	}

	settings, err := config.LoadSettings(g.settings)
	if err != nil {
		fmt.Fprintln(stderr, "mapping check:", err)
		return exitError
	}
	set, err := mapping.Load(g.mapping)
	if err != nil {
		fmt.Fprintln(stderr, "mapping check:", err)
		return exitError
	}

	var problems []mapping.Problem
	switch {
	case *offline && g.catalogue == "":
		problems = mapping.CheckOffline(set, settings.UseDefaultMappingValue)
	default:
		var cat *catalogue.Catalogue
		// A saved copy is read whenever one is named (as validate does): the lists are
		// downloaded once, not again for every check.
		if *offline || g.catalogue != "" {
			cat, err = catalogue.Read(g.catalogue)
		} else {
			cat, err = fetchCatalogue(ctx, g, stderr)
		}
		if err != nil {
			fmt.Fprintln(stderr, "mapping check:", err)
			return exitError
		}
		var unchecked []string
		problems, unchecked = catalogue.CheckMapping(set, cat, settings.UseDefaultMappingValue)
		if len(unchecked) > 0 {
			fmt.Fprintln(stderr, "not checked against the cloud (no cloud list):", strings.Join(unchecked, ", "))
		}
	}

	if problems == nil {
		problems = []mapping.Problem{} // print [] rather than null
	}
	if err := writeJSON(stdout, problems); err != nil {
		fmt.Fprintln(stderr, "mapping check:", err)
		return exitError
	}
	if mapping.HasErrors(problems) { // warnings alone would be listed, exit 0
		return exitProblems
	}
	return exitOK
}

// ExportCode is one V5 code an export uses for a mapping file. Fields are in sorted key order.
type ExportCode struct {
	Cloud string `json:"cloud"` // what it resolves to now; "" when it does not resolve
	Code  string `json:"code"`
	Count int    `json:"count"` // lookups in the export (a code used by many records counts often)
	Rule  string `json:"rule"`  // how it resolves: explicit, sameCode, asIs, default; "" when it does not
}

// runMappingCodes handles `mapping codes <folder>`: every OXI file of the folder is transformed
// offline (as validate --offline) while the resolver records each V5 code it is asked for, so
// the output is, per mapping file, the codes the export really uses. The utility exports (CSV,
// phase 16b) of the folder add their codes (rooms, OOO/OOS reasons); other CSV files are skipped.
// Codes only, no values of the records; no cloud call.
func runMappingCodes(ctx context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	fs := newFlagSet("mapping codes", g, stderr)
	subfolders := fs.Bool("subfolders", false, "also the XML files of subfolders (never Success, Failed, Failed_update, Pending, Ignore)")
	if err := fs.Parse(args); err != nil {
		return exitError
	}
	folder := fs.Arg(0)
	if fs.NArg() > 0 {
		if err := fs.Parse(fs.Args()[1:]); err != nil { // flags after the folder
			return exitError
		}
	}
	if folder == "" || fs.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: oxi2ohip mapping codes <folder> [--subfolders]")
		return exitError
	}
	fail := func(err error) int {
		fmt.Fprintln(stderr, "mapping codes:", err)
		return exitError
	}
	files, err := xmlFiles(folder, *subfolders)
	if err != nil {
		return fail(err)
	}
	csvs, err := filesWithExt(folder, *subfolders, ".csv")
	if err != nil {
		return fail(err)
	}
	if len(files) == 0 && len(csvs) == 0 {
		return fail(fmt.Errorf("no .xml or .csv files in %s", folder))
	}
	cache := codesCacheFrom(ctx)
	key := ""
	if cache != nil {
		key = codesKey(g, files, csvs)
	}
	var (
		in     transformInput
		resort string
		counts map[string]map[string]int // mapping file -> V5 code -> lookups
		reused bool
	)
	if key != "" {
		resort, counts, reused = cache.get(key)
	}
	if reused {
		in, err = loadCommonInput(g, resort, stderr)
	} else {
		in, resort, counts, err = readExportCodes(ctx, g, files, csvs, stderr)
		if err == nil && key != "" {
			cache.put(key, resort, counts)
		}
	}
	if err != nil {
		return fail(err)
	}
	plain := in.resolver

	out := map[string][]ExportCode{}
	for file, codes := range counts {
		list := make([]ExportCode, 0, len(codes))
		for code, n := range codes {
			res, err := plain.Resolve(file, code)
			if errors.Is(err, mapping.ErrNotOnSale) {
				// A reservation can use the rate, so it needs no mapping. Another record that
				// uses it is an error in validate, which says why.
				res, _, err = plain.ResolveReservationRate(code)
			}
			if err != nil {
				res = mapping.Result{}
			}
			list = append(list, ExportCode{Cloud: res.Code, Code: code, Count: n, Rule: string(res.Rule)})
		}
		sort.Slice(list, func(i, j int) bool { return list[i].Code < list[j].Code })
		out[file+".json"] = list
	}
	if err := writeJSON(stdout, out); err != nil {
		return fail(err)
	}
	return exitOK
}

// readExportCodes transforms the export offline and counts, per mapping file, every V5 code the
// resolver is asked for; the utility CSVs add theirs. It returns the input it built (its
// resolver without the counting hook) and the resort the input was loaded for.
func readExportCodes(ctx context.Context, g *globals, files, csvs []string, stderr io.Writer) (transformInput, string, map[string]map[string]int, error) {
	counts := map[string]map[string]int{}
	add := func(file, v5 string, n int) {
		if mapping.IsExcluded(file, v5) {
			return // left out on purpose (phase 29f): never listed for mapping
		}
		if counts[file] == nil {
			counts[file] = map[string]int{}
		}
		counts[file][v5] += n
	}
	// Each file is parsed once, on every core (as validate, phase 29c).
	ctx = oxi.WithParsed(ctx, files, runtime.NumCPU())
	resort := firstResort(files)
	var csvCodes []utility.CSVCodes
	for _, f := range csvs {
		c, ok, err := utility.ExportCodes(f)
		if err != nil {
			return transformInput{}, "", nil, err
		}
		if !ok {
			fmt.Fprintf(stderr, "warning: %s is not a utility export (room status, OOO/OOS, deposit or guest ledger): skipped\n", filepath.Base(f))
			continue
		}
		csvCodes = append(csvCodes, c)
		if resort == "" {
			resort = c.Resort
		}
	}
	in, err := loadCommonInput(g, resort, stderr)
	if err != nil {
		return transformInput{}, "", nil, err
	}
	plain := in
	in.resolver.Seen = func(file, v5 string) { add(file, v5, 1) }
	for _, c := range csvCodes {
		for file, codes := range c.Codes {
			for code, n := range codes {
				add(file, code, n)
			}
		}
	}
	if len(files) > 0 {
		ropt, err := reservationOptions(in, g, stderr)
		if err != nil {
			return transformInput{}, "", nil, err
		}
		ropt.CancellationSync = true // every code the export uses, the cancellation reasons too
		ropt.SendDiscounts = true    // and the discount reasons (phase 43b), whatever the setting
		if ropt.HasToken == nil {
			ropt.HasToken = func(string, string) bool { return false }
		}
		preflight.OfflineFiles(ctx, files, preflight.Options{Profile: profileOptions(in), Reservation: ropt, Block: blockOptions(in), Package: packageOptions(in), Rate: rateOptions(in), Restriction: restrictionOptions(in)})
	}
	return plain, resort, counts, nil
}
