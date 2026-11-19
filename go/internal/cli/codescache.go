package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"sync"
)

// CodesCache lets the app reuse what one `mapping codes` read of an export found. Reading a large
// export is most of the command's time (HRSSG Active_Profiles, 20,283 files: 24 s), and the
// Mapping screen asked for the same folder up to four times around one "Map codes" click, so
// the screen looked hung. Only the codes and their counts are kept: they come from the export
// and the settings, not from the mapping files, so each use still resolves them against the
// mapping as it is now (the marks follow a mapping that was just saved).
//
// The kept read is used while the export's files (paths, sizes, times) and the settings file
// are unchanged; Forget makes the next command read the files again (the screen's explicit
// "Read the XML files"). The CLI itself never sets one: each command line reads the files.
type CodesCache struct {
	mu     sync.Mutex
	key    string
	resort string
	counts map[string]map[string]int
}

type codesCacheKey struct{}

// WithCodesCache returns a context whose `mapping codes` uses c.
func WithCodesCache(ctx context.Context, c *CodesCache) context.Context {
	return context.WithValue(ctx, codesCacheKey{}, c)
}

func codesCacheFrom(ctx context.Context) *CodesCache {
	c, _ := ctx.Value(codesCacheKey{}).(*CodesCache)
	return c
}

// Forget drops the kept read.
func (c *CodesCache) Forget() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.key, c.resort, c.counts = "", "", nil
}

func (c *CodesCache) get(key string) (resort string, counts map[string]map[string]int, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.counts == nil || c.key != key {
		return "", nil, false
	}
	return c.resort, copyCounts(c.counts), true
}

func (c *CodesCache) put(key, resort string, counts map[string]map[string]int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.key, c.resort, c.counts = key, resort, copyCounts(counts)
}

func copyCounts(m map[string]map[string]int) map[string]map[string]int {
	out := make(map[string]map[string]int, len(m))
	for f, codes := range m {
		cp := make(map[string]int, len(codes))
		for c, n := range codes {
			cp[c] = n
		}
		out[f] = cp
	}
	return out
}

// codesKey names one read: the files with their sizes and times (a stat each, far cheaper than
// a parse), and the settings and paths that steer the transform. Any error gives "" (no reuse).
func codesKey(g *globals, files, csvs []string) string {
	h := sha256.New()
	settings, err := os.ReadFile(g.settings)
	if err != nil && !os.IsNotExist(err) {
		return ""
	}
	sum := sha256.Sum256(settings)
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00%x\n", g.env, g.settings, g.catalogue, g.tokens, sum)
	for _, list := range [][]string{files, csvs} {
		for _, f := range list {
			st, err := os.Stat(f)
			if err != nil {
				return ""
			}
			fmt.Fprintf(h, "%s\x00%d\x00%d\n", f, st.Size(), st.ModTime().UnixNano())
		}
		fmt.Fprintln(h, "--")
	}
	return hex.EncodeToString(h.Sum(nil))
}
