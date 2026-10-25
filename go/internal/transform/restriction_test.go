package transform

import (
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/oxi"
)

func restrictionOptions(t *testing.T) RestrictionOptions {
	t.Helper()
	set, err := mapping.Load(mappingDir)
	if err != nil {
		t.Fatal(err)
	}
	cat, err := catalogue.Read(filepath.Join(testdataDir, "catalogue"))
	if err != nil {
		t.Fatal(err)
	}
	return RestrictionOptions{Resolver: Resolver{Mapping: set, Catalogue: cat}, HotelID: "EH"}
}

// ravr builds one restriction event: label, code, start date, nights, optional block and rate.
func ravr(label int64, code, start string, nights int, block, rate string) oxi.RavrFile {
	return oxi.RavrFile{
		Path: "eh.ravr." + strconv.FormatInt(label, 10) + ".xml",
		Ravr: &oxi.Ravr{
			Label: label, HotelCode: "EH", Code: code, BlockCode: block, RateCode: rate,
			TimeSpan: &oxi.TimeSpan{TimeUnitType: "DAY", StartTime: start + "T00:00:00.000", NumberOfTimeUnits: strconv.Itoa(nights)},
		},
	}
}

func TestRestrictionReplay(t *testing.T) {
	for _, tc := range []struct {
		name   string
		files  []oxi.RavrFile
		bd     string
		hotel  []string // start..end code [rates] per hotel body
		block  []string // block id start..end code per block body
		errors bool
	}{
		{name: "closed then open", files: []oxi.RavrFile{ravr(1, "CLOSED", "2027-01-01", 2, "", ""), ravr(2, "OPEN", "2027-01-01", 2, "", "")}},
		{name: "closed then clear", files: []oxi.RavrFile{ravr(1, "CLOSED", "2027-01-01", 2, "", ""), ravr(2, "CLEAR_ALL", "2027-01-01", 1, "", "")},
			hotel: []string{"2027-01-02..2027-01-02 Closed []"}},
		{name: "closed alone", files: []oxi.RavrFile{ravr(1, "CLOSED", "2027-01-01", 3, "", "AAC")},
			hotel: []string{"2027-01-01..2027-01-03 Closed [AAC]"}},
		{name: "label order, not input order", files: []oxi.RavrFile{ravr(2, "OPEN", "2027-01-01", 2, "", ""), ravr(1, "CLOSED", "2027-01-01", 2, "", "")}},
		{name: "open after, on another rate", files: []oxi.RavrFile{ravr(1, "CLOSED", "2027-01-01", 1, "", "AAC"), ravr(2, "OPEN", "2027-01-01", 1, "", "")},
			hotel: []string{"2027-01-01..2027-01-01 Closed [AAC]"}},
		{name: "open keeps closed for arrival", files: []oxi.RavrFile{ravr(1, "A_CLOSE", "2027-01-01", 1, "", ""), ravr(2, "OPEN", "2027-01-01", 1, "", "")},
			hotel: []string{"2027-01-01..2027-01-01 ClosedForArrival []"}},
		{name: "a gap splits the run", files: []oxi.RavrFile{ravr(1, "CLOSED", "2027-01-01", 3, "", ""), ravr(2, "OPEN", "2027-01-02", 1, "", "")},
			hotel: []string{"2027-01-01..2027-01-01 Closed []", "2027-01-03..2027-01-03 Closed []"}},
		{name: "block closing", files: []oxi.RavrFile{ravr(1, "CLOSED", "2027-01-01", 2, "GRP1", "****allot_restr****")},
			block: []string{"{{block:GRP1}} 2027-01-01..2027-01-02 Closed"}},
		{name: "rate code on a block", files: []oxi.RavrFile{ravr(1, "CLOSED", "2027-01-01", 1, "GRP1", "AAC")}, errors: true},
		{name: "unmapped code", files: []oxi.RavrFile{ravr(1, "XYZ", "2027-01-01", 1, "", "")}, errors: true},
		{name: "unmapped rate", files: []oxi.RavrFile{ravr(1, "CLOSED", "2027-01-01", 1, "", "NOSUCHRATE")}, errors: true},
		{name: "min LOS needs a unit", files: []oxi.RavrFile{ravr(1, "A_MINLOS", "2027-01-01", 1, "", "")}, errors: true},
		{name: "S_OPEN has no effect", files: []oxi.RavrFile{ravr(1, "CLOSED", "2027-01-01", 1, "GRP1", ""), ravr(2, "S_OPEN", "2027-01-01", 1, "GRP1", "****allot_restr****")},
			block: []string{"{{block:GRP1}} 2027-01-01..2027-01-01 Closed"}},
		{name: "past dates cut", bd: "2027-01-02", files: []oxi.RavrFile{ravr(1, "CLOSED", "2026-12-31", 3, "", "")},
			hotel: []string{"2027-01-02..2027-01-02 Closed []"}},
		{name: "all past", bd: "2027-01-05", files: []oxi.RavrFile{ravr(1, "CLOSED", "2027-01-01", 2, "", "")}},
		{name: "cut at five years", bd: "2027-01-01", files: []oxi.RavrFile{ravr(1, "CLOSED", "2031-12-31", 3, "", "")},
			hotel: []string{"2031-12-31..2032-01-01 Closed []"}},
		{name: "all after five years", bd: "2027-01-01", files: []oxi.RavrFile{ravr(1, "CLOSED", "2032-01-02", 2, "", "")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opt := restrictionOptions(t)
			opt.BusinessDate = tc.bd
			res, ps := Restrictions(tc.files, opt)
			if HasErrors(ps) != tc.errors {
				t.Errorf("errors = %v, want %v: %+v", HasErrors(ps), tc.errors, ps)
			}
			var hotel, block []string
			for _, r := range res.Restrictions {
				x := r.Restriction
				hotel = append(hotel, x.Start+".."+x.End+" "+x.RestrictionStatus.Code+" ["+strings.Join(x.RatePlanCodes, ",")+"]")
			}
			for _, r := range res.BlockRestrictions {
				x := r.CreateBlockRestriction
				block = append(block, x.BlockID.ID+" "+x.Start+".."+x.End+" "+x.RestrictionStatus.Code)
			}
			if strings.Join(hotel, "|") != strings.Join(tc.hotel, "|") {
				t.Errorf("hotel = %v, want %v", hotel, tc.hotel)
			}
			if strings.Join(block, "|") != strings.Join(tc.block, "|") {
				t.Errorf("block = %v, want %v", block, tc.block)
			}
			// Every file is either posted or named in skipped.
			if n := len(res.Skipped); n > len(tc.files) {
				t.Errorf("%d skipped of %d files", n, len(tc.files))
			}
			for _, s := range res.Skipped {
				if s.Reason == "" {
					t.Errorf("%s skipped without a reason", s.File)
				}
			}
			assertNoEmptyBodies(t, res)
		})
	}
}

