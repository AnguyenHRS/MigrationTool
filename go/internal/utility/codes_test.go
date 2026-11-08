package utility

import (
	"path/filepath"
	"testing"
)

// TestExportCodes: the OOO/OOS sample gives its rooms and the reason RR; the room-status sample
// its rooms; the deposit ledger is recognised but has no code to map; the AR ledger likewise (phase 16e).
func TestExportCodes(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "Newsamples", "Utilities")
	c, ok, err := ExportCodes(filepath.Join(dir, "OO_OS.csv"))
	if err != nil || !ok || c.Kind != KindOutOfOrder || c.Resort != "KORA" || c.Codes["OutOfOrderReasonsMapping"]["RR"] != 36 || len(c.Codes["RoomsMapping"]) != 36 {
		t.Errorf("OO_OS: %+v %v %v", c, ok, err)
	}
	c, ok, err = ExportCodes(filepath.Join(dir, "Room_Status.csv"))
	if err != nil || !ok || c.Kind != KindRoomStatus || len(c.Codes["RoomsMapping"]) != 40 || len(c.Codes) != 1 {
		t.Errorf("Room_Status: %+v %v %v", c, ok, err)
	}
	c, ok, err = ExportCodes(filepath.Join(dir, "Deposit_Ledger.csv"))
	if err != nil || !ok || c.Kind != KindDeposit || len(c.Codes) != 0 {
		t.Errorf("Deposit_Ledger: %+v %v %v", c, ok, err)
	}
	c, ok, err = ExportCodes(filepath.Join(dir, "Guest_Ledger.csv"))
	if err != nil || !ok || c.Kind != KindGuest || len(c.Codes["RoomsMapping"]) != 11 { // 12 reservations in 11 rooms
		t.Errorf("Guest_Ledger: %+v %v %v", c, ok, err)
	}
	c, ok, err = ExportCodes(filepath.Join(dir, "AR_Ledger.csv"))
	if err != nil || !ok || c.Kind != KindAR || c.Resort != "HRSSG" || len(c.Codes) != 0 {
		t.Errorf("AR_Ledger: %+v %v %v", c, ok, err)
	}
}
