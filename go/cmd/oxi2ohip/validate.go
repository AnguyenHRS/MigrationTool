package main

import (
	"context"
	"fmt"
	"io"

	"oxi2ohip/internal/preflight"
)

const validateUsage = "usage: oxi2ohip validate <folder> [--offline]"

// runValidate handles `validate <folder> [--offline]`: it prints every problem of the folder
// as a JSON list and changes nothing. Exit 1 when a problem blocks posting; warnings alone
// exit 0, as with `post --dry-run`.
func runValidate(ctx context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	fset := newFlagSet("validate", g, stderr)
	offline := fset.Bool("offline", false, "skip the cloud checks (blocks, availability)")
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
	if !*offline {
		fmt.Fprintln(stderr, "validate: the cloud checks come in phase 7b; use --offline")
		return exitError
	}

	files, err := xmlFiles(folder)
	if err != nil {
		fmt.Fprintln(stderr, "validate:", err)
		return exitError
	}
	if len(files) == 0 {
		fmt.Fprintf(stderr, "validate: no .xml files in %s\n", folder)
		return exitError
	}
	in, err := loadCommonInput(g, firstResort(files), stderr)
	if err != nil {
		fmt.Fprintln(stderr, "validate:", err)
		return exitError
	}
	ropt, err := reservationOptions(in, g, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "validate:", err)
		return exitError
	}
	if ropt.HasToken == nil {
		// No token file: no card can be posted, so each one is reported (cli-contract.md).
		ropt.HasToken = func(string, string) bool { return false }
	}

	issues := preflight.Offline(files, preflight.Options{Profile: profileOptions(in), Reservation: ropt})
	if issues == nil {
		issues = []preflight.Issue{} // print [] rather than null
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
