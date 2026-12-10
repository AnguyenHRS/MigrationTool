package transform

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/oxi"
)

// blockCancelOptions: HRSSG's block statuses with their types, and one block cancellation reason.
func blockCancelOptions(t *testing.T) BlockOptions {
	t.Helper()
	opt := withCatalogueLists(t, goldenOptions(t), map[string]string{
		catalogue.ListBlockStatuses:            skipStatuses,
		catalogue.ListBlockCancellationReasons: `{"items": [{"code": "CLI", "description": "Client unresponsive"}], "list": "blockCancellationReasons", "source": "cloud"}`,
	})
	return BlockOptions{Resolver: opt.Resolver, HotelID: "AJM"}
}

// cancelledBlock is minimalBlock as V5 sends it cancelled (user's sample EH 2301).
func cancelledBlock(status, reason string) *oxi.Block {
	x := minimalBlock()
	x.StatusType, x.BookingStatus, x.CancelCode = "CANCEL", status, reason
	x.CancelDescription, x.CancelDate = "Client Unresponsive", "2026-06-01T00:00:00.000"
	return x
}

func TestBlockCancelOf(t *testing.T) {
	opt := blockCancelOptions(t)
	for _, tt := range []struct {
		v5, reason     string
		status, typ    string
		wantReason     string
		wantError, nil bool
	}{
		{v5: "CXL", reason: "CLI", status: "CXL", typ: "Cancel", wantReason: "CLI"},
		{v5: "LOS", reason: "CLI", status: "LOS", typ: "Lost", wantReason: "CLI"},
		{v5: "RGT", status: "RGT", typ: "Refused"}, // no cancelCode: no reason, no error
		{v5: "CXL", reason: "07", wantError: true}, // no such cloud reason (rule 1)
		{v5: "DEF", reason: "CLI", nil: true},      // an active status is no cancel
	} {
		c, ps := BlockCancelOf(cancelledBlock(tt.v5, tt.reason), opt)
		if HasErrors(ps) != tt.wantError {
			t.Errorf("%s/%s: problems %+v", tt.v5, tt.reason, ps)
			continue
		}
		if tt.nil != (c == nil) {
			t.Errorf("%s: cancel %+v", tt.v5, c)
			continue
		}
		if c == nil || tt.wantError {
			continue
		}
		if c.Status != tt.status || c.Type != tt.typ || c.Reason != tt.wantReason || c.Info != "Client Unresponsive" {
			t.Errorf("%s: %+v", tt.v5, c)
		}
	}
	// A block that ended before the business date is history: no cancel, a warning.
	opt.BusinessDate = "2026-07-01"
	if c, ps := BlockCancelOf(cancelledBlock("CXL", "CLI"), opt); c != nil || HasErrors(ps) || !strings.Contains(problemText(ps), "not cancelled in OPERA Cloud") {
		t.Errorf("ended: %+v %+v", c, ps)
	}
}

// TestBlockCancelRequest: the body has the keys of Oracle's sample "put Block Status DEF to CXL"
// (pMReservationsCancellationDetails and applyChangesToCateringSatus are left out: no PM
// reservation is cancelled, no catering), cancelAllPMReservations false; no reason, no code.
func TestBlockCancelRequest(t *testing.T) {
	c := BlockCancel{Status: "CXL", Type: "Cancel", Reason: "CLI", Info: "Client Unresponsive"}
	raw, _ := json.Marshal(c.Request("HRSSG", "164611", "DEF", "DBLK"))
	var got map[string]any
	_ = json.Unmarshal(raw, &got)
	cbs := got["changeBlockStatus"].(map[string]any)
	var keys []string
	for k := range cbs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	want := []string{"blockId", "cancelAllPMReservations", "cancellationDetails", "currentBlockStatus", "hotelId", "newBlockStatus", "overbookAll", "overrideEventsProcessingWarnings", "reservationType"}
	if !reflect.DeepEqual(keys, want) || got["verificationOnly"] != false {
		t.Errorf("keys %v\n%s", keys, raw)
	}
	for _, s := range []string{`"cancelAllPMReservations":false`, `"cancellationDetails":{"cancellationCode":{"code":"CLI"},"cancellationInfo":"Client Unresponsive"}`,
		`"currentBlockStatus":"DEF"`, `"newBlockStatus":"CXL"`, `"blockId":{"id":"164611","type":"Block"}`, `"reservationType":"DBLK"`} {
		if !strings.Contains(string(raw), s) {
			t.Errorf("lacks %s: %s", s, raw)
		}
	}
	raw, _ = json.Marshal(BlockCancel{Status: "RGT"}.Request("HRSSG", "1", "INQ", ""))
	if strings.Contains(string(raw), "cancellationDetails") || strings.Contains(string(raw), "reservationType") || strings.Contains(string(raw), `""`) {
		t.Errorf("empty values sent: %s", raw)
	}
}

func TestBlockCancelHop(t *testing.T) {
	opt := blockCancelOptions(t)
	for _, tt := range []struct{ from, to, want string }{
		{"DEF", "CXL", ""},
		{"INQ", "LOS", ""},
		{"ACT", "CXL", "no way from ACT to CXL"},
		{"TEN", "CXL", "only through DEF"}, // TEN -> DEF, ACT in this flow: two hops, left to the hotel
	} {
		if got := BlockCancelHop(opt, tt.from, tt.to); (tt.want == "") != (got == "") || !strings.Contains(got, tt.want) {
			t.Errorf("%s -> %s: %q", tt.from, tt.to, got)
		}
	}
	if c := (BlockCancel{Status: "CXL"}); !c.Has(opt, "LOS") || !c.Has(opt, "cxl") || c.Has(opt, "DEF") {
		t.Error("Has")
	}
}

// TestBlockCancelMappedActive: V5 marks the block cancelled but the mapping sends its status to an
// active cloud status: an error, not a block posted or updated as active.
func TestBlockCancelMappedActive(t *testing.T) {
	opt := blockCancelOptions(t)
	x := cancelledBlock("DEF", "")
	if _, ps := Block(x, opt); !strings.Contains(problemText(ps), "inventoryBlockStatusType CANCEL") || !HasErrors(ps) {
		t.Errorf("problems %+v", ps)
	}
	x.StatusType = "ACTIVE"
	if _, ps := Block(x, opt); HasErrors(ps) {
		t.Errorf("active block: %+v", ps)
	}
}
