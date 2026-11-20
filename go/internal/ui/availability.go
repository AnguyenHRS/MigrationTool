package ui

import (
	"context"
	"errors"
	"path/filepath"
)

// Availability balance (phases 20g1, 20g2) runs `monitor availability`: the V5 availability
// report against the saved OPERA Cloud availability, offline; Read back again adds --refresh,
// which reads the business date and getInventoryStatistics with GETs only. With the V5 future
// reservations extract it also explains each difference; the Room Type and Room Status reports
// and a folder of V5 block files add the hotel-level causes. The screen never posts. The chosen
// files are remembered per hotel with the utility files.

// AvailabilityFiles are the screen's inputs; only Report is required.
type AvailabilityFiles struct {
	Report     string `json:"report"`
	Extract    string `json:"extract"`
	RoomTypes  string `json:"roomTypes"`
	RoomStatus string `json:"roomStatus"`
	Blocks     string `json:"blocks"` // a folder
}

// availabilityKinds are the utility-file keys the inputs are remembered under. The extract (index
// 1) is not among them: it is Reservation tracking's (extractFile, phase 20o).
var availabilityKinds = [...]string{"availability-report", "", "availability-roomtypes", "availability-roomstatus", "availability-blocks"}

func (f AvailabilityFiles) list() [5]string {
	return [5]string{f.Report, f.Extract, f.RoomTypes, f.RoomStatus, f.Blocks}
}

// Availability compares the report with the saved OPERA Cloud availability (no cloud call).
func (a *App) Availability(f AvailabilityFiles) (Result, error) {
	if err := a.licensed(); err != nil {
		return Result{}, err
	}
	return a.availability(f, false)
}

// AvailabilityRefresh reads OPERA Cloud first (GETs only), saves it, then compares.
func (a *App) AvailabilityRefresh(f AvailabilityFiles) (Result, error) {
	if err := a.licensed(); err != nil {
		return Result{}, err
	}
	return a.availability(f, true)
}

func (a *App) availability(f AvailabilityFiles, refresh bool) (Result, error) {
	if f.Report == "" {
		return Result{}, errors.New("choose the V5 availability report first")
	}
	if f.Extract == "" && (f.RoomTypes != "" || f.RoomStatus != "" || f.Blocks != "") {
		return Result{}, errors.New("choose the V5 future reservations extract: the other V5 reports explain the balance with it")
	}
	args := []string{"monitor", "availability", a.abs(f.Report)}
	if f.Extract != "" {
		args = append(args, a.abs(f.Extract))
	}
	for _, o := range []struct{ flag, path string }{{"--room-types", f.RoomTypes}, {"--room-status", f.RoomStatus}, {"--blocks", f.Blocks}} {
		if o.path != "" {
			args = append(args, o.flag, a.abs(o.path))
		}
	}
	if refresh {
		args = append(args, "--refresh")
	}
	return a.command(context.Background(), nil, args...)
}

// AvailabilityInputs are the files last chosen for this hotel.
func (a *App) AvailabilityInputs() AvailabilityFiles {
	var v [5]string
	for i, k := range availabilityKinds {
		if k == "" {
			v[i] = a.extractFile()
		} else {
			v[i] = a.UtilityFile(k)
		}
	}
	return AvailabilityFiles{Report: v[0], Extract: v[1], RoomTypes: v[2], RoomStatus: v[3], Blocks: v[4]}
}

// SetAvailabilityInputs remembers the files ("" forgets one).
func (a *App) SetAvailabilityInputs(f AvailabilityFiles) error {
	if err := a.licensed(); err != nil {
		return err
	}
	for i, p := range f.list() {
		var err error
		if k := availabilityKinds[i]; k == "" {
			if p != a.extractFile() { // unchanged: leave the key as it is
				err = a.setExtractFile(p)
			}
		} else {
			err = a.SetUtilityFile(k, p)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// OpenAvailabilityInput opens the dialog for one input: kind "report", "extract", "roomTypes",
// "roomStatus" (files) or "blocks" (a folder).
func (a *App) OpenAvailabilityInput(kind, current string) (string, error) {
	if err := a.licensed(); err != nil {
		return "", err
	}
	dir := a.abs(filepath.Dir(a.paths.Store))
	if current != "" {
		dir = filepath.Dir(a.abs(current))
	}
	if kind == "blocks" {
		if a.PickFolder == nil {
			return "", errors.New("no folder dialog")
		}
		if current != "" {
			dir = a.abs(current)
		}
		return a.PickFolder("Folder of V5 block files (OXI)", dir)
	}
	if a.PickOpenFile == nil {
		return "", errors.New("no file dialog")
	}
	titles := map[string][2]string{
		"report":     {"V5 availability report", "avail"},
		"extract":    {"V5 future reservations extract", "extract"},
		"roomTypes":  {"V5 Room Type report", "txt"},
		"roomStatus": {"V5 Room Status report", "txt"},
	}
	t, ok := titles[kind]
	if !ok {
		return "", errors.New("unknown input " + kind)
	}
	return a.PickOpenFile(t[0], dir, t[1])
}
