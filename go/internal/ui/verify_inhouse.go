package ui

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"oxi2ohip/internal/cli"
	"oxi2ohip/internal/monitor"
	"oxi2ohip/internal/store"
)

// Phase 62g (F-01 to F-03): Verify checks the guests in house. The comparison is `monitor inhouse`
// (37j) on the extract chosen in Reservation tracking; the age of the read comes from the job
// store. The hotel may mark "no guests in house" or accept the differences with a reason
// (hotel.json). Offline; only "Read back again" reads OPERA Cloud (GETs only).

// InHouseDecision is what the hotel decided on the guests in house. Fields are in sorted key order.
type InHouseDecision struct {
	At string `json:"at"` // RFC 3339, UTC
	// Fingerprint of the differences accepted (monitor.InHouseFingerprint): others ask again.
	Fingerprint string `json:"fingerprint,omitempty"`
	NoGuests    bool   `json:"noGuests,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

// InHouseView is the in-house check on Step 6.
type InHouseView struct {
	Situation   string               `json:"situation"` // monitor.InHouse…
	Pass        bool                 `json:"pass"`
	Detail      string               `json:"detail"`
	Extract     string               `json:"extract"` // the in-house extract ("" when not chosen)
	ReadAt      string               `json:"readAt,omitempty"`
	NoGuests    bool                 `json:"noGuests"`
	Reason      string               `json:"reason,omitempty"` // of the acceptance that holds
	DecidedAt   string               `json:"decidedAt,omitempty"`
	Fingerprint string               `json:"fingerprint,omitempty"` // of the rows below
	Rows        []monitor.InHouseRow `json:"rows"`                  // the ones that keep the check open
}

// inHouseState reads what the gate decides the guests in house on; view lacks only the outcome
// (inHouseOutcome fills it). lastPost and jobs are the store's, jobsErr why it cannot be read.
func (a *App) inHouseState(lastPost time.Time, jobs []store.Job, jobsErr error) (monitor.InHouseState, InHouseView) {
	extract := a.InHouseFile()
	a.mu.Lock()
	storePath := a.abs(a.paths.Store)
	var d InHouseDecision
	if a.hotel != nil && a.hotel.InHouse != nil {
		d = *a.hotel.InHouse
	}
	a.mu.Unlock()

	s := monitor.InHouseState{Extract: extract != "", LastPost: lastPost, NoGuests: d.NoGuests}
	v := InHouseView{Extract: extract, NoGuests: d.NoGuests, Rows: []monitor.InHouseRow{}}
	if d.NoGuests {
		v.DecidedAt = d.At
	}
	for _, j := range jobs {
		if j.Entity == store.EntityReservation && j.Step == store.StepCheckIn {
			s.CheckIns++
		}
	}
	read, err := inHouseReadIn(storePath)
	if jobsErr != nil {
		err = jobsErr
	}
	if err != nil {
		s.Error = "The job store could not be read: " + err.Error()
		return s, v
	}
	if read != nil {
		s.ReadAt, _ = time.Parse(time.RFC3339Nano, read.ReadAt)
		s.ReadCount, v.ReadAt = read.Count, read.ReadAt
	}
	if extract == "" {
		return s, v
	}
	s.ExtractTime = modTime(a.abs(extract))
	h, err := a.compareInHouse(extract)
	if err != nil {
		// Only this check fails: the other six do not depend on the file.
		s.Error = err.Error()
		return s, v
	}
	s.Result = h
	for _, r := range h.Rows {
		if monitor.OpenInHouse(r.State) {
			v.Rows = append(v.Rows, r)
		}
	}
	v.Fingerprint = monitor.InHouseFingerprint(v.Rows)
	if d.Fingerprint != "" && d.Fingerprint == v.Fingerprint {
		s.Accepted, s.Reason = true, d.Reason
		v.Reason, v.DecidedAt = d.Reason, d.At
	}
	return s, v
}

func (a *App) compareInHouse(extract string) (*monitor.InHouse, error) {
	res, err := a.inHouse(extract, false)
	if err != nil {
		return nil, err
	}
	var h monitor.InHouse
	if res.ExitCode == cli.ExitError || json.Unmarshal(res.Output, &h) != nil {
		return nil, monitorFailed("In-house tracking", res)
	}
	return &h, nil
}

// refreshInHouse reads OPERA Cloud's in-house list again (GETs only), with or without an extract.
func (a *App) refreshInHouse() ([]string, error) {
	var res Result
	var err error
	if extract := a.InHouseFile(); extract != "" && !modTime(a.abs(extract)).IsZero() {
		res, err = a.inHouse(extract, true)
	} else {
		res, err = a.command(context.Background(), nil, "monitor", "inhouse", "--refresh")
	}
	if err != nil {
		return nil, err
	}
	if res.ExitCode == cli.ExitError {
		return res.Log, monitorFailed("In-house tracking", res)
	}
	return res.Log, nil
}

// inHouseReadIn is the store's last in-house read; nil when there is no store or no read.
func inHouseReadIn(storePath string) (*store.InHouseRead, error) {
	if modTime(storePath).IsZero() {
		return nil, nil
	}
	st, err := store.OpenReadOnly(storePath)
	if err != nil {
		return nil, err
	}
	defer st.Close()
	read, _, err := st.InHouseReadback(context.Background())
	return read, err
}

// inHouseOutcome puts the gate's outcome into the view.
func inHouseOutcome(v InHouseView, s monitor.InHouseState) InHouseView {
	c := s.Decide()
	v.Situation, v.Pass, v.Detail = c.Situation, c.Pass, c.Detail
	return v
}

// SetNoGuestsInHouse marks a hotel with no guests in house, or takes the mark off. The check still
// fails when the job store, the extract or OPERA Cloud shows one, so the mark never hides a guest.
func (a *App) SetNoGuestsInHouse(on bool) error {
	if err := a.licensed(); err != nil {
		return err
	}
	return a.decideInHouse(func(d *InHouseDecision) *InHouseDecision {
		if on {
			return &InHouseDecision{At: time.Now().UTC().Format(time.RFC3339), NoGuests: true}
		}
		if d != nil && d.NoGuests {
			return nil
		}
		return d
	})
}

// AcceptInHouse accepts the differences the user looked at (their fingerprint), with a reason:
// refused when the comparison shows others now, or when it rests on an old read.
func (a *App) AcceptInHouse(fingerprint, reason string) error {
	if err := a.licensed(); err != nil {
		return err
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return errors.New("write why the differences are accepted")
	}
	a.mu.Lock()
	storePath := a.abs(a.paths.Store)
	a.mu.Unlock()
	jobs, _, err := jobsIn(storePath)
	s, v := a.inHouseState(a.latestPost(), jobs, err)
	if c := s.Decide(); c.Situation != monitor.InHouseDiffers {
		return errors.New("no differences to accept: " + c.Detail)
	}
	if v.Fingerprint != fingerprint {
		return errors.New("the differences changed; look at them again first")
	}
	return a.decideInHouse(func(*InHouseDecision) *InHouseDecision {
		return &InHouseDecision{At: time.Now().UTC().Format(time.RFC3339), Fingerprint: fingerprint, Reason: reason}
	})
}

// WithdrawInHouse takes back what was decided on the guests in house.
func (a *App) WithdrawInHouse() error {
	if err := a.licensed(); err != nil {
		return err
	}
	return a.decideInHouse(func(*InHouseDecision) *InHouseDecision { return nil })
}

func (a *App) decideInHouse(edit func(*InHouseDecision) *InHouseDecision) error {
	a.mu.Lock()
	h := a.hotel
	a.mu.Unlock()
	if h == nil {
		return errors.New("no hotel selected")
	}
	_, err := a.saveHotel(h.Key(), func(n *Hotel) { n.InHouse = edit(n.InHouse) })
	return err
}
