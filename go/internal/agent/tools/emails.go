package tools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"oxi2ohip/internal/emailcheck"
)

// E-mail check (phase 37g, decisions.md 2026-11-24): the assistant lists the e-mail fields of
// the export that are not valid by RFC 5321/5322 and proposes the safe repairs, one proposal
// per file, which the user accepts in the assistant panel (backup, only those bytes change).

// maxEmailRows caps the rows check_emails lists.
const maxEmailRows = 500

// emailFiles lists the .xml files a path names: one file, or the files directly in a folder.
func emailFiles(env Env, p string) ([]string, error) {
	if p == "" {
		p = env.ExportFolder
	}
	if p == "" {
		return nil, errors.New("name a file or folder (no export folder is chosen in the app)")
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(env.Root, p)
	}
	st, err := os.Stat(p)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		f, err := exportFile(env, p)
		return []string{f}, err
	}
	entries, err := os.ReadDir(p)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ".xml") {
			f, err := exportFile(env, filepath.Join(p, e.Name()))
			if err != nil {
				return nil, err
			}
			out = append(out, f)
		}
	}
	sort.Strings(out)
	return out, nil
}

// show is an address as the assistant may see it: whole with full XML access, else partly.
func show(env Env, a string) string {
	if env.XMLFullAccess {
		return a
	}
	return emailcheck.Partly(a)
}

func checkEmails(_ context.Context, env Env, in map[string]any) (string, error) {
	files, err := emailFiles(env, s(in, "path"))
	if err != nil {
		return "", err
	}
	var b strings.Builder
	rows, fixable, byHand, hints, unread := 0, 0, 0, 0, 0
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			return "", err
		}
		found, err := emailcheck.Scan(raw)
		if err != nil {
			unread++
			continue
		}
		for _, f := range found {
			switch {
			case f.Problems == nil:
				hints++
			case f.Fixed != "":
				fixable++
			default:
				byHand++
			}
			if rows++; rows > maxEmailRows {
				continue
			}
			fmt.Fprintf(&b, "%s | %s | %s", filepath.Base(file), f.Path, show(env, f.In))
			if f.Problems != nil {
				fmt.Fprintf(&b, " | %s", strings.Join(f.Problems, "; "))
			}
			if f.Fixed != "" {
				fmt.Fprintf(&b, " | fix: %s", show(env, f.Fixed))
			} else if f.Problems != nil {
				b.WriteString(" | no safe fix: check by hand")
			}
			if len(f.Others) > 0 {
				fmt.Fprintf(&b, " | %d more address(es) in the field, dropped by the fix", len(f.Others))
			}
			if f.Hint != "" {
				fmt.Fprintf(&b, " | %s (not changed: check by hand)", f.Hint)
			}
			b.WriteByte('\n')
		}
	}
	head := fmt.Sprintf("%d files checked: %d e-mails with a safe fix, %d to check by hand, %d likely typos", len(files), fixable, byHand, hints)
	if unread > 0 {
		head += fmt.Sprintf(", %d files not well-formed (not checked)", unread)
	}
	if rows > maxEmailRows {
		head += fmt.Sprintf(" (first %d rows listed)", maxEmailRows)
	}
	if !env.XMLFullAccess {
		head += "; addresses shown partly (full XML access is off)"
	}
	return head + "\nfile | field | e-mail | problem | fix\n" + b.String(), nil
}

func fixEmails(_ context.Context, env Env, in map[string]any) (string, error) {
	if !env.XMLFullAccess {
		return "", errors.New("fixing e-mails changes a personal field: the user turns on full XML access in the AI connection panel first")
	}
	files, err := emailFiles(env, s(in, "path"))
	if err != nil {
		return "", err
	}
	proposals, fixes, left := 0, 0, 0
	var refused []string
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			return "", err
		}
		found, err := emailcheck.Scan(raw)
		if err != nil {
			continue
		}
		var items []XMLItem
		for _, f := range found {
			if f.Fixed == "" {
				if f.Problems != nil {
					left++
				}
				continue
			}
			items = append(items, XMLItem{Op: "set", Path: f.Path, From: f.In, To: f.Fixed})
		}
		if len(items) == 0 {
			continue
		}
		if err := proposeItems(env, file, raw, items, fmt.Sprintf("%d e-mail address(es) repaired to RFC 5321/5322", len(items))); err != nil {
			refused = append(refused, filepath.Base(file)+": "+err.Error())
			continue
		}
		proposals++
		fixes += len(items)
	}
	out := fmt.Sprintf("proposed: %d e-mail fixes in %d files (one proposal per file); the user accepts or rejects each in the assistant panel (no file is changed until then). %d e-mails have no safe fix and are left for the user.", fixes, proposals, left)
	if len(refused) > 0 {
		out += "\nnot proposed:\n" + strings.Join(refused, "\n")
	}
	return out, nil
}
