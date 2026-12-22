package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip"
)

// TestOSEMControlItems: a required control off or absent is missing (fails the check), an
// option off is only "off", and unreadable settings make every control unknown.
func TestOSEMControlItems(t *testing.T) {
	req := []osemControl{
		{"Catering events", "CATERING_EVENTS", "", "Y", true},
		{"Event resources", "EVENT_RESOURCES", "", "Y", true},
		{"Business blocks", "BUSINESS_BLOCK", "", "Y", true},
		{"Multi-choice menus", "MULTI_CHOICE_MENUS", "", "Y", false},
		{"Custom resources", "CUSTOM_RESOURCES", "EVENT_RESOURCES", "Y", false},
	}
	settings := []ohip.OperaSetting{
		{Group: "Catering", Name: "CATERING_EVENTS", Value: "Y"},
		{Group: "Catering", Name: "EVENT_RESOURCES", Value: "N"},
		{Group: "Catering", Name: "MULTI_CHOICE_MENUS", Value: "N"},
		// A top-level namesake must not stand in for the nested setting.
		{Group: "Catering", Name: "CUSTOM_RESOURCES", Value: "Y"},
		{Group: "Catering", Name: "CUSTOM_RESOURCES", Parent: "EVENT_RESOURCES", Value: "N"},
		// A nested namesake must not stand in for the top-level function.
		{Group: "Blocks", Name: "BUSINESS_BLOCK", Parent: "OTHER", Value: "Y"},
	}
	got := osemControlItems(req, settings, nil)
	want := []struct{ kind, status string }{{"control", "ok"}, {"control", "missing"}, {"control", "missing"}, {"option", "off"}, {"option", "off"}}
	if len(got) != len(want) {
		t.Fatalf("%d items", len(got))
	}
	for i, w := range want {
		if got[i].Kind != w.kind || got[i].Status != w.status {
			t.Errorf("%d: %+v, want %s %s", i, got[i], w.kind, w.status)
		}
	}
	if !strings.Contains(got[2].Message, "not in the hotel") || got[1].Value != "N" {
		t.Errorf("messages: %+v %+v", got[1], got[2])
	}
	for _, it := range osemControlItems(req, nil, errors.New("HTTP 401")) {
		if it.Status != "unknown" || !strings.Contains(it.Message, "401") {
			t.Errorf("read error: %+v", it)
		}
	}
}

// TestOSEMControlNames: the names are the ones read on HRSSG-UAT; the three the study requires
// fail the check, the rest are options.
func TestOSEMControlNames(t *testing.T) {
	required := map[string]bool{}
	for _, c := range osemControls {
		if c.On != "Y" {
			t.Errorf("%s on = %q", c.Name, c.On)
		}
		if c.Required {
			required[c.Name] = true
		}
	}
	if len(required) != 3 || !required["BUSINESS_BLOCK"] || !required["CATERING_EVENTS"] || !required["EVENT_RESOURCES"] {
		t.Errorf("required controls %v", required)
	}
}

func TestOSEMUsage(t *testing.T) {
	for _, args := range [][]string{{"osem"}, {"osem", "post"}, {"osem", "show"}, {"osem", "check", "extra"}, {"osem", "controls", "--group", "("}} {
		var so, se bytes.Buffer
		if code := run(context.Background(), args, &so, &se); code != exitError || !strings.Contains(se.String(), "usage: oxi2ohip osem") {
			t.Errorf("%v: exit %d, stderr %q", args, code, se.String())
		}
	}
}
