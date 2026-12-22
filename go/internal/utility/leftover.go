package utility

import (
	"context"
	"math"
	"strings"
	"time"

	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/v5key"
)

// Phase 62b: the comparison with a V5 report starts from the report and the export, so money an
// earlier run posted that V5 has settled since is in neither. The job store still knows it.

// Leftover is a ledger line an earlier run posted that the export no longer has, or has with 0.
type Leftover struct {
	Account string // AR account number
	Key     string // as the report prints it: the invoice or the confirmation number
	Date    string // AR: post date (ISO) of a line without an invoice number
	Window  string // guest ledger: the folio window
	Cents   int64  // what OPERA Cloud holds, signed as the export
	CloudID string // the cloud reservation or AR account
	Line    int    // its line in the export, with 0 now (0: not in the export)
	// NoKey: Key is the RESV_NAME_ID, the confirmation number is not known. It is another series
	// that overlaps the confirmation numbers, so it is never matched with a report line.
	NoKey bool
	Err   error // OPERA Cloud could not be read
}

// LeftoverInput is what looking up the leftovers needs besides the export's lines.
type LeftoverInput struct {
	KeyColumn string       // setting extractIdColumn (deposit ledger): what the V5 reservation IDs of the job store are
	Store     *store.Store // nil: no job store, so no earlier run
	Workers   int          // cloud records read at once
}

// exportKeys are the job keys of the export's lines: covered lines have an amount, or an error of
// their own, and are compared as they are; the others have 0 now.
type exportKeys struct {
	covered map[string]bool
	zero    map[string]int // key -> line
}

func newExportKeys() exportKeys {
	return exportKeys{covered: map[string]bool{}, zero: map[string]int{}}
}

func (e exportKeys) add(r Result, cents int64) {
	if cents != 0 || r.Status == Error {
		e.covered[r.Key] = true
	} else {
		e.zero[r.Key] = r.Line
	}
}

// LeftoverAR looks up the AR invoices an earlier run posted that V5 no longer has open: the
// MIG-AR old balance on the job's account, its sign included.
func LeftoverAR(ctx context.Context, rows []ARRow, in LeftoverInput, cloud ARCloud) ([]Leftover, error) {
	keys := newExportKeys()
	for _, r := range rows {
		keys.add(r.Result, r.Cents)
	}
	jobs, err := ledgerJobs(ctx, in.Store)
	if err != nil {
		return nil, err
	}
	posted := postedJobs(jobs, store.EntityARLedger, store.StepPosting, keys)
	return readLeftovers(ctx, posted, keys, in.Workers, func(ctx context.Context, account string) (func(string) int64, error) {
		a := &arAccount{account: ohip.ARAccount{ID: account}}
		err := readARPostings(ctx, a, cloud)
		return func(key string) int64 {
			_, inv, _ := strings.Cut(key, "/")
			return a.refs[arRef+inv]
		}, err
	}, func(l *Leftover, key string) {
		l.Account, l.Key, _ = strings.Cut(key, "/")
		l.Date = noInvoiceDate(l.Key)
	})
}

// noInvoiceDate is the post date in the key of a line without an invoice number (noInvoiceKey:
// "NOINV-20260812-2.50CR"), "" for any other invoice.
func noInvoiceDate(inv string) string {
	rest, ok := strings.CutPrefix(inv, "NOINV-")
	if !ok || len(rest) < 8 {
		return ""
	}
	d, err := time.Parse("20060102", rest[:8])
	if err != nil {
		return ""
	}
	return d.Format(time.DateOnly)
}

// LeftoverGuest looks up the folio windows an earlier run posted that V5 no longer has a balance
// for: the MIG-GL posting on the job's reservation, also when the guest has left since.
func LeftoverGuest(ctx context.Context, rows []GuestRow, in LeftoverInput, cloud GuestCloud) ([]Leftover, error) {
	keys := newExportKeys()
	for _, r := range rows {
		keys.add(r.Result, r.Cents)
	}
	jobs, err := ledgerJobs(ctx, in.Store)
	if err != nil {
		return nil, err
	}
	posted := postedJobs(jobs, store.EntityGuestLedger, store.StepPosting, keys)
	return readLeftovers(ctx, posted, keys, in.Workers, func(ctx context.Context, reservation string) (func(string) int64, error) {
		ps, err := cloud.GuestPostings(ctx, reservation, guestRef)
		cents := map[string]int64{}
		for _, p := range ps {
			cents[p.Reference] += signedCents(p)
		}
		return func(key string) int64 { return cents[guestRef+key] }, err
	}, func(l *Leftover, key string) {
		l.Key, l.Window, _ = strings.Cut(key, "/")
	})
}

