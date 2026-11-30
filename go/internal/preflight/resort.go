package preflight

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/transform"
)

// Wrong-folder check (phase 50, user 2026-11-29). Chain hotels share one V5 database and are
// exported one at a time, then copied into their hotel folder by hand: a file can land in the
// wrong folder, and the folder (not the file) gives the OPERA Cloud hotel. Two warnings, never
// errors (a file's outcome and validate's exit code do not change): the folder holds exports of
// more than one V5 resort, and an export has another resort than the job store's first post.
// Each file counts with its own record's resort (oxi.File.Resort); unreadable files and files
// without a resort are left out (the first are reported by the offline check).

// resortGroup is one V5 resort and its files (sorted).
type resortGroup struct {
	resort string
	files  []string
}

// shownFiles is how many file names a warning lists per resort.
const shownFiles = 3

// groupResorts groups the files by resort (upper case), the largest group first, ties by
// resort. Files are read through the command's parse cache when it has one, on every core.
func groupResorts(ctx context.Context, files []string) []resortGroup {
	resorts := make([]string, len(files))
	var wg sync.WaitGroup
	next := make(chan int)
	for w := 0; w < runtime.NumCPU(); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				if f, err := oxi.ParseFileCtx(ctx, files[i]); err == nil {
					resorts[i] = strings.ToUpper(f.Resort())
				}
			}
		}()
	}
	for i := range files {
		if ctx.Err() != nil {
			break
		}
		next <- i
	}
	close(next)
	wg.Wait()

	by := map[string][]string{}
	for i, r := range resorts {
		if r != "" {
			by[r] = append(by[r], filepath.ToSlash(files[i]))
		}
	}
	out := make([]resortGroup, 0, len(by))
	for r, fs := range by {
		sort.Strings(fs)
		out = append(out, resortGroup{resort: r, files: fs})
	}
	sort.Slice(out, func(i, j int) bool {
		if len(out[i].files) != len(out[j].files) {
			return len(out[i].files) > len(out[j].files)
		}
		return out[i].resort < out[j].resort
	})
	return out
}

// MostCommonResort is the resort most of the files have ("" when none has one): what a post
// records in the job store (ties by resort, so the same folder always gives the same one).
func MostCommonResort(ctx context.Context, files []string) string {
	if g := groupResorts(ctx, files); len(g) > 0 {
		return g[0].resort
	}
	return ""
}

// ResortIssues are the wrong-folder warnings of the files; recorded is the resort of the job
// store's first post ("" when none).
func ResortIssues(ctx context.Context, files []string, recorded string) []Issue {
	groups := groupResorts(ctx, files)
	var out []Issue
	if len(groups) > 1 {
		parts := make([]string, len(groups))
		for i, g := range groups {
			parts[i] = fmt.Sprintf("%s (%s)", g.resort, countFiles(g.files, i > 0))
		}
		out = append(out, Issue{Entity: "file", Severity: transform.SeverityWarning,
			Problem: fmt.Sprintf("the folder holds exports of %d V5 resorts: %s; each hotel's export belongs in its own hotel folder", len(groups), strings.Join(parts, ", "))})
	}
	recorded = strings.ToUpper(strings.TrimSpace(recorded))
	if recorded == "" {
		return out
	}
	for _, g := range groups {
		if g.resort == recorded {
			continue
		}
		out = append(out, Issue{Entity: "file", Code: g.resort, Severity: transform.SeverityWarning,
			Problem: fmt.Sprintf("export of V5 resort %s (%s), but this job store's first post was for V5 resort %s: check that the export was copied into the right hotel folder", g.resort, countFiles(g.files, true), recorded)})
	}
	return out
}

// countFiles says "n files", with the first names when named.
func countFiles(files []string, named bool) string {
	s := fmt.Sprintf("%d files", len(files))
	if len(files) == 1 {
		s = "1 file"
	}
	if !named {
		return s
	}
	names := make([]string, 0, shownFiles)
	for _, f := range files {
		if len(names) == shownFiles {
			break
		}
		names = append(names, filepath.Base(f))
	}
	if more := len(files) - len(names); more > 0 {
		names = append(names, fmt.Sprintf("%d more", more))
	}
	return s + ": " + strings.Join(names, ", ")
}
