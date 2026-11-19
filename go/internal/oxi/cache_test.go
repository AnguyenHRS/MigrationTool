package oxi

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestWithParsed: the preloaded results equal a plain parse for any worker count and are found
// whatever the path's slashes; a file that does not parse gives the same error, naming the path
// as the caller wrote it; without a preload ParseFileCtx is ParseFile.
func TestWithParsed(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(samplesDir, "*", "*.xml"))
	if err != nil || len(files) < 3 {
		t.Fatalf("samples: %d files, %v", len(files), err)
	}
	bad := filepath.Join(t.TempDir(), "bad.xml")
	if err := os.WriteFile(bad, []byte("<notOXI/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	files = append(files, bad)

	for _, workers := range []int{0, 1, 4, 64} {
		ctx := WithParsed(context.Background(), files, workers)
		if !Preloaded(ctx) {
			t.Fatal("Preloaded must be true after WithParsed")
		}
		for _, f := range files[:len(files)-1] {
			want, werr := ParseFile(f)
			got, gerr := ParseFileCtx(ctx, filepath.ToSlash(f))
			if werr != nil || gerr != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("workers %d, %s: preloaded result differs (%v, %v)", workers, f, werr, gerr)
			}
		}
		slashed := filepath.ToSlash(bad)
		_, gerr := ParseFileCtx(ctx, slashed)
		_, werr := ParseFile(slashed)
		if gerr == nil || gerr.Error() != werr.Error() || !strings.Contains(gerr.Error(), slashed) {
			t.Errorf("workers %d: error %v, want %v", workers, gerr, werr)
		}
	}

	if Preloaded(context.Background()) {
		t.Error("no preload: Preloaded must be false")
	}
	if _, err := ParseFileCtx(context.Background(), files[0]); err != nil {
		t.Errorf("without a preload: %v", err)
	}
}

// TestWithParsedCancelled: a cancelled context stops the preload; files not parsed are then
// parsed on demand, so nothing is lost.
func TestWithParsedCancelled(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join(samplesDir, "*", "*.xml"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ctx = WithParsed(ctx, files, 4)
	for _, f := range files {
		if _, err := ParseFileCtx(ctx, f); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
}
