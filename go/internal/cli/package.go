package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
)

const packageUsage = "usage: oxi2ohip package show <package code>... | package show-group <package group code>..."

// packageShowItem is one line of `package show`. Fields are in sorted key order.
type packageShowItem struct {
	Code    string          `json:"code"`
	Found   bool            `json:"found"`
	Package json.RawMessage `json:"package,omitempty"`
}

// runPackage handles `package show <code>...` (phase 15c): it reads packages with their header,
// posting rules and schedules from OPERA Cloud with the read-only transport, to read back what a
// post stored. Exit 1 when a code is not found.
func runPackage(ctx context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "show-group" {
		return runPackageGroupShow(ctx, args[1:], g, stdout, stderr)
	}
	if len(args) == 0 || args[0] != "show" {
		fmt.Fprintln(stderr, packageUsage)
		return exitError
	}
	fs := newFlagSet("package show", g, stderr)
	if err := fs.Parse(args[1:]); err != nil {
		return exitError
	}
	if fs.NArg() == 0 {
		fmt.Fprintln(stderr, packageUsage)
		return exitError
	}
	client, err := connectReadOnly(g, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "package:", err)
		return exitError
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	out := []packageShowItem{}
	missing := false
	for _, code := range fs.Args() {
		code = strings.TrimSpace(code)
		p, err := client.ReadPackage(ctx, code)
		if err != nil {
			fmt.Fprintln(stderr, "package:", err)
			return exitError
		}
		missing = missing || p == nil
		out = append(out, packageShowItem{Code: code, Found: p != nil, Package: p})
	}
	if err := writeJSON(stdout, out); err != nil {
		fmt.Fprintln(stderr, "package:", err)
		return exitError
	}
	if missing {
		return exitProblems
	}
	return exitOK
}

// packageGroupShowItem is one line of `package show-group`. Fields are in sorted key order.
type packageGroupShowItem struct {
	Code    string   `json:"code"`
	Found   bool     `json:"found"`
	Members []string `json:"members"`
}

// runPackageGroupShow handles `package show-group <code>...` (phase 39): it reads package groups
// and their member package codes (getPackageGroups) with the read-only transport, to read back a
// post. Exit 1 when a code is not found.
func runPackageGroupShow(ctx context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	fs := newFlagSet("package show-group", g, stderr)
	if err := fs.Parse(args); err != nil {
		return exitError
	}
	if fs.NArg() == 0 {
		fmt.Fprintln(stderr, packageUsage)
		return exitError
	}
	client, err := connectReadOnly(g, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "package:", err)
		return exitError
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	out := []packageGroupShowItem{}
	missing := false
	for _, code := range fs.Args() {
		code = strings.TrimSpace(code)
		members, found, err := client.GetPackageGroup(ctx, code)
		if err != nil {
			fmt.Fprintln(stderr, "package:", err)
			return exitError
		}
		if members == nil {
			members = []string{}
		}
		missing = missing || !found
		out = append(out, packageGroupShowItem{Code: code, Found: found, Members: members})
	}
	if err := writeJSON(stdout, out); err != nil {
		fmt.Fprintln(stderr, "package:", err)
		return exitError
	}
	if missing {
		return exitProblems
	}
	return exitOK
}
