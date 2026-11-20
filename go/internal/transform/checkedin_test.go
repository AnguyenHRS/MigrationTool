package transform

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/mapping"
)

// withoutCheckedInRow is the shared mapping with the CHECKED IN row taken out of
// GuaranteeCodesMapping, as at a hotel whose cloud has no such type.
func withoutCheckedInRow(t *testing.T) *mapping.Set {
	t.Helper()
	dir := t.TempDir()
	files, err := filepath.Glob(filepath.Join(mappingDir, "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no mapping in %s (%v)", mappingDir, err)
	}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Base(path) == mapGuarantee+".json" {
			var f map[string]any
			if err := json.Unmarshal(data, &f); err != nil {
				t.Fatal(err)
			}
			coll := f["collection"].(map[string]any)
			for cloud, v5s := range coll {
				for _, v := range v5s.([]any) {
					if s, _ := v.(string); mapping.IsExcluded(mapGuarantee, s) {
						delete(coll, cloud)
					}
				}
			}
			if data, err = json.Marshal(f); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.Base(path)), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	set, err := mapping.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// TestCheckedInGuarantee: an in-house stay with the V5 type CHECKED IN (mapping.Excluded) that
// the mapping does not resolve is sent without a guarantee and without any problem (phases 29e,
// 29f); a mapping row still wins; any other unresolved code, or CHECKED IN on a stay not in
// house, stays an error.
func TestCheckedInGuarantee(t *testing.T) {
	unmapped := withoutCheckedInRow(t)
	tests := []struct {
		name      string
		status    string
		v5        string
		noRow     bool   // mapping without the CHECKED IN row
		wantCode  string // "" = no guarantee sent
		wantError bool
	}{
		{"in-house, CHECKED IN unmapped", "INHOUSE", "CHECKED IN", true, "", false},
		{"in-house, lower case", "INHOUSE", " checked in ", true, "", false},
		{"in-house, CHECKED IN mapped", "INHOUSE", "CHECKED IN", false, "CHECKDIN", false},
		{"reserved, CHECKED IN unmapped", "RESERVED", "CHECKED IN", true, "", true},
		{"reserved, CHECKED IN mapped", "RESERVED", "CHECKED IN", false, "CHECKDIN", false},
		{"in-house, other code unmapped", "INHOUSE", "XYZ", true, "", true},
		{"in-house, own type kept", "INHOUSE", "DPPD", true, "DPPD", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			x := minimalReservation()
			x.RoomStays[0].ReservationStatusType = tt.status
			x.RoomStays[0].GuaranteeInfo.MfGuaranteeType = tt.v5
			opt := goldenReservationOptions(t)
			if tt.noRow {
				opt.Resolver.Mapping = unmapped
			}
			body, ps := Reservation(x, opt)
			var other, fail bool
			for _, p := range ps {
				if p.Field != "RoomStay/GuaranteeInfo/mfGuaranteeType" {
					continue
				}
				fail = fail || p.Severity == SeverityError
				other = other || p.Severity != SeverityError
			}
			if other || fail != tt.wantError {
				t.Fatalf("error %v (want %v), other problems %v: %+v", fail, tt.wantError, other, ps)
			}
			if tt.wantError {
				return
			}
			if body == nil {
				t.Fatalf("no body: %+v", ps)
			}
			rs := body.Reservations.Reservation[0].RoomStay
			got := ""
			if rs.Guarantee != nil {
				got = rs.Guarantee.GuaranteeCode
			}
			if got != tt.wantCode {
				t.Errorf("guarantee %q, want %q", got, tt.wantCode)
			}
			if tt.wantCode == "" {
				raw, _ := json.Marshal(rs)
				if strings.Contains(string(raw), `"guarantee"`) {
					t.Errorf("guarantee key sent: %s", raw)
				}
			}
		})
	}
}
