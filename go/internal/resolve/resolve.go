// Package resolve brings the job store in line with OPERA Cloud after the user created a record
// there by hand (phase 23c): a reservation, a block or an AR account. The user names each pair in
// a CSV file (V5 value, OPERA Cloud value); Check proves every line by reading OPERA Cloud
// (GETs only) and the job store, and Apply writes the create job done with the mark "manual".
// Nothing is sent to OPERA Cloud. A record made by hand is never guessed.
package resolve

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/csvin"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/v5extract"
)

// Kind is the kind of record resolved by hand. Profiles are not a kind (user, 2026-11-13).
type Kind string

const (
	KindReservation Kind = "reservation"
	KindBlock       Kind = "block"
	KindAR          Kind = "ar"
)

// Kinds in the order the usage names them.
var Kinds = []Kind{KindReservation, KindBlock, KindAR}

// columns are the two CSV columns of a kind: the V5 value and the OPERA Cloud value.
var columns = map[Kind][2]string{
	KindReservation: {"V5_CONFIRMATION", "CLOUD_CONFIRMATION"},
	KindBlock:       {"V5_BLOCK_CODE", "CLOUD_BLOCK_CODE"},
	KindAR:          {"V5_AR_NUMBER", "CLOUD_AR_NUMBER"},
}

// entity is the job store entity whose create job a kind writes.
var entity = map[Kind]string{
	KindReservation: store.EntityReservation,
	KindBlock:       store.EntityBlock,
	KindAR:          store.EntityARAccount,
}

// ParseKind reads a kind from the command line.
func ParseKind(s string) (Kind, error) {
	k := Kind(strings.ToLower(strings.TrimSpace(s)))
	if _, ok := columns[k]; !ok {
		return "", fmt.Errorf("unknown kind %q: reservation, block or ar", s)
	}
	return k, nil
}

// Columns returns the CSV header of a kind.
func Columns(k Kind) []string {
	c := columns[k]
	return []string{c[0], c[1]}
}

// Line is one line of the CSV file.
type Line struct {
	Line      int
	V5, Cloud string
}

// ReadCSV reads the lines of a kind's CSV file (header by name, blank lines skipped).
func ReadCSV(k Kind, r io.Reader) ([]Line, error) {
	cols := Columns(k)
	rows, err := csvin.Read(r, cols)
	if err != nil {
		return nil, err
	}
	out := make([]Line, 0, len(rows))
	for _, row := range rows {
		out = append(out, Line{Line: row.Line, V5: row.Get(cols[0]), Cloud: row.Get(cols[1])})
	}
	if len(out) == 0 {
		return nil, errors.New("no lines after the header")
	}
	return out, nil
}

// Cloud is what Check reads from OPERA Cloud; *ohip.Client on a read-only transport.
type Cloud interface {
	ReservationsByConfirmation(ctx context.Context, confirmation string) ([]ohip.TrackedReservation, error)
	FindBlocks(ctx context.Context, code string) ([]ohip.BlockHit, error)
	FindARAccounts(ctx context.Context, accountNo string) ([]ohip.ARAccount, error)
}

// Status of a line.
type Status string

const (
	Ready   Status = "ready"   // proven; Apply writes it
	Refused Status = "refused" // Problem says why; Apply writes nothing
	Done    Status = "done"    // the store already holds this pair: nothing to write
)

// Result is one checked line. Fields are in sorted key order.
type Result struct {
	CloudID     string `json:"cloudId,omitempty"` // the OPERA Cloud ID the read found
	CloudValue  string `json:"cloudValue"`
	Line        int    `json:"line"`
	Problem     string `json:"problem,omitempty"`
	Status      Status `json:"status"`
	StoreStatus string `json:"storeStatus,omitempty"` // the create job's status before ("" = no job)
	V5ID        string `json:"v5Id,omitempty"`        // the store key: V5 reservation ID, block code, AR number
	V5Value     string `json:"v5Value"`
}

