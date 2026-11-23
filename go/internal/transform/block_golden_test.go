package transform

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"oxi2ohip/internal/oxi"
)

// TestBlockGolden: acceptance check of phase 8d. Every masked OGP block sample gives exactly
// its signed-off create body (hotel OGP, as in the export), without error problems, empty
// values or the V5 pickup.
func TestBlockGolden(t *testing.T) {
	opt := BlockOptions{Resolver: goldenOptions(t).Resolver, HotelID: "OGP"}
	samples, err := filepath.Glob(filepath.Join(testdataDir, "samples", "block", "*.xml"))
	if err != nil || len(samples) == 0 {
		t.Fatalf("no block samples (%v)", err)
	}
	pan := regexp.MustCompile(`\d{13,19}`)
	for _, path := range samples {
		code := strings.TrimSuffix(filepath.Base(path), ".xml")
		t.Run(code, func(t *testing.T) {
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if pan.Match(raw) {
				t.Fatal("sample holds a 13-19 digit number; mask it (testdata/README.md)")
			}
			f, err := oxi.ParseFile(path)
			if err != nil || f.Kind != oxi.KindBlock {
				t.Fatalf("parse: %v (%v)", err, f)
			}
			body, ps := Block(f.Block, opt)
			if HasErrors(ps) || body == nil {
				t.Fatalf("problems: %+v", ps)
			}
			got := encode(t, body)
			want, err := os.ReadFile(filepath.Join(testdataDir, "expected", "block", code+".json"))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))) {
				t.Errorf("output differs from expected/block/%s.json\n--- got\n%s", code, got)
			}
			assertNoEmptyValues(t, got)
			if bytes.Contains(bytes.ToLower(got), []byte("pick")) {
				t.Error("the body carries V5 pickup")
			}
			// The room grid sent after the create (putBlockAllocation), with the block placeholder.
			wantGrid, err := os.ReadFile(filepath.Join(testdataDir, "expected", "block", code+".grid.json"))
			if err != nil {
				t.Fatal(err)
			}
			gotGrid := encode(t, body.GridRequest("OGP", BlockPlaceholder(code)))
			if !bytes.Equal(gotGrid, bytes.ReplaceAll(wantGrid, []byte("\r\n"), []byte("\n"))) {
				t.Errorf("grid differs from expected/block/%s.grid.json\n--- got\n%s", code, gotGrid)
			}
			assertNoEmptyValues(t, withoutGridKeptKeys(t, gotGrid))
			if bytes.Contains(bytes.ToLower(gotGrid), []byte("pick")) {
				t.Error("the grid carries V5 pickup")
			}
			// The status change sent after the create (putBlockStatus), with the block placeholder.
			wantStatus, err := os.ReadFile(filepath.Join(testdataDir, "expected", "block", code+".status.json"))
			switch {
			case os.IsNotExist(err):
				if body.Next != nil {
					t.Errorf("status change %+v but no expected/block/%s.status.json", body.Next, code)
				}
			case err != nil:
				t.Fatal(err)
			default:
				if body.Next == nil {
					t.Fatalf("expected/block/%s.status.json exists but the block needs no status change", code)
				}
				gotStatus := encode(t, body.Next.StatusRequest("OGP", BlockPlaceholder(code), body.Next.From))
				if !bytes.Equal(gotStatus, bytes.ReplaceAll(wantStatus, []byte("\r\n"), []byte("\n"))) {
					t.Errorf("status change differs from expected/block/%s.status.json\n--- got\n%s", code, gotStatus)
				}
			}
		})
	}
}

// withoutGridKeptKeys drops the two empty values a grid night sends on purpose before the
// empty-value check: an INITIAL night's rate {} (the body proven on UAT 164611) and a missing
// cutoffDate null (the user's working request keeps every key; decisions.md 2026-11-24). Neither
// is a code field (CLAUDE.md rule 1); anything else empty still fails.
func withoutGridKeptKeys(t *testing.T, grid []byte) []byte {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal(grid, &v); err != nil {
		t.Fatal(err)
	}
	crit, _ := v["criteria"].(map[string]any)
	rts, _ := crit["allocationRoomTypes"].([]any)
	for _, rt := range rts {
		dates, _ := rt.(map[string]any)["allocationGridDates"].([]any)
		for _, d := range dates {
			nights, _ := d.(map[string]any)["roomAllocationInfo"].([]any)
			for _, n := range nights {
				night := n.(map[string]any)
				if r, ok := night["rate"].(map[string]any); ok && len(r) == 0 {
					delete(night, "rate")
				}
				if inv, ok := night["inventory"].(map[string]any); ok {
					if c, ok := inv["cutoffDate"]; ok && c == nil {
						delete(inv, "cutoffDate")
					}
				}
			}
		}
	}
	out, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return out
}
