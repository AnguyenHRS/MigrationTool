package ui

import "testing"

// TestCloudReadsStatus: the AI panel's badge (phase 10d) follows the host and the connection;
// a production host is read only through the Claude API.
func TestCloudReadsStatus(t *testing.T) {
	cases := []struct{ host, provider, want string }{
		{"", ProviderClaudeAPI, ""},
		{"api.oc-test.com", ProviderClaudeAPI, "uat"},
		{"api.oc-test.com", "claude-code", "uat"},
		{"prod.example-hospitality.com", ProviderClaudeAPI, "production"},
		{"prod.example-hospitality.com", "claude-code", "production-off"},
		{"api.oc-test.com.evil.io", ProviderClaudeAPI, "production"},
	}
	for _, c := range cases {
		if got := cloudReads(c.host, c.provider); got != c.want {
			t.Errorf("cloudReads(%q, %q) = %q, want %q", c.host, c.provider, got, c.want)
		}
	}
}