// TestRestrictionWeekdays: a weekday V5 left out is not restricted and splits the run.
func TestRestrictionWeekdays(t *testing.T) {
	f := ravr(1, "CLOSED", "2027-01-04", 7, "", "") // Monday to Sunday
	f.Ravr.Monday, f.Ravr.Tuesday, f.Ravr.Wednesday, f.Ravr.Thursday = "1", "1", "0", "1"
	f.Ravr.Friday, f.Ravr.Saturday, f.Ravr.Sunday = "1", "1", "1"
	res, ps := Restrictions([]oxi.RavrFile{f}, restrictionOptions(t))
	if HasErrors(ps) || len(res.Restrictions) != 2 {
		t.Fatalf("bodies %d problems %+v", len(res.Restrictions), ps)
	}
	if a, b := res.Restrictions[0].Restriction, res.Restrictions[1].Restriction; a.End != "2027-01-05" || b.Start != "2027-01-07" || b.End != "2027-01-10" {
		t.Errorf("runs %s..%s, %s..%s", a.Start, a.End, b.Start, b.End)
	}
}

// TestRestrictionUnknownElements: a file with unread elements is never posted (an unread room
// type would widen the closing to the whole house).
func TestRestrictionUnknownElements(t *testing.T) {
	f := ravr(1, "CLOSED", "2027-01-01", 1, "", "")
	f.Unknown = []string{"Ravr/roomType"}
	res, ps := Restrictions([]oxi.RavrFile{f}, restrictionOptions(t))
	if !HasErrors(ps) || len(res.Restrictions) != 0 || len(res.Skipped) != 1 {
		t.Errorf("bodies %d skipped %d problems %+v", len(res.Restrictions), len(res.Skipped), ps)
	}
}

