package monitor

import (
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/v5extract"
	"oxi2ohip/internal/v5key"
)

// The extract columns a reservation can be found by (phase 37h, package v5key).
const (
	KeyAuto         = v5key.Auto
	KeyResvNameID   = v5key.ResvNameID
	KeyConfirmation = v5key.Confirmation
)

// KeyChoice is the extract column a run links on and why.
type KeyChoice = v5key.Choice

// keyOf is the key of an extract line under the choice.
func keyOf(k KeyChoice, r v5extract.Reservation) string { return k.Of(r.ID, r.Confirmation) }

// ChooseKey picks the extract column: the setting when it names one, else CONFIRMATION_NO (the
// PMSID), with a warning when the posted reservation IDs are clearly under RESV_NAME_ID.
func ChooseKey(ext []v5extract.Reservation, jobs []store.Job, readback []store.Readback, setting string) KeyChoice {
	lines := make([]v5key.Line, len(ext))
	for i, r := range ext {
		lines[i] = v5key.Line{ResvNameID: r.ID, Confirmation: r.Confirmation, Arrival: r.Arrival}
	}
	return v5key.Choose(lines, v5key.Posted(jobs, readback), setting)
}
