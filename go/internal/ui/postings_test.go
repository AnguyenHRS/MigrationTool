package ui

import (
	"strings"
	"testing"
	"time"
)

// TestSetPostCardNumbers: switching card numbers on needs the day code (year + month×3 +
// day×2 of the system date); a wrong code changes nothing; switching off needs no code.
func TestSetPostCardNumbers(t *testing.T) {
	a, _, root := testApp(t)
	defer func(f func() time.Time) { today = f }(today)
	today = func() time.Time { return time.Date(2026, 10, 31, 9, 0, 0, 0, time.Local) } // 2026+30+62

	for _, code := range []string{"", "2117", "2026-10-31"} {
		if _, err := a.SetPostCardNumbers(true, code); err == nil || strings.Contains(err.Error(), "2118") {
			t.Errorf("code %q: %v", code, err)
		}
	}
	if p, _ := a.PostingSettings(); p.PostCardNumbers || strings.Contains(readFile(t, root), "postCardNumbers") {
		t.Fatal("a wrong code switched card numbers on")
	}
	p, err := a.SetPostCardNumbers(true, " 2118 ")
	if err != nil || !p.PostCardNumbers || !strings.Contains(readFile(t, root), `"postCardNumbers": true`) {
		t.Fatalf("right code: %+v %v", p, err)
	}
	// Saving the other fields keeps the switch as it is, and stores the default payment method.
	p, err = a.SetPostingSettings(PostingSettings{DefaultPaymentMethod: " ca ", PostCardNumbers: false})
	if err != nil || !p.PostCardNumbers || p.DefaultPaymentMethod != "CA" || !strings.Contains(readFile(t, root), `"defaultPaymentMethod": "CA"`) {
		t.Errorf("save kept %+v %v", p, err)
	}
	if p, err := a.SetPostCardNumbers(false, ""); err != nil || p.PostCardNumbers || strings.Contains(readFile(t, root), "postCardNumbers") {
		t.Errorf("off: %+v %v", p, err)
	}
}

func TestDayCode(t *testing.T) {
	for d, want := range map[string]int{"2026-10-31": 2118, "2026-01-01": 2031, "2027-12-25": 2113} {
		tm, _ := time.Parse(time.DateOnly, d)
		if got := dayCode(tm); got != want {
			t.Errorf("%s: %d, want %d", d, got, want)
		}
	}
}
