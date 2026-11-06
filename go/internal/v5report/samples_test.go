package v5report

import (
	"os"
	"path/filepath"
	"testing"
)

// TestHotelSamples reads the hotel's sample reports when they are on this machine (Newsamples/ is
// not in git: the reports hold guest names). Only counts and totals are checked, never names.
func TestHotelSamples(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "Newsamples", "Reports")
	cases := []struct {
		kind, file string
		entries    int
		grand      int64
	}{
		{KindAR, "AR Detailed Aging V5.pdf", 28, 3605891664},
		{KindDeposit, "Deposit Ledger V5.pdf", 123, -21599359318},
		{KindGuest, "Guest Ledger V5.pdf", 77, 14013836},
	}
	for _, c := range cases {
		path := filepath.Join(dir, c.file)
		if _, err := os.Stat(path); err != nil {
			t.Logf("skipped: %s not here", c.file)
			continue
		}
		rep, err := Load(c.kind, path)
		if err != nil {
			t.Errorf("%s: %v", c.file, err)
			continue
		}
		var grand int64
		for _, tot := range rep.Totals {
			if norm(tot.Label) == "grandtotal" {
				grand = tot.Cents
			}
		}
		if grand != c.grand || (c.entries > 0 && len(rep.Entries) != c.entries) {
			t.Errorf("%s: %d entries, grand total %s", c.file, len(rep.Entries), FormatCents(grand))
		}
		t.Logf("%s: %d entries, %d totals, grand total %s", c.file, len(rep.Entries), len(rep.Totals), FormatCents(grand))
	}
}
