package cli

import (
	"context"
	"fmt"
	"io"
	"sort"
	"time"
)

const arUsage = "usage: oxi2ohip ar accounts [--no <account number>] [--name <account name>]"

// arAccountItem is one line of `ar accounts`. Fields are in sorted key order.
type arAccountItem struct {
	AccountID   string `json:"accountId"`
	AccountName string `json:"accountName"`
	AccountNo   string `json:"accountNo"`
	ProfileID   string `json:"profileId"`
}

// runAR handles `ar accounts` (phase 16e): it lists the hotel's AR accounts from OPERA Cloud with
// the read-only transport, to find the accounts the AR ledger posts on. Exit 1 when none is found.
func runAR(ctx context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "accounts" {
		fmt.Fprintln(stderr, arUsage)
		return exitError
	}
	fs := newFlagSet("ar accounts", g, stderr)
	no := fs.String("no", "", "only this account number")
	name := fs.String("name", "", "only accounts with this name")
	if err := fs.Parse(args[1:]); err != nil {
		return exitError
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, arUsage)
		return exitError
	}
	client, err := connectReadOnly(g, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "ar:", err)
		return exitError
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	accs, err := client.ListARAccounts(ctx, *no, *name)
	if err != nil {
		fmt.Fprintln(stderr, "ar:", err)
		return exitError
	}
	out := make([]arAccountItem, 0, len(accs))
	for _, a := range accs {
		out = append(out, arAccountItem{AccountID: a.ID, AccountName: a.Name, AccountNo: a.AccountNo, ProfileID: a.ProfileID})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AccountNo < out[j].AccountNo })
	if err := writeJSON(stdout, out); err != nil {
		fmt.Fprintln(stderr, "ar:", err)
		return exitError
	}
	if len(out) == 0 {
		return exitProblems
	}
	return exitOK
}
