package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestToolEnvWithoutTokenFile: the assistant's tools read an export when there is no token file
// (UAT has none). The default tokens.csv used to be passed on as an explicit --tokens path, so
// export_codes and validate failed with "open ...\tokens.csv" and the AI could suggest no mapping.
func TestToolEnvWithoutTokenFile(t *testing.T) {
	root := t.TempDir()
	export := filepath.Join(root, "export")
	os.MkdirAll(export, 0o755)
	os.WriteFile(filepath.Join(export, "1.xml"), mustReadSample(t), 0o644)
	g := globals{env: ".env", settings: "settings.json", mapping: "../../../mapping", tokens: defaultTokens, store: "runs/store.db"}
	g.mapping, _ = filepath.Abs(g.mapping)
	env := toolEnv(root, g)
	out, stderr, code := env.Run(context.Background(), []string{"mapping", "codes", export})
	if code == 2 || strings.Contains(stderr, "tokens.csv: The system cannot find") || strings.Contains(stderr, "no such file") || len(out) == 0 {
		t.Fatalf("mapping codes without a token file: exit %d, stderr %s", code, stderr)
	}

	// A token file named explicitly must still exist.
	g.tokens = filepath.Join(root, "mine.csv")
	_, stderr, code = toolEnv(root, g).Run(context.Background(), []string{"mapping", "codes", export})
	if code != 2 || !strings.Contains(stderr, "mine.csv") {
		t.Errorf("a missing --tokens file must fail: exit %d, stderr %s", code, stderr)
	}
}

// mustReadSample is one masked reservation sample of testdata/.
func mustReadSample(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "samples", "reservation", "29525401.xml"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}
