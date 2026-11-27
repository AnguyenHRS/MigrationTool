package ui

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/v5key"
)

// Reservation tracking (phase 20f) runs `monitor reservations`: offline from the job store and
// the saved read-back; Refresh adds --refresh, which reads OPERA Cloud by arrival range with
// GETs only. The screen never posts: its next steps link to the migration steps. The chosen
// extracts are remembered per hotel with the utility files (keys trackingKind, sinceKind).
// The extract is one value for the hotel (phase 20o): Availability balance and Verify read the
// same file.

const (
	trackingKind = "tracking-extract"
	sinceKind    = "tracking-since"
	// oldExtractKind is where Availability balance saved its own extract before 20o; read only
	// when trackingKind is empty, so a hotel that chose the extract there keeps it.
	oldExtractKind = "availability-extract"
)

// extractFile is the hotel's V5 future reservations extract ("" for none).
func (a *App) extractFile() string {
	if p := a.UtilityFile(trackingKind); p != "" {
		return p
	}
	return a.UtilityFile(oldExtractKind)
}

// setExtractFile saves the one extract and clears the old key, so an extract cleared on either
// screen does not come back from it.
func (a *App) setExtractFile(p string) error {
	if err := a.SetUtilityFile(trackingKind, p); err != nil {
		return err
	}
	if a.UtilityFile(oldExtractKind) == "" {
		return nil
	}
	return a.SetUtilityFile(oldExtractKind, "")
}

// Tracking compares the extract with the job store and the read-back (no cloud call); since is
// an older extract ("" for none).
func (a *App) Tracking(extract, since string) (Result, error) {
	if err := a.licensed(); err != nil {
		return Result{}, err
	}
	return a.tracking(extract, since, false)
}

// TrackingRefresh reads OPERA Cloud first (GETs only), saves the read-back, then compares.
func (a *App) TrackingRefresh(extract, since string) (Result, error) {
	if err := a.licensed(); err != nil {
		return Result{}, err
	}
	return a.tracking(extract, since, true)
}

func (a *App) tracking(extract, since string, refresh bool) (Result, error) {
	if extract == "" {
		return Result{}, errors.New("choose the V5 future reservations extract first")
	}
	args := []string{"monitor", "reservations", a.abs(extract)}
	if since != "" {
		args = append(args, "--since", a.abs(since))
	}
	if refresh {
		args = append(args, "--refresh")
	}
	return a.command(context.Background(), nil, args...)
}

// TrackingFiles are the extracts last chosen for this hotel: [extract, older extract].
func (a *App) TrackingFiles() []string {
	return []string{a.extractFile(), a.UtilityFile(sinceKind)}
}

// SetTrackingFiles remembers the extracts ("" forgets one).
func (a *App) SetTrackingFiles(extract, since string) error {
	if err := a.licensed(); err != nil {
		return err
	}
	if err := a.setExtractFile(extract); err != nil {
		return err
	}
	return a.SetUtilityFile(sinceKind, since)
}

// OpenExtract opens a file dialog for a V5 future reservations extract (.xlsx or .csv).
func (a *App) OpenExtract(title, current string) (string, error) {
	if err := a.licensed(); err != nil {
		return "", err
	}
	if a.PickOpenFile == nil {
		return "", errors.New("no file dialog")
	}
	dir := a.runsDir()
	if current != "" {
		dir = filepath.Dir(a.abs(current))
	}
	return a.PickOpenFile(title, dir, "extract")
}

// FileTimes are when the files were last saved (RFC 3339, "" for a file that cannot be read), so
// the screens can say how old a V5 report or extract is. No cloud call.
func (a *App) FileTimes(paths []string) []string {
	out := make([]string, len(paths))
	for i, p := range paths {
		if p == "" {
			continue
		}
		if t := modTime(a.abs(p)); !t.IsZero() {
			out[i] = t.Format(time.RFC3339)
		}
	}
	return out
}

// ExtractIDColumn is the setting extractIdColumn (phase 37h): the column of V5 reports whose ID
// finds a reservation; "" = Auto = CONFIRMATION_NO (the PMSID).
func (a *App) ExtractIDColumn() (string, error) {
	if err := a.licensed(); err != nil {
		return "", err
	}
	s, err := config.LoadSettings(a.abs(a.paths.Settings))
	if err != nil {
		return "", err
	}
	return s.ExtractIDColumn, nil
}

