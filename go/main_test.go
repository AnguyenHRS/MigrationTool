package main

import "testing"

// TestFlagValue: serveMCP finds --out in every form the app or a user writes it.
func TestFlagValue(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"mcp", "--out", `C:\runs\ai\1`}, `C:\runs\ai\1`},
		{[]string{"mcp", "-out=x"}, "x"},
		{[]string{"mcp", "--xml-access", "--out=y", "--env", "e"}, "y"},
		{[]string{"mcp", "--out"}, ""},
		{[]string{"mcp", "out", "z"}, ""},
		{[]string{"mcp", "--outdir", "z"}, ""},
	} {
		if got := flagValue(c.args, "out"); got != c.want {
			t.Errorf("flagValue(%v) = %q, want %q", c.args, got, c.want)
		}
	}
}
