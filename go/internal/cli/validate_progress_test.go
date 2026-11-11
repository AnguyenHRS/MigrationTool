package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"oxi2ohip/internal/progress"
)

type progressStep struct {
	part        string
	done, total int
}

// TestValidateProgress (phase 20w): validate reports its parts through the hook in the context,
// in order, each counting up to its total; offline only the files, with a catalogue snapshot no
// lists. The hook changes nothing printed: stdout and --files are the same without it.
func TestValidateProgress(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	os.WriteFile(settings, []byte(`{"hotelTimeZone": "Asia/Bangkok"}`), 0o644)
	folder := nonRateSamples(t)
	files, _ := xmlFiles(folder, true)
	base := []string{"--settings", settings, "--store", filepath.Join(dir, "runs", "store.db"), "--mapping", "../../../mapping"}
	snapshot := []string{"--catalogue", "../../../testdata/catalogue"}

	cases := []struct {
		name    string
		online  bool
		global  []string
		want    []string
		filesTo bool
	}{
		{"offline", false, snapshot, []string{progress.Files}, false},
		{"online with a snapshot", true, snapshot, []string{progress.Files, progress.Cloud}, true},
		{"online live catalogue", true, nil, []string{progress.Lists, progress.Files, progress.Cloud}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := filepath.Join(dir, "missing.env")
			if c.online {
				env, _ = fakePreflightOHIP(t, 0)
			}
			validate := func(hook progress.Func) (string, string) {
				args := append(append([]string{"--env", env}, base...), c.global...)
				args = append(args, "validate", folder, "--subfolders")
				if !c.online {
					args = append(args, "--offline")
				}
				out := filepath.Join(t.TempDir(), "files.json")
				if c.filesTo {
					args = append(args, "--files", out)
				}
				ctx := context.Background()
				if hook != nil {
					ctx = progress.With(ctx, hook)
				}
				var stdout, stderr bytes.Buffer
				if code := run(ctx, args, &stdout, &stderr); code == exitError {
					t.Fatalf("exit %d; %s", code, stderr.String())
				}
				written, _ := os.ReadFile(out)
				return stdout.String(), string(written)
			}

			var mu sync.Mutex
			var steps []progressStep
			withOut, withFiles := validate(func(part string, done, total int) {
				mu.Lock()
				steps = append(steps, progressStep{part, done, total})
				mu.Unlock()
			})
			plainOut, plainFiles := validate(nil)
			if withOut != plainOut || withFiles != plainFiles {
				t.Error("the hook changed the output")
			}
			if c.filesTo && withFiles == "" {
				t.Error("--files not written")
			}

			var parts []string
			last := progressStep{}
			for _, s := range steps {
				if s.part != last.part {
					if last.done != last.total {
						t.Errorf("%s left at %d of %d", last.part, last.done, last.total)
					}
					parts = append(parts, s.part)
					last = progressStep{part: s.part}
				}
				if s.done != last.done+1 || s.done > s.total || (last.total != 0 && s.total != last.total) {
					t.Fatalf("%s: step %d of %d after %d of %d", s.part, s.done, s.total, last.done, last.total)
				}
				last = s
			}
			if last.done != last.total {
				t.Errorf("%s left at %d of %d", last.part, last.done, last.total)
			}
			if !slices.Equal(parts, c.want) {
				t.Errorf("parts %v, want %v", parts, c.want)
			}
			for _, s := range steps {
				if s.part == progress.Files && s.total != len(files) {
					t.Fatalf("files total %d, want %d", s.total, len(files))
				}
			}
		})
	}
}
