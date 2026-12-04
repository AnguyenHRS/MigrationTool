package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/transform"
)

// TestValidateCardCache (phase 56b): validate fills the card cache the context carries and
// reuses it; its output is the same with and without the cache. A dry run and a live post's
// card reading never use a cache, so they still open every file.
func TestValidateCardCache(t *testing.T) {
	dir := t.TempDir()
	in := cardSample(t, dir)
	settings := filepath.Join(dir, "settings.json")
	os.WriteFile(settings, []byte(`{"createProfileFromReservationXML": true, "hotelTimeZone": "Asia/Bangkok", "defaultLanguage": "E", "postCardNumbers": true}`), 0o644)
	base := []string{"--env", filepath.Join(dir, "missing.env"), "--settings", settings,
		"--store", filepath.Join(dir, "runs", "store.db"),
		"--mapping", "../../../mapping", "--catalogue", "../../../testdata/catalogue"}
	validate := func(ctx context.Context) (int, string) {
		var stdout, stderr bytes.Buffer
		code := run(ctx, append(base, "validate", in, "--offline"), &stdout, &stderr)
		return code, stdout.String()
	}

	wantCode, want := validate(context.Background()) // no cache: every file read
	cache := oxi.NewCardCache()
	ctx := oxi.WithCardCache(context.Background(), cache)
	for part := 1; part <= 2; part++ {
		code, got := validate(ctx)
		if code != wantCode || got != want {
			t.Errorf("part %d with the cache: exit %d, want %d\n got %s\nwant %s", part, code, wantCode, got, want)
		}
		if cache.Len() != 1 {
			t.Errorf("part %d: %d files cached, want 1", part, cache.Len())
		}
	}

	// A dry run with a cache in its context reads the files itself and leaves the cache alone.
	unused := oxi.NewCardCache()
	var stdout, stderr bytes.Buffer
	if code := run(oxi.WithCardCache(context.Background(), unused), append(base, "post", "--dry-run", in), &stdout, &stderr); code == exitError {
		t.Fatalf("dry run: exit %d\n%s", code, stderr.String())
	}
	if unused.Len() != 0 {
		t.Errorf("the dry run used the cache (%d files)", unused.Len())
	}
	// The live post's card reading too.
	var opt transform.ReservationOptions
	v, err := postCardNumbers(oxi.WithCardCache(context.Background(), unused), &opt, []string{filepath.Join(in, "29525401.xml")}, config.Settings{PostCardNumbers: true}, &stderr)
	if err != nil || !v.Has("29525401", "4444") || unused.Len() != 0 {
		t.Errorf("post cards: err %v, cache %d files", err, unused.Len())
	}
}
