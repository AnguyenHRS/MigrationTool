package transform

import (
	"slices"
	"testing"

	"oxi2ohip/internal/oxi"
)

// TestShareCodeList: mfshareCode names one other leg, or every other leg of a share of three
// or more as a comma-separated list (phase 18j; hotel SB export). A share number without a
// dot (the main leg's share action message) stays one partner, as before.
func TestShareCodeList(t *testing.T) {
	tests := []struct {
		code     string
		ok       bool
		partner  string
		leg      string
		partners []string
	}{
		{"", false, "", "", nil},
		{" , ", false, "", "", nil},
		{"953905.1", true, "953905", "1", []string{"953905"}},
		{"1250078", true, "1250078", "", []string{"1250078"}},
		{"958655.1,958659.1,958656.1", true, "958655", "1", []string{"958655", "958659", "958656"}},
		{" 958655.1 , 958659.1,958655.1,", true, "958655", "1", []string{"958655", "958659"}},
	}
	for _, tc := range tests {
		x := &oxi.Reservation{RoomStays: []oxi.RoomStay{{ShareCode: tc.code, RoomID: " 203 "}}}
		sh, ok := Share(x)
		if ok != tc.ok || sh.Partner != tc.partner || sh.Leg != tc.leg || !slices.Equal(sh.Partners, tc.partners) {
			t.Errorf("%q: ok %v %+v", tc.code, ok, sh)
		}
		if ok && sh.Room != "203" {
			t.Errorf("%q: room %q", tc.code, sh.Room)
		}
	}
}

// TestIsShareRate: SHARE and SHARE with a currency behind it are share rates (phase 18j).
func TestIsShareRate(t *testing.T) {
	for code, want := range map[string]bool{"SHARE": true, "share": true, " SHAREUSD ": true, "SHAREIDR": true, "COMP": false, "HOUSE": false, "": false, "NOSHARE": false} {
		if got := IsShareRate(code); got != want {
			t.Errorf("%q: %v", code, got)
		}
	}
	x := &oxi.Reservation{RoomStays: []oxi.RoomStay{{ShareCode: "1.1", RatePlans: []oxi.RatePlan{{RatePlanCode: "SHAREUSD",
		Rates: []oxi.Rate{{Amount: &oxi.Amount{ValueNum: "0"}}}}}}}}
	if sh, ok := Share(x); !ok || !sh.ShareRate || sh.Rated {
		t.Errorf("SHAREUSD leg %+v", sh)
	}
}
