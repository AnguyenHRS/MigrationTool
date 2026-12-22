package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"time"

	"oxi2ohip/internal/ohip"
)

const osemUsage = "usage: oxi2ohip osem check | osem controls [--group <regexp>] | osem show --event <eventId>"

// runOSEM handles the S&C / OSEM commands of phase 60a (docs/osem-migration-study.md). All of
// them are read-only (GETs through ohip.ReadOnly), so they are allowed on any hotel (rule 10).
func runOSEM(ctx context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, osemUsage)
		return exitError
	}
	switch args[0] {
	case "check":
		return runOSEMCheck(ctx, args[1:], g, stdout, stderr)
	case "controls":
		return runOSEMControls(ctx, args[1:], g, stdout, stderr)
	case "show":
		return runOSEMShow(ctx, args[1:], g, stdout, stderr)
	}
	fmt.Fprintln(stderr, osemUsage)
	return exitError
}

// osemGroups is the default filter of `osem controls`: the OPERA Controls groups S&C depends on.
var osemGroups = `(?i)block|catering|event|function`

// runOSEMControls lists the OPERA Controls whose group matches --group, as OPERA returns them.
// It exists to learn the controls' real names and values on a hotel before code depends on them.
func runOSEMControls(ctx context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	fs := newFlagSet("osem controls", g, stderr)
	group := fs.String("group", osemGroups, "regular expression on the OPERA Controls group name")
	if err := fs.Parse(args); err != nil {
		return exitError
	}
	re, err := regexp.Compile(*group)
	if fs.NArg() != 0 || err != nil {
		fmt.Fprintln(stderr, osemUsage)
		return exitError
	}
	client, err := connectReadOnly(g, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "osem controls:", err)
		return exitError
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	all, err := client.GetOperaSettings(ctx, "")
	if err != nil {
		fmt.Fprintln(stderr, "osem controls:", err)
		return exitError
	}
	out := []ohip.OperaSetting{}
	for _, s := range all {
		if re.MatchString(s.Group) {
			out = append(out, s)
		}
	}
	if err := writeJSON(stdout, out); err != nil {
		fmt.Fprintln(stderr, "osem controls:", err)
		return exitError
	}
	return exitOK
}

// runOSEMShow prints one event and its resources as OPERA returns them (getEvent with every
// fetch instruction, getEventsResources): the golden files of phase 60b are saved from it.
func runOSEMShow(ctx context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	fs := newFlagSet("osem show", g, stderr)
	event := fs.String("event", "", "OPERA Cloud event ID")
	if err := fs.Parse(args); err != nil {
		return exitError
	}
	if fs.NArg() != 0 || *event == "" {
		fmt.Fprintln(stderr, osemUsage)
		return exitError
	}
	client, err := connectReadOnly(g, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "osem show:", err)
		return exitError
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	ev, err := client.GetEventRaw(ctx, *event)
	if err != nil {
		fmt.Fprintln(stderr, "osem show:", err)
		return exitError
	}
	res, err := client.GetEventResourcesRaw(ctx, *event)
	if err != nil {
		fmt.Fprintln(stderr, "osem show:", err)
		return exitError
	}
	out := map[string]json.RawMessage{"event": ev, "resources": res}
	if err := writeJSON(stdout, out); err != nil {
		fmt.Fprintln(stderr, "osem show:", err)
		return exitError
	}
	return exitOK
}

// osemControl is one OPERA Controls setting `osem check` reports: its name and parent (the
// function it is nested under, "" for a top-level one) as getOperaSettings returns them, and the
// value that means "on". Only a Required one off fails the check; the others say what the hotel
// has switched on (study §3.5, §4). What each option means in OPERA is not assumed here.
type osemControl struct {
	Label, Name, Parent, On string
	Required                bool
}