// signedCents is a guest posting's amount with OPERA's own sign: there is no V5 line left to take
// the sign from. A payment (a credit posted by a version before 2026-12-01) takes money off the
// folio whatever sign it comes back with.
func signedCents(p ohip.Posting) int64 {
	c := int64(math.Round(p.Amount * 100))
	if strings.EqualFold(p.Type, "Payment") && c > 0 {
		return -c
	}
	return c
}

// LeftoverDeposits looks up the deposits an earlier run posted that V5 no longer has: the deposit
// paid on the job's reservation. That is the reservation's total, so a reservation another line of
// the export stands for is left to that line. The job is kept under the RESV_NAME_ID and the
// report prints the confirmation number: it is the V5 ID of the reservation's own create job,
// unless this hotel's reservations are linked by RESV_NAME_ID.
func LeftoverDeposits(ctx context.Context, rows []DepositRow, in LeftoverInput, cloud DepositCloud) ([]Leftover, error) {
	keys := newExportKeys()
	compared := map[string]bool{} // cloud reservations the export's lines stand for
	confirmation := map[string]string{}
	for _, r := range rows {
		keys.add(r.Result, r.Cents)
		confirmation[r.Key] = r.Confirmation
		if r.Cents != 0 && r.Reservation != "" {
			compared[r.Reservation] = true
		}
	}
	jobs, err := ledgerJobs(ctx, in.Store)
	if err != nil {
		return nil, err
	}
	var posted []store.Job
	for _, j := range postedJobs(jobs, store.EntityDeposit, store.StepDeposit, keys) {
		if !compared[j.DstID] {
			posted = append(posted, j)
		}
	}
	if in.KeyColumn != v5key.ResvNameID {
		v5IDs := map[string][]string{} // cloud reservation -> V5 IDs
		for _, j := range jobs {
			if j.Entity == store.EntityReservation && j.Step == store.StepCreate && j.Status == store.Done {
				v5IDs[j.DstID] = append(v5IDs[j.DstID], j.SrcID)
			}
		}
		for _, j := range posted {
			if ids := v5IDs[j.DstID]; confirmation[j.SrcID] == "" && len(ids) == 1 {
				confirmation[j.SrcID] = ids[0]
			}
		}
	}
	return readLeftovers(ctx, posted, keys, in.Workers, func(ctx context.Context, reservation string) (func(string) int64, error) {
		d, err := cloud.DepositState(ctx, reservation)
		return func(string) int64 { return int64(math.Round(d.Paid * 100)) }, err
	}, func(l *Leftover, key string) {
		if l.Key = confirmation[key]; l.Key == "" {
			l.Key, l.NoKey = key, true
		}
	})
}

// ledgerJobs are the jobs of the store (none without a store).
func ledgerJobs(ctx context.Context, st *store.Store) ([]store.Job, error) {
	if st == nil {
		return nil, nil
	}
	return st.Jobs(ctx, time.Time{}, time.Time{})
}

// postedJobs are the lines of a ledger an earlier run posted that the export does not cover.
func postedJobs(jobs []store.Job, entity, step string, keys exportKeys) []store.Job {
	var out []store.Job
	for _, j := range jobs {
		if j.Entity == entity && j.Step == step && j.Status == store.Done && !keys.covered[j.SrcID] {
			out = append(out, j)
		}
	}
	return out
}

// readLeftovers reads what OPERA Cloud holds for the posted lines, each cloud record once: read
// returns the amount per job key, name splits a job key into what the report prints. A line OPERA
// Cloud has nothing of is dropped; one that cannot be read is kept with its error.
func readLeftovers(ctx context.Context, posted []store.Job, keys exportKeys, workers int,
	read func(ctx context.Context, cloudID string) (func(key string) int64, error), name func(l *Leftover, key string)) ([]Leftover, error) {
	idx := make([]int, len(posted))
	for i := range posted {
		idx[i] = i
	}
	groups := groupBy(idx, func(i int) string { return posted[i].DstID })
	all := make([]Leftover, len(posted))
	forEach(ctx, workers, len(groups), func(g int) {
		amount, err := read(ctx, posted[groups[g][0]].DstID)
		for _, i := range groups[g] {
			l := Leftover{CloudID: posted[i].DstID, Line: keys.zero[posted[i].SrcID], Err: err}
			if err == nil {
				l.Cents = amount(posted[i].SrcID)
			}
			name(&l, posted[i].SrcID)
			all[i] = l
		}
	})
	if err := ctx.Err(); err != nil {
		return nil, err // lines left unread must not pass for settled ones
	}
	var out []Leftover
	for _, l := range all {
		if l.Err != nil || l.Cents != 0 {
			out = append(out, l)
		}
	}
	return out, nil
}
