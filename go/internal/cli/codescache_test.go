package cli

import "testing"

// TestCodesCacheKeepsSeveralReads: Step 3's top-level read and More tools' read with subfolders
// both stay kept (2026-11-24); the oldest goes past codesKept; Forget drops all.
func TestCodesCacheKeepsSeveralReads(t *testing.T) {
	var c CodesCache
	counts := func(code string) map[string]map[string]int {
		return map[string]map[string]int{"LanguageMappings": {code: 1}}
	}
	c.put("top", "R", counts("E"))
	c.put("sub", "R", counts("Q"))
	for key, want := range map[string]string{"top": "E", "sub": "Q"} {
		_, got, ok := c.get(key)
		if !ok || got["LanguageMappings"][want] != 1 {
			t.Errorf("%s: kept %v %v", key, ok, got)
		}
	}
	c.put("top", "R", counts("F")) // a new read of the same key replaces it
	if _, got, _ := c.get("top"); got["LanguageMappings"]["F"] != 1 || len(c.reads) != 2 {
		t.Errorf("replace: %v, %d reads", got, len(c.reads))
	}
	for _, k := range []string{"a", "b", "c"} {
		c.put(k, "R", counts("X"))
	}
	if _, _, ok := c.get("sub"); ok || len(c.reads) != codesKept {
		t.Errorf("oldest not dropped: %d reads", len(c.reads))
	}
	c.Forget()
	if _, _, ok := c.get("top"); ok {
		t.Error("Forget kept a read")
	}
}
