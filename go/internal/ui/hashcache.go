package ui

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"sync"
	"time"
)

// hashCache keeps the SHA-256 of the files the Post gate fingerprints, by path, size and
// modification time (phase 32a): Step 5 reads the gate several times around each post, and a
// folder of thousands of XML files was read in full each time. A file whose size or time
// changed is read again. The zero value is ready to use.
type hashCache struct {
	mu    sync.Mutex
	files map[string]cachedHash
}

type cachedHash struct {
	size int64
	mod  time.Time
	sum  string
}

// readForHash reads a file to hash it; a test counts the reads.
var readForHash = os.ReadFile

// sum returns the hex SHA-256 of the file at path; a missing file hashes as empty (as before
// the cache: a token file that does not exist is part of the fingerprint too).
func (c *hashCache) sum(path string) (string, error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		c.forget(path)
		empty := sha256.Sum256(nil)
		return hex.EncodeToString(empty[:]), nil
	}
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	h, ok := c.files[path]
	c.mu.Unlock()
	if ok && h.size == info.Size() && h.mod.Equal(info.ModTime()) {
		return h.sum, nil
	}
	b, err := readForHash(path)
	if err != nil {
		return "", err
	}
	s := sha256.Sum256(b)
	h = cachedHash{size: info.Size(), mod: info.ModTime(), sum: hex.EncodeToString(s[:])}
	c.mu.Lock()
	if c.files == nil {
		c.files = map[string]cachedHash{}
	}
	c.files[path] = h
	c.mu.Unlock()
	return h.sum, nil
}

func (c *hashCache) forget(path string) {
	c.mu.Lock()
	delete(c.files, path)
	c.mu.Unlock()
}