// Input is one check or apply.
type Input struct {
	Kind    Kind
	Lines   []Line
	Extract []v5extract.Reservation // kind reservation: V5 confirmation number -> reservation ID
	Store   *store.Store
	Cloud   Cloud
}

// Check proves every line: read-only (job store and OPERA Cloud GETs). It refuses a V5 or a cloud
// value on two lines, a V5 confirmation number not in the extract or on two of its reservations,
// a record not found in OPERA Cloud (or found twice), one that differs from V5 where the export
// or the extract holds it, a V5 record the store holds done with another cloud ID, and a cloud ID
// the store holds for another V5 record. A record the store holds as failed, waiting or
// unfinished is resolved like one it does not hold (user, 2026-11-13).
func Check(ctx context.Context, in Input) ([]Result, error) {
	if _, ok := columns[in.Kind]; !ok {
		return nil, fmt.Errorf("unknown kind %q", in.Kind)
	}
	if in.Kind == KindReservation && in.Extract == nil {
		return nil, errors.New("kind reservation needs the V5 future reservations extract (Future_Reservation.csv)")
	}
	out := make([]Result, len(in.Lines))
	for i, l := range in.Lines {
		out[i] = Result{Line: l.Line, V5Value: strings.TrimSpace(l.V5), CloudValue: strings.TrimSpace(l.Cloud), Status: Ready}
	}
	offline(in.Kind, out, in.Extract)
	v5 := &v5Facts{st: in.Store}
	for i := range out {
		r := &out[i]
		if r.Status != Ready {
			continue
		}
		if err := checkLine(ctx, in, r, v5); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// refuse marks a line refused with its reason (the first reason stays).
func (r *Result) refuse(format string, args ...any) {
	if r.Status == Refused {
		return
	}
	r.Status, r.Problem = Refused, fmt.Sprintf(format, args...)
}

// offline runs the rules that need neither the store nor the cloud: empty values, a value on two
// lines, and for reservations the V5 confirmation number turned into the reservation ID.
func offline(k Kind, out []Result, extract []v5extract.Reservation) {
	cols := columns[k]
	v5Lines, cloudLines := map[string][]int{}, map[string][]int{}
	for i, r := range out {
		v5Lines[strings.ToUpper(r.V5Value)] = append(v5Lines[strings.ToUpper(r.V5Value)], i)
		cloudLines[strings.ToUpper(r.CloudValue)] = append(cloudLines[strings.ToUpper(r.CloudValue)], i)
	}
	lineNos := func(idx []int) string {
		var s []string
		for _, i := range idx {
			s = append(s, fmt.Sprint(out[i].Line))
		}
		return strings.Join(s, ", ")
	}
	byConf := map[string][]v5extract.Reservation{}
	for _, x := range extract {
		if c := strings.TrimSpace(x.Confirmation); c != "" {
			byConf[c] = append(byConf[c], x)
		}
	}
	for i := range out {
		r := &out[i]
		switch {
		case r.V5Value == "":
			r.refuse("%s is empty", cols[0])
		case r.CloudValue == "":
			r.refuse("%s is empty", cols[1])
		case len(v5Lines[strings.ToUpper(r.V5Value)]) > 1:
			r.refuse("%s %s is on lines %s", cols[0], r.V5Value, lineNos(v5Lines[strings.ToUpper(r.V5Value)]))
		case len(cloudLines[strings.ToUpper(r.CloudValue)]) > 1:
			r.refuse("%s %s is on lines %s", cols[1], r.CloudValue, lineNos(cloudLines[strings.ToUpper(r.CloudValue)]))
		}
		if r.Status != Ready {
			continue
		}
		if k != KindReservation {
			r.V5ID = r.V5Value
			continue
		}
		switch hits := byConf[r.V5Value]; len(hits) {
		case 0:
			r.refuse("V5 confirmation number %s is not in the future reservations extract", r.V5Value)
		case 1:
			r.V5ID = hits[0].ID
		default:
			r.refuse("V5 confirmation number %s is on %d reservations of the extract (lines %d and %d)", r.V5Value, len(hits), hits[0].Line, hits[1].Line)
		}
	}
}

// checkLine reads the record from OPERA Cloud, compares it with V5 and checks the job store.
func checkLine(ctx context.Context, in Input, r *Result, v5 *v5Facts) error {
	var err error
	switch in.Kind {
	case KindReservation:
		err = checkReservation(ctx, in, r)
	case KindBlock:
		err = checkBlock(ctx, in, r, v5)
	case KindAR:
		err = checkAR(ctx, in, r, v5)
	}
	if err != nil || r.Status != Ready {
		return err
	}
	return checkStore(ctx, in, r)
}

func checkReservation(ctx context.Context, in Input, r *Result) error {
	found, err := in.Cloud.ReservationsByConfirmation(ctx, r.CloudValue)
	if err != nil {
		return fmt.Errorf("line %d: read OPERA Cloud reservation %s: %w", r.Line, r.CloudValue, err)
	}
	switch {
	case len(found) == 0:
		r.refuse("OPERA Cloud confirmation number %s is not found in the hotel", r.CloudValue)
		return nil
	case len(found) > 1:
		r.refuse("OPERA Cloud confirmation number %s is on %d reservations", r.CloudValue, len(found))
		return nil
	case found[0].ID == "":
		r.refuse("OPERA Cloud reservation %s: the answer shows no reservation ID", r.CloudValue)
		return nil
	}
	c := found[0]
	r.CloudID = c.ID
	if c.PMSID != "" && c.PMSID != r.V5ID {
		r.refuse("OPERA Cloud reservation %s carries the V5 reservation ID %s, not %s", r.CloudValue, c.PMSID, r.V5ID)
		return nil
	}
	for _, x := range in.Extract {
		if x.ID != r.V5ID {
			continue
		}
		if d := differs("arrival", x.Arrival, c.Arrival); d != "" {
			r.refuse("%s", d)
		} else if d := differs("departure", x.Departure, c.Departure); d != "" {
			r.refuse("%s", d)
		}
		break
	}
	return nil
}

func checkBlock(ctx context.Context, in Input, r *Result, v5 *v5Facts) error {
	found, err := in.Cloud.FindBlocks(ctx, r.CloudValue)
	if err != nil {
		return fmt.Errorf("line %d: read OPERA Cloud block %s: %w", r.Line, r.CloudValue, err)
	}
	switch {
	case len(found) == 0:
		r.refuse("OPERA Cloud block code %s is not found in the hotel", r.CloudValue)
		return nil
	case len(found) > 1:
		r.refuse("OPERA Cloud block code %s is on %d blocks", r.CloudValue, len(found))
		return nil
	case found[0].ID == "" || found[0].ID == "?":
		r.refuse("OPERA Cloud block %s: the answer shows no block ID", r.CloudValue)
		return nil
	}
	b := found[0]
	r.CloudID = b.ID
	start, end, ok, err := v5.blockDates(ctx, r.V5ID)
	if err != nil {
		return fmt.Errorf("line %d: %w", r.Line, err)
	}
	if ok {
		if d := differs("block start", start, b.Start); d != "" {
			r.refuse("%s", d)
		} else if d := differs("block end", end, b.End); d != "" {
			r.refuse("%s", d)
		}
	}
	return nil
}

func checkAR(ctx context.Context, in Input, r *Result, v5 *v5Facts) error {
	found, err := in.Cloud.FindARAccounts(ctx, r.CloudValue)
	if err != nil {
		return fmt.Errorf("line %d: read OPERA Cloud AR account %s: %w", r.Line, r.CloudValue, err)
	}
	switch {
	case len(found) == 0:
		r.refuse("OPERA Cloud AR number %s is not found in the hotel", r.CloudValue)
		return nil
	case len(found) > 1:
		r.refuse("OPERA Cloud AR number %s is on %d AR accounts", r.CloudValue, len(found))
		return nil
	case found[0].ID == "":
		r.refuse("OPERA Cloud AR account %s: the answer shows no account ID", r.CloudValue)
		return nil
	}
	a := found[0]
	r.CloudID = a.ID
	profile, cloudProfile, err := v5.arProfile(ctx, r.V5ID)
	if err != nil {
		return fmt.Errorf("line %d: %w", r.Line, err)
	}
	if cloudProfile != "" && a.ProfileID != cloudProfile {
		owner := "no profile"
		if a.ProfileID != "" {
			owner = "cloud profile " + a.ProfileID
		}
		r.refuse("account's profile differs: V5 AR %s belongs to V5 profile %s (cloud profile %s), OPERA Cloud AR %s to %s",
			r.V5ID, profile, cloudProfile, r.CloudValue, owner)
	}
	return nil
}

// checkStore compares the line with the job store: the V5 record done with another cloud ID or
// the cloud ID held by another V5 record is refused; the same pair already done is Done.
func checkStore(ctx context.Context, in Input, r *Result) error {
	ent := entity[in.Kind]
	j, ok, err := in.Store.Get(ctx, ent, r.V5ID, store.StepCreate)
	if err != nil {
		return err
	}
	if ok {
		r.StoreStatus = string(j.Status)
		if j.Status == store.Done {
			if j.DstID == r.CloudID {
				r.Status, r.Problem = Done, "already in the job store with this cloud ID: nothing to write"
				return nil
			}
			r.refuse("V5 %s is done in the job store with cloud ID %s, not %s", r.V5ID, j.DstID, r.CloudID)
			return nil
		}
	}
	others, err := in.Store.CreatesWithCloudID(ctx, ent, r.CloudID)
	if err != nil {
		return err
	}
	for _, o := range others {
		if o != r.V5ID {
			r.refuse("cloud ID %s is already held by V5 %s in the job store", r.CloudID, o)
			return nil
		}
	}
	return nil
}

// differs names both sides when a V5 date and a cloud date both exist and differ.
func differs(what, v5, cloud string) string {
	v5, cloud = strings.TrimSpace(v5), strings.TrimSpace(cloud)
	if v5 == "" || cloud == "" || v5 == cloud {
		return ""
	}
	return fmt.Sprintf("%s differs: V5 %s, OPERA Cloud %s", what, v5, cloud)
}

// Counts of a check. Fields are in sorted key order.
type Counts struct {
	Done    int `json:"done"`
	Ready   int `json:"ready"`
	Refused int `json:"refused"`
}

// Count counts the results per status.
func Count(rs []Result) Counts {
	var c Counts
	for _, r := range rs {
		switch r.Status {
		case Ready:
			c.Ready++
		case Refused:
			c.Refused++
		case Done:
			c.Done++
		}
	}
	return c
}

// Apply checks the lines again and writes the ready ones in one transaction, also when other
// lines are refused (user, 2026-11-14: the refused ones are fixed and applied later): the create
// job done with the cloud ID and the mark manual; a block's grid and status jobs with it (the
// block was made whole by hand, user 2026-11-14). It needs today's day code (the code of the
// card-number switch); a wrong code reads and writes nothing. The caller holds the run lock (a
// writable store).
func Apply(ctx context.Context, in Input, code string, today time.Time) ([]Result, int, error) {
	if err := config.CheckDayCode(code, today); err != nil {
		return nil, 0, err
	}
	rs, err := Check(ctx, in)
	if err != nil {
		return nil, 0, err
	}
	var recs []store.Manual
	for _, r := range rs {
		if r.Status != Ready {
			continue
		}
		m := store.Manual{Entity: entity[in.Kind], SrcID: r.V5ID, DstID: r.CloudID}
		switch in.Kind {
		case KindReservation, KindAR:
			m.Confirmation = r.CloudValue
		case KindBlock:
			m.Steps = []store.ManualStep{{Step: store.StepBlockGrid, Insert: true}, {Step: store.StepBlockStatus}}
		}
		recs = append(recs, m)
	}
	if len(recs) == 0 {
		return rs, 0, nil
	}
	if err := in.Store.ResolveManual(ctx, recs); err != nil {
		return rs, 0, err
	}
	return rs, len(recs), nil
}