// SetExtractIDColumn saves the setting; "" removes the key (detect).
func (a *App) SetExtractIDColumn(col string) error {
	if err := a.licensed(); err != nil {
		return err
	}
	if !v5key.Valid(col) {
		return fmt.Errorf("unknown extract column %q", col)
	}
	return a.updateSettings(func(set func(key string, v any, empty bool)) {
		set("extractIdColumn", col, col == "")
	})
}

// In-house tracking (phase 37j) runs `monitor inhouse` on the V5 in-house extract (RESV_STATUS
// CHECKED IN), its own file for the hotel (key inhouseKind): offline, or with --refresh, which
// reads OPERA Cloud's in-house list and business date with GETs only. It never posts.
const inhouseKind = "inhouse-extract"

// InHouse compares the in-house extract with the job store and the saved in-house read-back
// (no cloud call).
func (a *App) InHouse(extract string) (Result, error) {
	if err := a.licensed(); err != nil {
		return Result{}, err
	}
	return a.inHouse(extract, false)
}

// InHouseRefresh reads OPERA Cloud's in-house reservations first (GETs only), then compares.
func (a *App) InHouseRefresh(extract string) (Result, error) {
	if err := a.licensed(); err != nil {
		return Result{}, err
	}
	return a.inHouse(extract, true)
}

func (a *App) inHouse(extract string, refresh bool) (Result, error) {
	if extract == "" {
		return Result{}, errors.New("choose the V5 in-house extract first")
	}
	args := []string{"monitor", "inhouse", a.abs(extract)}
	if refresh {
		args = append(args, "--refresh")
	}
	return a.command(context.Background(), nil, args...)
}

// InHouseFile is the in-house extract last chosen for this hotel ("" for none).
func (a *App) InHouseFile() string {
	return a.UtilityFile(inhouseKind)
}

// SetInHouseFile remembers the in-house extract ("" forgets it).
func (a *App) SetInHouseFile(p string) error {
	if err := a.licensed(); err != nil {
		return err
	}
	return a.SetUtilityFile(inhouseKind, p)
}

// InHouseCSVRow is one row of the In-house tracking screen as shown (its filter applied).
type InHouseCSVRow struct {
	V5Confirmation string `json:"v5Confirmation"`
	V5ID           string `json:"v5Id"`
	OCConfirmation string `json:"ocConfirmation"`
	State          string `json:"state"`    // the screen's state text
	OCStatus       string `json:"ocStatus"` // OPERA Cloud's reservation status at the last read
	Issue          string `json:"issue"`
}

// inHouseCSVHeader starts with CONFIRMATION_NO, the column the Reservation utilities read
// (phase 41a), so an export can be checked in or cancelled as it is.
var inHouseCSVHeader = []string{"CONFIRMATION_NO", "V5_RESV_NAME_ID", "OC_CONFIRMATION_NO", "STATE", "OC_STATUS", "ISSUE"}

// inHouseCSV is the CSV of the rows, in their order.
func inHouseCSV(rows []InHouseCSVRow) ([]byte, error) {
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	w.Write(inHouseCSVHeader)
	for _, r := range rows {
		w.Write([]string{r.V5Confirmation, r.V5ID, r.OCConfirmation, r.State, r.OCStatus, r.Issue})
	}
	w.Flush()
	return b.Bytes(), w.Error()
}

// InHouseSaveCSV writes the rows the In-house tracking screen shows to a CSV file and returns how
// many it wrote. Nothing is read from OPERA Cloud.
func (a *App) InHouseSaveCSV(path string, rows []InHouseCSVRow) (int, error) {
	if err := a.licensed(); err != nil {
		return 0, err
	}
	if strings.TrimSpace(path) == "" {
		return 0, errors.New("choose where to save the CSV file")
	}
	body, err := inHouseCSV(rows)
	if err != nil {
		return 0, err
	}
	if err := os.WriteFile(a.abs(path), body, 0o644); err != nil {
		return 0, err
	}
	return len(rows), nil
}
