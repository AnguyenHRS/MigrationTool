package transform

import (
	"strings"
	"testing"
)

// TestProfileUpdateChecksUDFs (phase 47): the read-back of a whole-record profile update checks
// every character UDF sent; one OPERA Cloud did not store fails it, one stored as sent does not.
func TestProfileUpdateChecksUDFs(t *testing.T) {
	b := &ProfileBody{ProfileDetails: &ProfileDetails{ProfileType: "Guest",
		UserDefinedFields: &UserDefinedFields{CharacterUDFs: []UDF{{Name: "udfc01", Value: " UDF01 TEST "}, {Name: "UDFC05", Value: ""}}}}}
	_, update, want, _ := ProfileUpdate(b, CloudProfile{}, "900", "HRSSG")
	if want.Fields["udf:UDFC01"] != "UDF01 TEST" || len(want.Fields) != 1 {
		t.Fatalf("expected fields %v", want.Fields)
	}
	if update.ProfileDetails.UserDefinedFields == nil {
		t.Fatalf("update sends no UDFs: %+v", update)
	}
	missing := cloudOf(t, `{"userDefinedFields":{"characterUDFs":[{"name":"UDFC10","value":"X"}]}}`)
	if diff := CheckUpdate(want, missing); len(diff) != 1 || !strings.Contains(diff[0], "udf:UDFC01 not stored as sent") {
		t.Errorf("UDF missing in the read-back: %v", diff)
	}
	stored := cloudOf(t, `{"userDefinedFields":{"characterUDFs":[{"name":"UDFC01","value":"UDF01 TEST"}]}}`)
	if diff := CheckUpdate(want, stored); len(diff) != 0 {
		t.Errorf("UDF stored as sent: %v", diff)
	}
}
