package utility

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"oxi2ohip/internal/store"
)

// PostingSetup is what every migration posting goes under (settings, Connection screen →
// Migration postings) and the hotel's lists it is checked against.
type PostingSetup struct {
	CashierID       int             // settings cashierId (0 = not set)
	Cashiers        map[int]string  // the hotel's cashiers (getListOfValues Cashiers): ID -> name
	PaymentMethod   string          // settings migrationPaymentMethod: the hotel's deposit-forward method
	CloudMethods    map[string]bool // the hotel's payment methods
	TransactionCode string          // settings migrationTransactionCode: charges (guest ledger)
	CloudCodes      map[string]bool // the hotel's transaction codes
}

// check makes a line that would be posted an error while the settings name no cashier of the
// hotel (OPERA refuses the payment: FOF00094 Invalid Cashier), or no payment method or
// transaction code of the hotel when the line needs one; the message lists the hotel's.
func (p PostingSetup) check(r *Result, needMethod, needCode bool) {
	if _, ok := p.Cashiers[p.CashierID]; !ok || p.CashierID == 0 {
		p.cashierError(r)
		return
	}
	if needMethod && !p.CloudMethods[p.PaymentMethod] {
		what := "settings migrationPaymentMethod is not set"
		if p.PaymentMethod != "" {
			what = fmt.Sprintf("settings migrationPaymentMethod %q is not a payment method of the hotel", p.PaymentMethod)
		}
		errorf(r, p.PaymentMethod, "%s; payment methods: %s", what, strings.Join(sortedKeys(p.CloudMethods), ", "))
		return
	}
	if needCode && !p.CloudCodes[p.TransactionCode] {
		what := "settings migrationTransactionCode is not set"
		if p.TransactionCode != "" {
			what = fmt.Sprintf("settings migrationTransactionCode %q is not a transaction code of the hotel", p.TransactionCode)
		}
		// The hotel has hundreds of codes: the Mapping screen's cloud lists show them.
		errorf(r, p.TransactionCode, "%s (%d codes; see the transaction code list of the Mapping screen)", what, len(p.CloudCodes))
	}
}

func (p PostingSetup) cashierError(r *Result) {
	ids := make([]int, 0, len(p.Cashiers))
	for id := range p.Cashiers {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	var list []string
	for _, id := range ids {
		list = append(list, fmt.Sprintf("%d %s", id, p.Cashiers[id]))
	}
	what := "settings cashierId is not set"
	if p.CashierID != 0 {
		what = fmt.Sprintf("settings cashierId %d is not a cashier of the hotel", p.CashierID)
	}
	errorf(r, "", "%s; cashiers: %s", what, strings.Join(list, ", "))
}

// closeJob marks done the job of a line the check found already posted: inflight after a lost
// answer, or failed (pending again) when the read-back missed a posting that was there (UAT
// 2026-10-26: the reference came back with a trailing space).
func closeJob(ctx context.Context, st *store.Store, entity, key, step, dst string) error {
	j, ok, err := st.Get(ctx, entity, key, step)
	if err != nil || !ok || j.Status == store.Done || j.Status == store.Waiting {
		return err
	}
	if j.Status == store.Failed {
		if j, err = st.Retry(ctx, j); err != nil {
			return err
		}
	}
	if j.Status == store.Pending {
		if j, err = st.Begin(ctx, j); err != nil {
			return err
		}
	}
	_, err = st.Done(ctx, j, dst)
	return err
}

// postedEarlier is the text of a line whose job is done.
const postedEarlier = "posted by an earlier run"

// next is what a ledger line still needs once its offline rules are checked.
type next int

const (
	settled       next = iota // nothing: decided without OPERA Cloud
	lookUp                    // its record is looked up and read; it can become Ready
	compareAmount             // an earlier run posted it: only its amount is read, on the job's record
)

// afterEarlier decides a line by its amount and by whether an earlier run posted it. A posted line
// is Done until its amount is compared, also when V5 has 0 now (left out, zero says why, unless
// OPERA Cloud still has the money). Only the comparison with a V5 report (verify) looks a posted
// line up as any other: it decides by what OPERA Cloud holds and posts nothing.
func afterEarlier(r *Result, posted, verify bool, cents int64, zero string) next {
	compare := posted && !verify
	if compare {
		r.Status, r.Problem = Done, postedEarlier
	}
	if cents == 0 {
		r.Status, r.Severity, r.Problem = Ignore, "warning", zero
	}
	switch {
	case compare:
		return compareAmount
	case cents == 0:
		return settled
	}
	return lookUp
}

// comparePosted compares a line whose money is already in OPERA Cloud with what is there now
// (phase 62a, R-02). It leaves the line as it is when the amounts agree, and makes it an error
// naming both when they differ, or when OPERA Cloud has no posting with the line's reference
// (cloud nil) for a V5 amount. The tool never posts the difference (user, 2026-12-22): the hotel
// corrects it by hand, so nothing here makes a line Ready. since says how the line got there.
func comparePosted(r *Result, since, ref string, v5 int64, cloud *int64) {
	switch {
	case cloud == nil && v5 != 0:
		errorf(r, "", "%s, but OPERA Cloud does not have %s: check it by hand", since, ref)
	case cloud != nil && *cloud != v5:
		errorf(r, "", "%s, but OPERA Cloud has %.2f and V5 has %.2f: correct it in OPERA Cloud by hand", since, float64(*cloud)/100, float64(v5)/100)
	}
}

// earlierDone tells whether an earlier run posted a line (its job is done).
func earlierDone(ctx context.Context, st *store.Store, entity, key, step string) (store.Job, bool) {
	if st == nil {
		return store.Job{}, false
	}
	j, ok, err := st.Get(ctx, entity, key, step)
	return j, err == nil && ok && j.Status == store.Done
}
