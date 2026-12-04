package oxi

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"testing"
	"time"

	"oxi2ohip/internal/progress"
)

// TestReadCardNumbersHeld: a file held by another program is tried again; still held, it is
// named in locked, not among the unreadable files.
func TestReadCardNumbersHeld(t *testing.T) {
	open, waits := openCardFile, cardRetries
	defer func() { openCardFile, cardRetries = open, waits }()
	cardRetries = []time.Duration{0, 0}
	p := writeCardFile(t, cardXML)
	for _, c := range []struct {
		refuse int
		locked bool
	}{{2, false}, {99, true}} {
		n := 0
		openCardFile = func(path string) (io.ReadCloser, error) {
			if n++; n <= c.refuse {
				return nil, &fs.PathError{Op: "open", Path: path, Err: errors.New("used by another process")}
			}
			return os.Open(path)
		}
		v, skipped, locked, err := ReadCardNumbers(context.Background(), []string{p})
		if err != nil || len(skipped) != 0 || (len(locked) == 1) != c.locked || v.Has("100", "1111") == c.locked {
			t.Errorf("refused %d times: skipped %v locked %v err %v", c.refuse, skipped, locked, err)
		}
	}
	openCardFile = open
	if _, skipped, locked, _ := ReadCardNumbers(context.Background(), []string{p + ".gone"}); len(skipped) != 1 || len(locked) != 0 {
		t.Errorf("missing file: skipped %v locked %v", skipped, locked)
	}
}

// TestReadCardNumbersStop: a stop gives an error and no vault, never part of the cards.
func TestReadCardNumbersStop(t *testing.T) {
	p := writeCardFile(t, cardXML)
	ctx, cancel := context.WithCancel(context.Background())
	seen := 0
	ctx = progress.With(ctx, func(part string, done, total int) {
		if part != progress.Cards || total != 3 {
			t.Errorf("%s %d of %d", part, done, total)
		}
		seen = done
		cancel()
	})
	v, _, _, err := ReadCardNumbers(ctx, []string{p, p, p})
	if v != nil || !errors.Is(err, context.Canceled) || seen != 1 {
		t.Errorf("vault %v, err %v, seen %d", v != nil, err, seen)
	}
}
