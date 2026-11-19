package oxi

import (
	"context"
	"path/filepath"
	"sync"

	"oxi2ohip/internal/progress"
)

// Parsing is most of a check's time (phase 29c: 50 of 56 s on 15,729 reservation files, one
// file at a time) and each stage of a command read the same files again. WithParsed parses a
// command's files once, in parallel, and the stages read them through ParseFileCtx.
//
// The results live in the context of one command only: the app runs commands in its own
// process, and the files may change before the next one.

type parsedKey struct{}

type parsedFile struct {
	file *File
	err  error
}

// WithParsed parses files with at most workers at once (parsing is local CPU, not OHIP load)
// and returns a context whose ParseFileCtx answers from these results. Progress is reported as
// progress.Files. A cancelled context stops the parsing; the files not parsed yet are then
// parsed on demand as before.
func WithParsed(ctx context.Context, files []string, workers int) context.Context {
	if len(files) == 0 {
		return ctx
	}
	workers = max(1, min(workers, len(files)))
	res := make([]*parsedFile, len(files))
	// The count and its report go together under one lock, so the steps are reported in order.
	var mu sync.Mutex
	done := 0
	next := make(chan int)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				f, err := ParseFile(files[i])
				res[i] = &parsedFile{f, err}
				mu.Lock()
				done++
				progress.Report(ctx, progress.Files, done, len(files))
				mu.Unlock()
			}
		}()
	}
dispatch:
	for i := range files {
		select {
		case next <- i:
		case <-ctx.Done():
			break dispatch
		}
	}
	close(next)
	wg.Wait()

	m := make(map[string]*parsedFile, len(files))
	for i, f := range files {
		if res[i] != nil {
			m[cacheKey(f)] = res[i]
		}
	}
	return context.WithValue(ctx, parsedKey{}, m)
}

// Preloaded reports whether WithParsed ran for this context (its stages then do not report the
// files' progress again).
func Preloaded(ctx context.Context) bool {
	_, ok := ctx.Value(parsedKey{}).(map[string]*parsedFile)
	return ok
}

// ParseFileCtx is ParseFile, answered from WithParsed's results when it has the file. The
// parsed structs are shared by every stage of the command, so callers must not change them.
func ParseFileCtx(ctx context.Context, path string) (*File, error) {
	m, _ := ctx.Value(parsedKey{}).(map[string]*parsedFile)
	p, ok := m[cacheKey(path)]
	if !ok {
		return ParseFile(path)
	}
	if p.err != nil {
		// Parse again: the error names the path, and it must name it as this caller wrote it
		// (the reports use slashes on every OS). Unreadable files are few.
		return ParseFile(path)
	}
	return p.file, nil
}

func cacheKey(path string) string {
	return filepath.ToSlash(filepath.Clean(path))
}
