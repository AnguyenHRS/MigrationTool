package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCloudGetMCPRefusesProduction: through the MCP server (Claude Code or Codex on the PC)
// cloud_get never reads a production hotel (CLAUDE.md rule 10, decisions.md 2026-11-20). The
// host is checked before the credentials are read, so the refusal names production, not the
// .env; the host does not exist, so a request would have failed with a network error instead.
func TestCloudGetMCPRefusesProduction(t *testing.T) {
	dir := t.TempDir()
	env := filepath.Join(dir, ".env")
	body := "OHIP_URL=https://prod.example-hospitality.invalid\nOHIP_CLIENT_ID=cid\nOHIP_CLIENT_SECRET=s\nOHIP_APP_KEY=k\n" +
		"OHIP_ENTERPRISE_ID=ENT1\nOHIP_HOTEL_ID=PRD1\n"
	if err := os.WriteFile(env, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	g := globals{env: env, settings: filepath.Join(dir, "settings.json"), mapping: filepath.Join(dir, "mapping"),
		tokens: defaultTokens, store: filepath.Join(dir, "runs", "store.db")}
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"cloud_get","arguments":{"operation":"getBusinessDate"}}}` + "\n")
	var out, errb bytes.Buffer
	if code := runMCP(context.Background(), nil, &g, in, &out, &errb); code != exitOK {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	got := out.String()
	if !strings.Contains(got, `"isError":true`) || !strings.Contains(got, "production") || !strings.Contains(got, "Claude API") {
		t.Fatalf("production read not refused by the MCP server: %s", got)
	}
}
