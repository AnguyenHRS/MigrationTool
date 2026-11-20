package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip/opsdoc"
)

func readFixture(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "mini.json"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func op(id, row string) opsdoc.Op { return opsdoc.Op{Spec: "mini", ID: id, Row: row, Line: 1} }

func TestConvertKeepsOnlyListedOperations(t *testing.T) {
	out, err := convert(readFixture(t), []opsdoc.Op{
		op("getThings", "| mini | GET | /tst/v1/hotels/{hotelId}/things | getThings |"),
		op("getGroups", "| mini | GET /tst/v1/includeInactive/N/groups | getGroups |"),
	})
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		OpenAPI    string                               `json:"openapi"`
		Servers    []any                                `json:"servers"`
		Paths      map[string]map[string]map[string]any `json:"paths"`
		Components struct {
			Schemas    map[string]any `json:"schemas"`
			Parameters map[string]any `json:"parameters"`
		} `json:"components"`
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(doc.OpenAPI, "3.") {
		t.Errorf("openapi = %q", doc.OpenAPI)
	}
	if len(doc.Servers) != 0 {
		t.Errorf("servers = %v, want none (server is the bare OHIP host)", doc.Servers)
	}

	// basePath folded into the paths; postThing dropped.
	if len(doc.Paths) != 2 {
		t.Errorf("paths = %v", keys(doc.Paths))
	}
	things := doc.Paths["/tst/v1/hotels/{hotelId}/things"]
	if things["get"] == nil || things["post"] != nil {
		t.Errorf("things path = %v, want get only", keys(things))
	}
	if doc.Paths["/tst/v1/includeInactive/{includeInactive}/groups"]["get"] == nil {
		t.Error("getGroups missing")
	}

	// Schemas reachable from kept operations stay; the one only postThing used is pruned.
	for _, name := range []string{"things", "thing"} {
		if doc.Components.Schemas[name] == nil {
			t.Errorf("schema %s pruned, want kept", name)
		}
	}
	if doc.Components.Schemas["unusedThing"] != nil {
		t.Error("schema unusedThing kept, want pruned")
	}

	// Common headers are gone, inline or by $ref; the query parameter stays.
	for _, h := range []string{"authorization", "x-app-key", "x-hotelid", "x-request-id"} {
		if bytes.Contains(bytes.ToLower(out), []byte(`"`+h+`"`)) {
			t.Errorf("header %s still in output", h)
		}
	}
	if !bytes.Contains(out, []byte(`"limit"`)) {
		t.Error("query parameter limit removed")
	}
}

func TestConvertIsDeterministic(t *testing.T) {
	ops := []opsdoc.Op{op("getThings", "| mini | GET | /tst/v1/hotels/{hotelId}/things | getThings |")}
	a, err := convert(readFixture(t), ops)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := convert(readFixture(t), ops)
	if !bytes.Equal(a, b) {
		t.Error("two runs gave different output")
	}
}

func TestConvertErrors(t *testing.T) {
	tests := []struct {
		name, id, row, wantErr string
	}{
		{"unknown id", "getNothing", "| mini | GET | /tst/v1/nothing | getNothing |", "not found"},
		{"wrong method", "getThings", "| mini | POST | /tst/v1/hotels/{hotelId}/things | getThings |", "does not say so"},
		{"wrong path", "getThings", "| mini | GET | /tst/v1/hotels/{hotelId}/thing | getThings |", "does not say so"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := convert(readFixture(t), []opsdoc.Op{op(tt.id, tt.row)})
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("err = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestRowMentions(t *testing.T) {
	tests := []struct {
		row, method, path string
		want              bool
	}{
		{"| crm | GET | /crm/v1/profiles | getProfiles |", "GET", "/crm/v1/profiles", true},
		{"| crm | GET | /crm/v1/profiles/{profileId} | getProfile |", "GET", "/crm/v1/profiles", false},
		{"| ars | GET | /ars/v1/accounts?accountNo=&hotelId= | getAccounts |", "GET", "/ars/v1/accounts", true},
		{"| lov | GET /lov/v1/listOfValues/departments/Reservation/noteTypes | x |", "GET", "/lov/v1/listOfValues/departments/{departmentType}/noteTypes", true},
		{"| rsvcfg | GET /a/depositpolicies, /a/cancelpolicies | x, y |", "GET", "/a/cancelpolicies", true},
		{"| crm | PUT | /crm/v1/profiles | x |", "GET", "/crm/v1/profiles", false},
	}
	for _, tt := range tests {
		if got := rowMentions(tt.row, tt.method, tt.path); got != tt.want {
			t.Errorf("rowMentions(%q, %s, %s) = %v, want %v", tt.row, tt.method, tt.path, got, tt.want)
		}
	}
}

// TestCommittedSpecsUpToDate fails when docs/ohip-operations.md or a source spec changed
// without re-running go generate ./internal/ohip/gen.
func TestCommittedSpecsUpToDate(t *testing.T) {
	f, err := os.Open("../../../docs/ohip-operations.md")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	ops, err := opsdoc.Parse(f)
	if err != nil {
		t.Fatal(err)
	}
	specs, err := opsdoc.BySpec(ops)
	if err != nil {
		t.Fatal(err)
	}
	for spec, list := range specs {
		swagger, err := os.ReadFile(filepath.Join("../../../docs/ohip-specs/property/v1", spec+".json"))
		if err != nil {
			t.Fatal(err)
		}
		want, err := convert(swagger, list)
		if err != nil {
			t.Fatalf("%s: %v", spec, err)
		}
		got, err := os.ReadFile(filepath.Join("../../internal/ohip/spec", spec+".json"))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(bytes.ReplaceAll(got, []byte("\r\n"), []byte("\n")), want) {
			t.Errorf("internal/ohip/spec/%s.json is stale; run go generate ./internal/ohip/gen", spec)
		}
	}
}

func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// TestCommittedGetOpsUpToDate: the GET table the AI assistant's cloud_get uses (phase 10d) is
// what specconv writes from the committed specs.
func TestCommittedGetOpsUpToDate(t *testing.T) {
	files, err := filepath.Glob("../../internal/ohip/spec/*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("no specs: %v", err)
	}
	var gets []getOp
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		g, err := collectGets(strings.TrimSuffix(filepath.Base(f), ".json"), b)
		if err != nil {
			t.Fatal(err)
		}
		gets = append(gets, g...)
	}
	want, err := getOpsSource(gets)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("../../internal/ohip/gen/getops/getops.gen.go")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bytes.ReplaceAll(got, []byte("\r\n"), []byte("\n")), want) {
		t.Error("internal/ohip/gen/getops/getops.gen.go is stale; run go generate ./internal/ohip/gen")
	}
}
