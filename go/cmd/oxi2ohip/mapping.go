package main

import (
	"fmt"
	"io"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/mapping"
)

// runMapping handles `mapping check [--offline]`.
func runMapping(args []string, g *globals, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "check" {
		fmt.Fprintln(stderr, "usage: oxi2ohip mapping check --offline")
		return exitError
	}
	fs := newFlagSet("mapping check", g, stderr)
	offline := fs.Bool("offline", false, "check without the cloud catalogue")
	if err := fs.Parse(args[1:]); err != nil {
		return exitError
	}
	if !*offline {
		fmt.Fprintln(stderr, "mapping check: the online check (targets missing in the cloud) comes in phase 3b; use --offline")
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
	problems := mapping.CheckOffline(set, settings.UseDefaultMappingValue)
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
