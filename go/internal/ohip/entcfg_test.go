package ohip

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip/gen/entcfg"
)

// TestParseChildBuckets reads the HRSSG response of the phase 26a probe, then table cases.
func TestParseChildBuckets(t *testing.T) {
	raw, err := os.ReadFile("testdata/getOperaSettings-childBuckets.json")
	if err != nil {
		t.Fatal(err)
	}
	var body entcfg.OperaSettingsDetails
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	got, err := ChildBuckets(operaSettings(body))
	if want := [][]int{{0, 6}, {7, 12}, {13, 18}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("fixture: %v %v, want %v", got, err, want)
	}

	fn := func(v string) OperaSetting { return OperaSetting{Name: "CHILD_RATES", Value: v, Type: "Function"} }
	set := func(name, v string) OperaSetting { return OperaSetting{Name: name, Value: v, Parent: "CHILD_RATES"} }
	tests := []struct {
		name     string
		settings []OperaSetting
		want     [][]int
		err      string
	}{
		{"off", []OperaSetting{fn("N"), set("MIN_CHILD_AGE_BUCKET1", "0"), set("MAX_CHILD_AGE_BUCKET1", "5")}, [][]int{}, ""},
		{"two buckets", []OperaSetting{fn("Y"), set("MIN_CHILD_AGE_BUCKET1", "0"), set("MAX_CHILD_AGE_BUCKET1", "5"), set("MIN_CHILD_AGE_BUCKET2", "6"), set("MAX_CHILD_AGE_BUCKET2", "11"), set("MIN_CHILD_AGE_BUCKET3", ""), set("MAX_CHILD_AGE_BUCKET3", "")}, [][]int{{0, 5}, {6, 11}}, ""},
		{"gap between ranges kept", []OperaSetting{fn("Y"), set("MIN_CHILD_AGE_BUCKET1", "0"), set("MAX_CHILD_AGE_BUCKET1", "2"), set("MIN_CHILD_AGE_BUCKET2", "6"), set("MAX_CHILD_AGE_BUCKET2", "11")}, [][]int{{0, 2}, {6, 11}}, ""},
		{"function missing", []OperaSetting{set("MIN_CHILD_AGE_BUCKET1", "0")}, nil, "not found"},
		{"a top-level namesake is not nested", []OperaSetting{{Name: "MIN_CHILD_AGE_BUCKET1", Value: "0"}, fn("Y"), set("MIN_CHILD_AGE_BUCKET1", "1"), set("MAX_CHILD_AGE_BUCKET1", "4")}, [][]int{{1, 4}}, ""},
		{"bad function value", []OperaSetting{fn("")}, nil, "want Y or N"},
		{"on without ranges", []OperaSetting{fn("Y")}, nil, "no bucket has ages"},
		{"half a range", []OperaSetting{fn("Y"), set("MIN_CHILD_AGE_BUCKET1", "0")}, nil, "both are needed"},
		{"not a number", []OperaSetting{fn("Y"), set("MIN_CHILD_AGE_BUCKET1", "0"), set("MAX_CHILD_AGE_BUCKET1", "five")}, nil, "not whole numbers"},
		{"min above max", []OperaSetting{fn("Y"), set("MIN_CHILD_AGE_BUCKET1", "9"), set("MAX_CHILD_AGE_BUCKET1", "5")}, nil, "min <= max"},
		{"overlap", []OperaSetting{fn("Y"), set("MIN_CHILD_AGE_BUCKET1", "0"), set("MAX_CHILD_AGE_BUCKET1", "6"), set("MIN_CHILD_AGE_BUCKET2", "6"), set("MAX_CHILD_AGE_BUCKET2", "12")}, nil, "overlaps"},
		{"hole", []OperaSetting{fn("Y"), set("MIN_CHILD_AGE_BUCKET1", "0"), set("MAX_CHILD_AGE_BUCKET1", "6"), set("MIN_CHILD_AGE_BUCKET3", "13"), set("MAX_CHILD_AGE_BUCKET3", "17")}, nil, "bucket 2 has no ages but bucket 3 has"},
	}
	for _, tt := range tests {
		got, err := ChildBuckets(tt.settings)
		if tt.err != "" {
			if err == nil || !strings.Contains(err.Error(), tt.err) {
				t.Errorf("%s: %v %v, want error %q", tt.name, got, err, tt.err)
			}
			continue
		}
		if err != nil || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: %v %v, want %v", tt.name, got, err, tt.want)
		}
	}
}