// TestRestrictionBlockID: the orchestrator's block ID replaces the placeholder.
func TestRestrictionBlockID(t *testing.T) {
	opt := restrictionOptions(t)
	opt.BlockID = func(code string) string { return map[string]string{"GRP1": "4711"}[code] }
	res, _ := Restrictions([]oxi.RavrFile{ravr(1, "CLOSED", "2027-01-01", 1, "GRP1", ""), ravr(2, "CLOSED", "2027-01-01", 1, "GRP2", "")}, opt)
	if len(res.BlockRestrictions) != 2 || res.BlockRestrictions[0].CreateBlockRestriction.BlockID.ID != "4711" ||
		res.BlockRestrictions[1].CreateBlockRestriction.BlockID.ID != "{{block:GRP2}}" {
		t.Errorf("block IDs: %+v", res.BlockRestrictions)
	}
}

// assertNoEmptyBodies checks every request body; the result's own lists may be empty.
func assertNoEmptyBodies(t *testing.T, res *RestrictionResult) {
	t.Helper()
	for _, r := range res.Restrictions {
		assertNoEmptyValues(t, encode(t, r))
	}
	for _, r := range res.BlockRestrictions {
		assertNoEmptyValues(t, encode(t, r))
	}
}

// fullRestrictionBodies sets every field the restriction transformer can emit.
func fullRestrictionBodies() (RestrictionBody, BlockRestrictionBody) {
	st := RestrictionStatus{Code: "Closed"}
	h := RestrictionBody{Restriction: HotelRestriction{
		End: "2027-01-02", Friday: true, HotelID: "EH", Monday: true, RatePlanCodes: []string{"AAC"}, RestrictionStatus: st,
		Saturday: true, Start: "2027-01-01", Sunday: true, Thursday: true, Tuesday: true, Wednesday: true,
	}}
	b := BlockRestrictionBody{CreateBlockRestriction: BlockRestriction{
		BlockID: IDRef{ID: "{{block:GRP1}}", Type: "Block"}, End: "2027-01-02", Friday: true, HotelID: "EH", Monday: true,
		RestrictionStatus: st, Saturday: true, Start: "2027-01-01", Sunday: true, Thursday: true, Tuesday: true, Wednesday: true,
	}}
	return h, b
}

// TestRestrictionKeysInSpec: every key of both bodies exists in par.json createRestriction and
// blk.json blockRestriction, and the struct fields are in sorted order.
func TestRestrictionKeysInSpec(t *testing.T) {
	h, b := fullRestrictionBodies()
	for _, c := range []struct {
		spec, root string
		body       any
	}{{"par", "createRestriction", h}, {"blk", "blockRestriction", b}} {
		spec := loadSpec(t, c.spec)
		got := encode(t, c.body)
		var v any
		if err := json.Unmarshal(got, &v); err != nil {
			t.Fatal(err)
		}
		if bad := spec.unknownKeys(c.root, v, &schema{Ref: "#/definitions/" + c.root}); len(bad) > 0 {
			t.Errorf("%s: keys not in the spec: %v", c.root, bad)
		}
		if sorted := encode(t, v); string(sorted) != string(got) {
			t.Errorf("%s: struct field order is not sorted:\n%s", c.root, got)
		}
	}
}
