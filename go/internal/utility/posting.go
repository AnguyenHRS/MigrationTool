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

// earlierDone tells whether an earlier run posted a line (its job is done).
func earlierDone(ctx context.Context, st *store.Store, entity, key, step string) (store.Job, bool) {
	if st == nil {
		return store.Job{}, false
	}
	j, ok, err := st.Get(ctx, entity, key, step)
	return j, err == nil && ok && j.Status == store.Done
}
