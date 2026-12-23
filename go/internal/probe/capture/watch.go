package capture

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// settle is how long a file must be left unchanged before it is read, so a file OXI is still
// writing is not read half-way.
const settle = 2 * time.Second

// Counts of one folder scan.
type Counts struct {
	Read, Repeats, ParseErrors, Skipped, Failed int
}

// ScanFolder reads every .xml file under dir not read before (same path, size and time) into
// probe.db. The folder is only read: nothing is moved, renamed or deleted there. skip is a
// folder to leave out (the bridge folder, if it sits inside dir).
func (in *Ingester) ScanFolder(ctx context.Context, dir, skip string, logf Logf) (Counts, error) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	var c Counts
	skipAbs, _ := filepath.Abs(skip)
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() {
			if skip != "" {
				if abs, _ := filepath.Abs(path); abs == skipAbs {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !strings.EqualFold(filepath.Ext(path), ".xml") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if time.Since(info.ModTime()) < settle {
			c.Skipped++
			return nil
		}
		seen, err := in.DB.Watched(ctx, path, info.Size(), info.ModTime())
		if err != nil || seen {
			return err
		}
		body, err := os.ReadFile(path)
		if err != nil {
			logf("folder: %s: %v", path, err)
			c.Failed++
			return nil
		}
		res, err := in.Ingest(ctx, Input{Body: body, Source: "folder", SourceRef: path})
		if err != nil {
			logf("folder: %s not stored: %v", path, err)
			c.Failed++
			return nil
		}
		switch {
		case res.Dup:
			c.Repeats++
		case res.ParseErr != "":
			c.ParseErrors++
		}
		c.Read++
		logLine(logf, "folder", res)
		return in.DB.MarkWatched(ctx, path, info.Size(), info.ModTime(), res.ID)
	})
	return c, err
}

// Watch scans dir every interval until ctx ends.
func (in *Ingester) Watch(ctx context.Context, dir, skip string, every time.Duration, logf Logf) error {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if _, err := in.ScanFolder(ctx, dir, skip, logf); err != nil && ctx.Err() == nil {
			logf("folder: scan of %s: %v", dir, err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}
