package oxi

import (
	"context"
	"fmt"
	"io"
	"os"
	"sync"
	"time"
)

// CardCache keeps each file's card values between the two parts of one Check in the app
// (phase 56b), so the online part does not read every file again. It lives in memory only
// (hard rule 2: never disk, log or SQLite) and prints, formats and marshals as [redacted].
// Only validate uses it: Review and Post always read every file themselves.
type CardCache struct {
	mu    sync.Mutex
	files map[string]cachedCards
}

// cachedCards are one file's cards and the size and time the file had when it was read.
type cachedCards struct {
	size  int64
	mtime time.Time
	cards fileCards
}

// NewCardCache gives an empty cache.
func NewCardCache() *CardCache { return &CardCache{files: map[string]cachedCards{}} }

func (*CardCache) String() string               { return vaultRedacted }
func (*CardCache) GoString() string             { return vaultRedacted }
func (*CardCache) MarshalJSON() ([]byte, error) { return []byte(`"` + vaultRedacted + `"`), nil }
func (*CardCache) MarshalText() ([]byte, error) { return []byte(vaultRedacted), nil }
func (*CardCache) Format(f fmt.State, _ rune)   { io.WriteString(f, vaultRedacted) }

// Len is the number of files cached.
func (c *CardCache) Len() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.files)
}

// statCardFile gives a file's size and time (replaced in tests).
var statCardFile = func(path string) (int64, time.Time, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return 0, time.Time{}, err
	}
	return fi.Size(), fi.ModTime(), nil
}

// read gives the cards of one file: from the cache when the file still has the size and time
// it had when it was cached, else read from disk (and cached when it could be read). The size
// and time are taken before the read, so a file changed while it is read is read again next time.
// A nil cache always reads the file.
func (c *CardCache) read(ctx context.Context, path string) (fileCards, error) {
	if c == nil {
		return readCards(ctx, path)
	}
	size, mtime, statErr := statCardFile(path)
	if statErr == nil {
		c.mu.Lock()
		got, ok := c.files[path]
		c.mu.Unlock()
		if ok && got.size == size && got.mtime.Equal(mtime) {
			return got.cards, nil
		}
	}
	fc, err := readCards(ctx, path)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil && statErr == nil {
		c.files[path] = cachedCards{size: size, mtime: mtime, cards: fc}
	} else {
		delete(c.files, path) // held, unreadable or gone: read again next time
	}
	return fc, err
}

// readCards reads and parses one file's cards.
func readCards(ctx context.Context, path string) (fileCards, error) {
	data, err := readCardFile(ctx, path)
	if err != nil {
		return fileCards{}, err
	}
	return parseCards(data)
}

type cardCacheKey struct{}

// WithCardCache returns a context that carries the cache for validate (see CardCache).
func WithCardCache(ctx context.Context, c *CardCache) context.Context {
	return context.WithValue(ctx, cardCacheKey{}, c)
}

// CardCacheFrom gives the cache the context carries, or nil.
func CardCacheFrom(ctx context.Context) *CardCache {
	c, _ := ctx.Value(cardCacheKey{}).(*CardCache)
	return c
}
