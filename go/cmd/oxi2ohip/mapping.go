package main

import (
	"context"
	"fmt"
	"io"
	"strings"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/config"
	"oxi2ohip/internal/mapping"
)

// runMapping handles `mapping check [--offline]`:
//   - no flag: fetch the cloud lists (read-only) and report cloud codes missing in the cloud;
//   - --offline --catalogue <dir>: the same check against a snapshot, no network;
//   - --offline alone: only the checks that need no catalogue.
func runMapping(ctx context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "check" {
		fmt.Fprintln(stderr, "usage: oxi2ohip mapping check [--offline]")
		return exitError
	}
	fs := newFlagSet("mapping check", g, stderr)
	offline := fs.Bool("offline", false, "no cloud calls; with --catalogue, check against the snapshot")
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
		if *offline {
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
	if len(problems) > 0 {
		return exitProblems
	}
	return exitOK
}
