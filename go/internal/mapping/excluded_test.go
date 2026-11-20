package mapping

import "testing"

func TestIsExcluded(t *testing.T) {
	tests := []struct {
		file, code string
		want       bool
	}{
		{"GuaranteeCodesMapping", "CHECKED IN", true},
		{"GuaranteeCodesMapping.json", " checked in ", true},
		{"GuaranteeCodesMapping", "CHECKEDIN", false},
		{"GuaranteeCodesMapping", "DPPD", false},
		{"MarketCodesMapping", "CHECKED IN", false},
		{"GuaranteeCodesMapping", "", false},
	}
	for _, tt := range tests {
		if got := IsExcluded(tt.file, tt.code); got != tt.want {
			t.Errorf("IsExcluded(%q, %q) = %v, want %v", tt.file, tt.code, got, tt.want)
		}
	}
}
