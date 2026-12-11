package ui

import (
	"context"
	"encoding/csv"
	"errors"
	"os"
	"strings"
	"time"

	"oxi2ohip/internal/config"
	byhand "oxi2ohip/internal/resolve" // ui has a function resolve
	"oxi2ohip/internal/store"
)

// Manual resolved (phase 23d): the app's side of `resolve` (23c). A record the user created by
// hand in OPERA Cloud is told to the job store from a CSV file. The button asks for the day code
// first (the code of the card-number switch); the screen keeps the code for one import only. The
// check reads OPERA Cloud (GETs only); Apply writes the job store and sends nothing.

// errResolveCode is the answer to a wrong day code; it never shows the right one.
var errResolveCode = errors.New("the code is not right")

// ResolveUnlock checks the day code typed at the Manual resolved button.
func (a *App) ResolveUnlock(code string) error {
	if err := a.licensed(); err != nil {
		return err
	}
	if config.CheckDayCode(code, today()) != nil {
		return errResolveCode
	}
	return nil
}

// resolveArgs are the kind, the CSV file and, for reservations, the hotel's extract (the one of
// Reservation tracking).
func (a *App) resolveArgs(kind, csvFile string) ([]string, error) {
	if _, err := byhand.ParseKind(kind); err != nil {
		return nil, err
	}
	if strings.TrimSpace(csvFile) == "" {
		return nil, errors.New("choose the CSV file first")
	}
	args := []string{kind, a.abs(csvFile)}
	if byhand.Kind(kind) == byhand.KindReservation {
		x := a.extractFile()
		if x == "" {
			return nil, errors.New("choose the V5 future reservations extract in Reservation tracking first")
		}
		args = append(args, a.abs(x))
	}
	return args, nil
}

// ResolveCheck proves the CSV lines (`resolve check`): read-only, the job store and OPERA Cloud.
func (a *App) ResolveCheck(kind, csvFile string) (Result, error) {
	if err := a.licensed(); err != nil {
		return Result{}, err
	}
	args, err := a.resolveArgs(kind, csvFile)
	if err != nil {
		return Result{}, err
	}
	return a.command(context.Background(), nil, append([]string{"resolve", "check"}, args...)...)
}

// ResolveApply writes the ready lines to the job store (`resolve apply`): the day code typed at
// the button, and the hotel code typed to confirm, as for a live post. Nothing is sent to OPERA
// Cloud; the CLI holds the run lock.
func (a *App) ResolveApply(kind, csvFile, dayCode, hotelCode string) (Result, error) {
	if err := a.licensed(); err != nil {
		return Result{}, err
	}
	a.mu.Lock()
	h := a.hotel
	a.mu.Unlock()
	if h == nil {
		return Result{}, errors.New("apply refused: select a hotel first")
	}
	if !strings.EqualFold(strings.TrimSpace(hotelCode), h.HotelID) {
		return Result{}, errors.New("apply refused: type the hotel code " + h.HotelID + " to confirm")
	}
	if config.CheckDayCode(dayCode, today()) != nil {
		return Result{}, errors.New("apply refused: " + errResolveCode.Error() + "; press Resolved by hand again")
	}
	args, err := a.resolveArgs(kind, csvFile)
	if err != nil {
		return Result{}, err
	}
	return a.command(context.Background(), nil, append([]string{"resolve", "apply", "--code", strings.TrimSpace(dayCode)}, args...)...)
}

// ResolveTemplate writes a kind's CSV to fill to path. values are the V5 values a screen lists
// (Reservation tracking's reservations not posted, the AR ledger's waiting account numbers):
// one line each, the OPERA Cloud column empty. Without values the job store's open creates are
// listed (`resolve template`). It returns the number of lines to fill.
func (a *App) ResolveTemplate(kind, path string, values []string) (int, error) {
	if err := a.licensed(); err != nil {
		return 0, err
	}
	k, err := byhand.ParseKind(kind)
	if err != nil {
		return 0, err
	}
	if strings.TrimSpace(path) == "" {
		return 0, errors.New("choose where to save the template")
	}
	var body string
	n := 0
	if len(values) > 0 {
		var b strings.Builder
		w := csv.NewWriter(&b)
		w.Write(byhand.Columns(k))
		seen := map[string]bool{}
		for _, v := range values {
			v = strings.TrimSpace(v)
			if v == "" || seen[v] {
				continue
			}
			seen[v] = true
			w.Write([]string{v, ""})
			n++
		}
		w.Flush()
		body = b.String()
	} else {
		args := []string{"resolve", "template", kind}
		if k == byhand.KindReservation {
			if x := a.extractFile(); x != "" {
				args = append(args, a.abs(x))
			}
		}
		r, err := a.command(context.Background(), nil, args...)
		if err != nil {
			return 0, err
		}
		if r.ExitCode != 0 {
			return 0, errors.New(strings.Join(r.Log, "; "))
		}
		body = r.Text + "\n"
		n = strings.Count(strings.TrimSpace(r.Text), "\n")
	}
	if err := os.WriteFile(a.abs(path), []byte(body), 0o644); err != nil {
		return 0, err
	}
	return n, nil
}

// ResolvedByHand lists the records the job store holds as resolved by hand (done, mark manual):
// "reservation|<V5 ID>", "block|<code>", "ar|<V5 AR number>". The Pending list leaves their rows
// out. Read-only; a hotel without a job store has none.
func (a *App) ResolvedByHand() ([]string, error) {
	if err := a.licensed(); err != nil {
		return nil, err
	}
	defer timed("ResolvedByHand")()
	if err := a.hotelGuard(); err != nil {
		return nil, err
	}
	a.mu.Lock()
	path := a.abs(a.paths.Store)
	a.mu.Unlock()
	out := []string{}
	if _, err := os.Stat(path); err != nil {
		return out, nil
	}
	st, err := store.OpenReadOnly(path)
	if err != nil {
		return nil, err
	}
	defer st.Close()
	jobs, err := st.Jobs(context.Background(), time.Time{}, time.Time{})
	if err != nil {
		return nil, err
	}
	for _, j := range jobs {
		if j.Mark != store.MarkManual || j.Status != store.Done || j.Step != store.StepCreate {
			continue
		}
		switch j.Entity {
		case store.EntityReservation, store.EntityBlock:
			out = append(out, j.Entity+"|"+j.SrcID)
		case store.EntityARAccount:
			out = append(out, "ar|"+j.SrcID)
		}
	}
	return out, nil
}
