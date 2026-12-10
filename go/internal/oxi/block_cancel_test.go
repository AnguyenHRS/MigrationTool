package oxi

import "testing"

// TestParseBlockCancelled: a block cancelled in V5 (shape of the user's sample EH 2301, phase
// 59g) carries its status type, reason and cancel date, read as known elements.
func TestParseBlockCancelled(t *testing.T) {
	raw := []byte(`<?xml version="1.0" encoding="UTF-8"?><?Label EH|ALLOTMENT|2301|SUCCESS?>` +
		`<InventoryBlockNotification xmlns="allotment.fidelio.6.0" inventoryBlockNotificationType="NEW" inventoryBlockStatusType="CANCEL" mfBlockType="NONELASTIC" subAllotment="0">` +
		`<inventoryBlockGroupingCode>IRTHS1122</inventoryBlockGroupingCode><mfBookingStatus>CLX</mfBookingStatus>` +
		`<cancelCode>07</cancelCode><cancelDescription>Other (Hotel)</cancelDescription><cancelDate>2023-08-30T00:00:00.000</cancelDate>` +
		`</InventoryBlockNotification>`)
	f, err := parseBytes(raw)
	if err != nil {
		t.Fatal(err)
	}
	b := f.Block
	if f.Kind != KindBlock || b.StatusType != "CANCEL" || b.BookingStatus != "CLX" || b.CancelCode != "07" || b.CancelDescription != "Other (Hotel)" ||
		b.CancelDate != "2023-08-30T00:00:00.000" || b.Label != 2301 || len(f.Unknown) != 0 {
		t.Errorf("block %+v unknown %v", b, f.Unknown)
	}
}
