package config

import (
	"strings"
	"testing"
)

// TestResendUnchangedRecordsSetting (phase 47): off by default, read from the file; the CLI
// refuses it with updateChangedRecords off, while the file itself loads (the app runs with
// updates on, so its Setting tab must not refuse the save).
func TestResendUnchangedRecordsSetting(t *testing.T) {
	if s, err := LoadSettings(writeSettings(t, `{}`)); err != nil || s.ResendUnchangedRecords || s.CheckCLI() != nil {
		t.Fatalf("default: %+v %v", s.ResendUnchangedRecords, err)
	}
	s, err := LoadSettings(writeSettings(t, `{"resendUnchangedRecords": true}`))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if err := s.CheckCLI(); err == nil || !strings.Contains(err.Error(), "updateChangedRecords is off") {
		t.Errorf("CLI check: %v", err)
	}
	s, err = LoadSettings(writeSettings(t, `{"resendUnchangedRecords": true, "updateChangedRecords": true}`))
	if err != nil || !s.ResendUnchangedRecords || s.CheckCLI() != nil {
		t.Errorf("both on: %v %v", err, s.CheckCLI())
	}
}
