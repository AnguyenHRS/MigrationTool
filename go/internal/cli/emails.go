package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"oxi2ohip/internal/agent/tools"
	"oxi2ohip/internal/emailcheck"
)

const emailsUsage = "usage: oxi2ohip emails check <folder|file.xml> [--json]\n       oxi2ohip emails fix <folder|file.xml> [--apply]"

// runEmails handles `emails check|fix` (phase 37g, decisions.md 2026-11-24): the e-mail fields
// of an export (profiles, and profiles inside reservations and blocks) checked against RFC 5322
// and RFC 5321. check lists them; fix shows the safe repairs and, with --apply, makes them: each
// file is copied to Backup\ first and only the e-mail fields' bytes change. Addresses are shown
// partly (first character and domain), never whole. Offline: no OHIP call.
func runEmails(_ context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	if len(args) == 0 || (args[0] != "check" && args[0] != "fix") {
		fmt.Fprintln(stderr, emailsUsage)
		return exitError
	}
	sub := args[0]
	fs := newFlagSet("emails "+sub, g, stderr)
	asJSON := fs.Bool("json", false, "check: print the findings as JSON")
	apply := fs.Bool("apply", false, "fix: change the files (a backup of each first); without it only the plan is shown")
	if err := fs.Parse(args[1:]); err != nil {
		return exitError
	}
	if fs.NArg() == 0 {
		fmt.Fprintln(stderr, emailsUsage)
		return exitError
	}
	target := fs.Arg(0)
	if err := fs.Parse(fs.Args()[1:]); err != nil || fs.NArg() != 0 { // flags after the path
		fmt.Fprintln(stderr, emailsUsage)
		return exitError
	}
	files, err := emailFiles(target)
	if err != nil {
		fmt.Fprintln(stderr, "emails:", err)
		return exitError
	}
	if sub == "check" {
		return emailsCheck(files, *asJSON, stdout, stderr)
	}
	return emailsFix(files, *apply, stdout, stderr)
}

// emailFiles is one .xml file, or the .xml files directly in a folder (as the post reads it).
// The shared testdata/ and mapping/ folders are refused.
func emailFiles(p string) ([]string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return nil, err
	}
	for _, seg := range strings.Split(filepath.ToSlash(abs), "/") {
		if seg == "testdata" || seg == "mapping" {
			return nil, fmt.Errorf("%s is in a shared %s/ folder, which is never changed", p, seg)
		}
	}
	st, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		if !strings.EqualFold(filepath.Ext(abs), ".xml") {
			return nil, errors.New("only .xml export files")
		}
		return []string{abs}, nil
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ".xml") {
			out = append(out, filepath.Join(abs, e.Name()))
		}
	}
	sort.Strings(out)
	return out, nil
}

// emailRow is one finding as printed. Fields are in sorted key order (JSON output).
type emailRow struct {
	Field    string   `json:"field"`
	File     string   `json:"file"`
	Fix      string   `json:"fix,omitempty"` // partly shown
	Hint     string   `json:"hint,omitempty"`
	Others   int      `json:"others,omitempty"`
	Problems []string `json:"problems,omitempty"`
	Value    string   `json:"value"` // partly shown
}

// scanFiles reads every file; a file that is not well-formed is named on stderr and skipped.
func scanFiles(files []string, stderr io.Writer) map[string][]emailcheck.Finding {
	out := map[string][]emailcheck.Finding{}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err == nil {
			out[f], err = emailcheck.Scan(raw)
		}
		if err != nil {
			fmt.Fprintf(stderr, "emails: %s: %v (not checked)\n", filepath.Base(f), err)
		}
	}
	return out
}

func emailsCheck(files []string, asJSON bool, stdout, stderr io.Writer) int {
	found := scanFiles(files, stderr)
	rows := []emailRow{}
	fixable, byHand, hints := 0, 0, 0
	for _, f := range files {
		for _, x := range found[f] {
			r := emailRow{Field: x.Path, File: filepath.Base(f), Hint: x.Hint, Others: len(x.Others), Problems: x.Problems, Value: emailcheck.Partly(x.In)}
			if x.Fixed != "" {
				r.Fix = emailcheck.Partly(x.Fixed)
			}
			switch {
			case x.Problems == nil:
				hints++
			case x.Fixed != "":
				fixable++
			default:
				byHand++
			}
			rows = append(rows, r)
		}
	}
	if asJSON {
		b, _ := json.MarshalIndent(rows, "", "  ")
		fmt.Fprintln(stdout, string(b))
	} else {
		for _, r := range rows {
			line := fmt.Sprintf("%s | %s | %s", r.File, r.Field, r.Value)
			if r.Problems != nil {
				line += " | " + strings.Join(r.Problems, "; ")
				if r.Fix != "" {
					line += " | fix: " + r.Fix
				} else {
					line += " | no safe fix: check by hand"
				}
			}
			if r.Others > 0 {
				line += fmt.Sprintf(" | %d more address(es) in the field, dropped by the fix", r.Others)
			}
			if r.Hint != "" {
				line += " | " + r.Hint + " (check by hand)"
			}
			fmt.Fprintln(stdout, line)
		}
		fmt.Fprintf(stdout, "%d files checked: %d e-mails with a safe fix, %d to check by hand, %d likely typos\n", len(files), fixable, byHand, hints)
	}
	if len(rows) > 0 {
		return exitProblems
	}
	return exitOK
}

func emailsFix(files []string, apply bool, stdout, stderr io.Writer) int {
	found := scanFiles(files, stderr)
	fixes, changed, left := 0, 0, 0
	failed := false
	for _, f := range files {
		var items []tools.XMLItem
		for _, x := range found[f] {
			if x.Fixed == "" {
				if x.Problems != nil {
					left++
				}
				continue
			}
			items = append(items, tools.XMLItem{Op: "set", Path: x.Path, From: x.In, To: x.Fixed})
			fmt.Fprintf(stdout, "%s | %s | %s -> %s\n", filepath.Base(f), x.Path, emailcheck.Partly(x.In), emailcheck.Partly(x.Fixed))
		}
		if len(items) == 0 {
			continue
		}
		fixes += len(items)
		if !apply {
			continue
		}
		// The user runs this on their own PC: personal fields may change, cards never.
		backup, err := tools.ApplyItems(f, items, true)
		if err != nil {
			fmt.Fprintf(stderr, "emails: %s: %v\n", filepath.Base(f), err)
			failed = true
			continue
		}
		changed++
		fmt.Fprintf(stdout, "%s: %d fixed, backup %s\n", filepath.Base(f), len(items), backup)
	}
	if apply {
		fmt.Fprintf(stdout, "%d e-mails fixed in %d files; %d without a safe fix left for the user\n", fixes, changed, left)
	} else {
		fmt.Fprintf(stdout, "%d e-mails would be fixed (run again with --apply); %d without a safe fix left for the user\n", fixes, left)
	}
	if failed {
		return exitError
	}
	return exitOK
}
