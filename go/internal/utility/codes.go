package utility

import (
	"strings"

	"oxi2ohip/internal/csvin"
	"oxi2ohip/internal/mapping"
)

// CSVCodes are the V5 codes a utility export uses, for `mapping codes` (the Mapping screen's
// Load V5 codes): per mapping file (name without .json), each code and how many lines use it.
type CSVCodes struct {
	Kind   string // KindOutOfOrder, KindDeposit, KindRoomStatus
	Resort string // the RESORT of the first line ("" when none)
	Codes  map[string]map[string]int
}

// codeColumns are the columns of each kind that hold codes, and their mapping file.
var codeColumns = []struct {
	kind    string
	columns []string
	codes   map[string]string // column -> mapping file
}{
	// The OOO/OOS export has every room-status column too, so it is tried first.
	{KindOutOfOrder, OutOfOrderColumns, map[string]string{"ROOM": "RoomsMapping", "REASON_CODE": mapping.OutOfOrderReasonFile}},
	// The deposit ledger posts with the settings' payment method: it has no code to map.
	{KindDeposit, DepositColumns, map[string]string{}},
	{KindGuest, GuestColumns, map[string]string{"ROOM": "RoomsMapping"}},
	{KindAR, ARColumns, map[string]string{}},
	{KindRoomStatus, RoomStatusColumns, map[string]string{"ROOM": "RoomsMapping"}},
}

// ExportCodes reads a CSV file and returns its codes; ok is false when the file is not one of the
// utility exports (its header lacks their columns).
func ExportCodes(path string) (CSVCodes, bool, error) {
	for _, k := range codeColumns {
		rows, err := csvin.Load(path, k.columns)
		if err != nil {
			if strings.Contains(err.Error(), "header: column") || strings.Contains(err.Error(), "empty file") {
				continue // another kind, or not a utility export
			}
			return CSVCodes{}, false, err
		}
		out := CSVCodes{Kind: k.kind, Codes: map[string]map[string]int{}}
		for _, r := range rows {
			if out.Resort == "" {
				out.Resort = r.Get("RESORT")
			}
			for col, file := range k.codes {
				v := r.Get(col)
				if v == "" {
					continue
				}
				if out.Codes[file] == nil {
					out.Codes[file] = map[string]int{}
				}
				out.Codes[file][v]++
			}
		}
		return out, true, nil
	}
	return CSVCodes{}, false, nil
}