// osemControls: names, parents and values read on HRSSG-UAT with `osem controls` (phase 60a,
// 2026-12-12), all Y/N. Functions, except CATERING_ONLY (a Blocks parameter) and
// CUSTOM_RESOURCES (a parameter of EVENT_RESOURCES).
var osemControls = []osemControl{
	{"Business blocks", "BUSINESS_BLOCK", "", "Y", true},
	{"Catering events", "CATERING_EVENTS", "", "Y", true},
	{"Event resources", "EVENT_RESOURCES", "", "Y", true},
	{"Event packages", "EVENT_PACKAGES", "", "Y", false},
	{"Catering only", "CATERING_ONLY", "", "Y", false},
	{"Sub events", "SUB_EVENTS_ACTIVE", "", "Y", false},
	{"Alternate space", "ALTERNATE_SPACE", "", "Y", false},
	{"Event posting", "EVENT_POSTING", "", "Y", false},
	{"Custom resources", "CUSTOM_RESOURCES", "EVENT_RESOURCES", "Y", false},
	{"Multi-choice menus", "MULTI_CHOICE_MENUS", "", "Y", false},
	{"Item templates", "ITEM_TEMPLATES", "", "Y", false},
}

// osemCheckItem is one line of `osem check`.
type osemCheckItem struct {
	Kind    string `json:"kind"` // control, option (a control that is not required) or list
	Name    string `json:"name"`
	Status  string `json:"status"` // ok, missing, off (option), unknown
	Value   string `json:"value,omitempty"`
	Count   *int   `json:"count,omitempty"`
	More    bool   `json:"more,omitempty"`
	Message string `json:"message,omitempty"`
}

// runOSEMCheck reports whether the hotel is ready for S&C: each OPERA Control on or off, and
// each OSEM configuration list with its count. Exit 1 when a required control is off, not found
// or not readable; an empty or unreadable list is reported and is not a failure (config may be loaded
// later, or mapped instead).
func runOSEMCheck(ctx context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	fs := newFlagSet("osem check", g, stderr)
	if err := fs.Parse(args); err != nil {
		return exitError
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, osemUsage)
		return exitError
	}
	client, err := connectReadOnly(g, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "osem check:", err)
		return exitError
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	settings, setErr := client.GetOperaSettings(ctx, "")
	out := osemControlItems(osemControls, settings, setErr)
	for _, l := range client.OSEMListCounts(ctx) {
		it := osemCheckItem{Kind: "list", Name: l.Name}
		switch {
		case l.Error != "":
			it.Status, it.Message = "unknown", l.Error
		default:
			n := l.Count
			it.Status, it.Count, it.More = "ok", &n, l.More
			if n == 0 {
				it.Message = "OPERA Cloud returned none"
			}
		}
		out = append(out, it)
	}
	if err := writeJSON(stdout, out); err != nil {
		fmt.Fprintln(stderr, "osem check:", err)
		return exitError
	}
	for _, it := range out {
		if it.Kind == "control" && it.Status != "ok" {
			return exitProblems
		}
	}
	return exitOK
}

// osemControlItems matches the controls against the hotel's settings by name and parent, so a
// nested setting is never taken for a top-level namesake. A setting that is absent is "missing";
// settings that could not be read make every control "unknown".
func osemControlItems(req []osemControl, settings []ohip.OperaSetting, readErr error) []osemCheckItem {
	byName := map[[2]string]string{}
	for _, s := range settings {
		byName[[2]string{s.Name, s.Parent}] = s.Value
	}
	out := []osemCheckItem{}
	for _, c := range req {
		it := osemCheckItem{Kind: "control", Name: c.Label + " (" + c.Name + ")"}
		if !c.Required {
			it.Kind = "option"
		}
		v, ok := byName[[2]string{c.Name, c.Parent}]
		switch {
		case readErr != nil:
			it.Status, it.Message = "unknown", readErr.Error()
		case !ok:
			it.Status, it.Message = "missing", "not in the hotel's OPERA Controls"
		case v != c.On && c.Required:
			it.Status, it.Value, it.Message = "missing", v, "switch it on in OPERA Controls"
		case v != c.On:
			it.Status, it.Value = "off", v
		default:
			it.Status, it.Value = "ok", v
		}
		out = append(out, it)
	}
	return out
}
