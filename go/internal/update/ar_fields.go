package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"oxi2ohip/internal/csvin"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// AR fields of Update missing data (phase 44): the AR type and credit limit of an account
// (44a, putAccount) and AR notes (44b, postAccountComment), from the user's working requests
// (docs/ohip-templates/putAccount.jsonc, postAccountComment.jsonc).
//
// A line names the account by its AR number. The job store gives its account ID when Create AR
// accounts (22d) made it; otherwise OPERA Cloud is searched by number (the profile post's AR step
// keeps no number). The account is read (getAccount) before the body is built: the body takes
// the account number, profile and address from it.

// ARFieldCloud is what the AR fields need from OPERA Cloud (*ohip.Client).
type ARFieldCloud interface {
	FindARAccounts(ctx context.Context, accountNo string) ([]ohip.ARAccount, error)
	GetARAccount(ctx context.Context, accountID string) (json.RawMessage, error)
	UpdateARAccount(ctx context.Context, accountID string, body []byte) error
	ARAccountTypes(ctx context.Context) ([]string, error)
	AddARNote(ctx context.Context, accountID string, body []byte) error
}

const (
	arNumberColumn = "AR_NUMBER"
	arTypeMax      = 20   // ars.json aRAccountType type
	arTitleMax     = 4000 // ars.json commentType commentTitle
)

var arNumberCol = Column{Name: arNumberColumn, Required: true, Aliases: []string{"ACCOUNT_NO", "AR_ACCOUNT_NO"}, Example: "CO001",
	Help: "the AR account number (the V5 number, or the number Create AR accounts gave it in OPERA Cloud)"}

func arFieldClient(cloud any) (ARFieldCloud, error) {
	c, ok := cloud.(ARFieldCloud)
	if !ok {
		return nil, errors.New("the client cannot read or change AR accounts")
	}
	return c, nil
}

// locateARAccount finds the cloud account of an AR number: the job store's account (22d), else
// the one account OPERA Cloud holds with that number. None = the line waits.
func locateARAccount(ctx context.Context, env Env, number string) (string, error) {
	if env.Store != nil {
		id, ok, err := env.Store.DstID(ctx, store.EntityARAccount, number)
		if err != nil {
			return "", err
		}
		if ok && id != "" {
			return id, nil
		}
	}
	c, err := arFieldClient(env.Cloud)
	if err != nil {
		return "", err
	}
	found, err := c.FindARAccounts(ctx, number)
	if err != nil {
		return "", fmt.Errorf("AR account search %s: %v", number, err)
	}
	switch len(found) {
	case 0:
		return "", waitError{"no AR account " + number + " in OPERA Cloud yet: sent once it is created"}
	case 1:
		if found[0].ID == "" {
			return "", fmt.Errorf("AR account %s: OPERA Cloud gave no account ID", number)
		}
		return found[0].ID, nil
	}
	return "", fmt.Errorf("AR number %s is on %d accounts in OPERA Cloud", number, len(found))
}

// readARAccount reads and parses one account.
func readARAccount(ctx context.Context, cloud any, id string) (*transform.CloudARAccount, error) {
	c, err := arFieldClient(cloud)
	if err != nil {
		return nil, err
	}
	raw, err := c.GetARAccount(ctx, id)
	if err != nil {
		return nil, err
	}
	return transform.ParseCloudARAccount(raw)
}

// arTypeData is a parsed AR type line; Account is the account as read by Resolve.
type arTypeData struct {
	Type    string
	Credit  *float64
	Account *transform.CloudARAccount
}

// ARType sets the AR type (and credit limit) of an account (phase 44a). Every account is
// created with the type of setting arAccountType (DFT), so another type held is overwritten:
// the exception to "never overwritten" of phase 24 (decisions.md 2026-11-27). The line is Done
// when the account holds that type (and credit limit). The read-back checks the values the PUT
// does not send (name, contact, email, telephones, payment days) are unchanged.
var ARType = Field{
	Name: "ar-type", Title: "AR type", Group: "AR",
	Entity: store.EntityARAccount, Operation: "putAccount",
	Columns: []Column{
		arNumberCol,
		{Name: "AR_TYPE", Required: true, Aliases: []string{"ACCOUNT_TYPE"}, Example: "COM",
			Help: "the OPERA Cloud AR account type code (at most 20 characters)"},
		{Name: "CREDIT_LIMIT", Example: "1500",
			Help: "the credit limit, a number; empty = the account's own"},
	},
	Parse:   parseARType,
	Locate:  locateARAccount,
	Resolve: resolveARType,
	Read:    readARType,
	Body:    arTypeBody,
	Send: func(ctx context.Context, cloud any, id string, body []byte) error {
		c, err := arFieldClient(cloud)
		if err != nil {
			return err
		}
		return c.UpdateARAccount(ctx, id, body)
	},
}

func parseARType(env Env, row csvin.Row) (Item, string, error) {
	t, cl := strings.ToUpper(strings.TrimSpace(row.Get("AR_TYPE"))), strings.TrimSpace(row.Get("CREDIT_LIMIT"))
	switch {
	case t == "":
		return Item{}, "", errors.New("AR_TYPE is empty")
	case utf8.RuneCountInString(t) > arTypeMax:
		return Item{}, t, fmt.Errorf("AR_TYPE is longer than %d characters", arTypeMax)
	}
	d := arTypeData{Type: t}
	label := t
	if cl != "" {
		v, err := strconv.ParseFloat(cl, 64)
		if err != nil || v < 0 {
			return Item{}, cl, errors.New("CREDIT_LIMIT is not a number of 0 or more")
		}
		d.Credit = &v
		label += " / credit " + strconv.FormatFloat(v, 'f', -1, 64)
	}
	return Item{Key: transform.ARTypeKey(t, d.Credit), Value: label, Label: label, Data: d}, "", nil
}

// resolveARType reads the account the body is built from.
func resolveARType(ctx context.Context, env Env, id string, it Item) (Item, string, error) {
	d, ok := it.Data.(arTypeData)
	if !ok {
		return it, "", errors.New("ar-type: no type on this line")
	}
	if code, err := checkARType(ctx, env.Cloud, d.Type); err != nil {
		return it, code, err
	}
	a, err := readARAccount(ctx, env.Cloud, id)
	if err != nil {
		return it, "", fmt.Errorf("read AR account %s: %v", id, err)
	}
	if _, err := transform.NewARAccountTypeBody(env.HotelID, a, d.Type, d.Credit); err != nil {
		return it, "", err
	}
	d.Account = a
	it.Data = d
	return it, "", nil
}

// checkARType refuses a type the hotel does not have (phase 62e, R-24): OPERA Cloud accepts the
// PUT and keeps the old type, so nothing else would say so.
func checkARType(ctx context.Context, cloud any, t string) (string, error) {
	c, err := arFieldClient(cloud)
	if err != nil {
		return "", err
	}
	types, err := c.ARAccountTypes(ctx)
	if err != nil {
		return "", fmt.Errorf("read the hotel's AR account types: %v; nothing sent", err)
	}
	if !slices.ContainsFunc(types, func(k string) bool { return strings.EqualFold(k, t) }) {
		return t, fmt.Errorf("AR_TYPE %s is not one of the hotel's AR account types (%s)", t, strings.Join(types, ", "))
	}
	return "", nil
}

// keepID names a kept value by its field and a short hash (never its content).
func keepID(field, value string) string {
	sum := sha256.Sum256([]byte(value))
	return field + "#" + hex.EncodeToString(sum[:4])
}

func readARType(ctx context.Context, cloud any, id string) ([]CloudItem, error) {
	a, err := readARAccount(ctx, cloud, id)
	if err != nil {
		return nil, err
	}
	// The type with and without the credit limit (a line may leave the credit limit out); their
	// IDs stay the same when the type changes, so the read-back does not count them as lost.
	out := []CloudItem{{ID: "type", Key: transform.ARTypeKey(a.Type, nil), Value: a.Type}}
	if a.CreditLimit != nil {
		out = append(out, CloudItem{ID: "type+credit", Key: transform.ARTypeKey(a.Type, a.CreditLimit)})
	}
	var fields []string
	for f := range a.Keep {
		fields = append(fields, f)
	}
	sort.Strings(fields)
	for _, f := range fields {
		if v := a.Keep[f]; v != "" {
			out = append(out, CloudItem{ID: keepID(f, v), Key: "keep|" + f + "|" + v})
		}
	}
	return out, nil
}

func arTypeBody(env Env, id string, it Item) (Request, error) {
	d, ok := it.Data.(arTypeData)
	if !ok || d.Account == nil {
		return Request{}, errors.New("ar-type: the account was not read")
	}
	body, err := transform.NewARAccountTypeBody(env.HotelID, d.Account, d.Type, d.Credit)
	if err != nil {
		return Request{}, err
	}
	b, err := json.Marshal(body)
	if err != nil {
		return Request{}, err
	}
	return Request{Method: "PUT", Operation: "putAccount", Path: "/ars/v1/hotels/" + env.HotelID + "/accounts/" + id, Body: b}, nil
}

// arNoteData is a parsed AR note line; Account is the account as read by Resolve.
type arNoteData struct {
	Title, Text string
	Account     *transform.CloudARAccount
}

// ARNote adds one AR note per line (phase 44b). Notes are a list: a line is Done only when the
// account holds an AR_NOTES note with the same title and text; any other note is added.
var ARNote = Field{
	Name: "ar-note", Title: "AR note", Group: "AR",
	Entity: store.EntityARAccount, Operation: "postAccountComment", Guard: true,
	Columns: []Column{
		arNumberCol,
		{Name: "NOTE_TITLE", Example: "Terms", Help: "note title; may be empty"},
		{Name: "NOTES", Required: true, Example: "Statements by e-mail, payment within 30 days", Help: "the note text"},
	},
	Parse:   parseARNote,
	Locate:  locateARAccount,
	Resolve: resolveARNote,
	Read:    readARNotes,
	Body:    arNoteBody,
	Send: func(ctx context.Context, cloud any, id string, body []byte) error {
		c, err := arFieldClient(cloud)
		if err != nil {
			return err
		}
		return c.AddARNote(ctx, id, body)
	},
}

func parseARNote(env Env, row csvin.Row) (Item, string, error) {
	title, text := row.Get("NOTE_TITLE"), row.Get("NOTES")
	switch {
	case strings.TrimSpace(text) == "":
		return Item{}, "", errors.New("NOTES is empty")
	case utf8.RuneCountInString(title) > arTitleMax:
		return Item{}, "", fmt.Errorf("NOTE_TITLE is longer than %d characters", arTitleMax)
	}
	label := transform.ARNoteType
	if title != "" {
		label += " / " + title
	}
	return Item{Key: transform.ARNoteKey(transform.ARNoteType, title, text), Label: label, Data: arNoteData{Title: title, Text: text}}, "", nil
}

func resolveARNote(ctx context.Context, env Env, id string, it Item) (Item, string, error) {
	d, ok := it.Data.(arNoteData)
	if !ok {
		return it, "", errors.New("ar-note: no note on this line")
	}
	a, err := readARAccount(ctx, env.Cloud, id)
	if err != nil {
		return it, "", fmt.Errorf("read AR account %s: %v", id, err)
	}
	if _, err := transform.NewARNoteBody(env.HotelID, id, a, d.Title, d.Text); err != nil {
		return it, "", err
	}
	d.Account = a
	it.Data = d
	return it, "", nil
}

func readARNotes(ctx context.Context, cloud any, id string) ([]CloudItem, error) {
	a, err := readARAccount(ctx, cloud, id)
	if err != nil {
		return nil, err
	}
	var out []CloudItem
	for _, n := range a.Notes {
		out = append(out, CloudItem{ID: n.ID, Key: transform.ARNoteKey(n.Type, n.Title, n.Text)})
	}
	return out, nil
}

func arNoteBody(env Env, id string, it Item) (Request, error) {
	d, ok := it.Data.(arNoteData)
	if !ok || d.Account == nil {
		return Request{}, errors.New("ar-note: the account was not read")
	}
	body, err := transform.NewARNoteBody(env.HotelID, id, d.Account, d.Title, d.Text)
	if err != nil {
		return Request{}, err
	}
	b, err := json.Marshal(body)
	if err != nil {
		return Request{}, err
	}
	return Request{Method: "POST", Operation: "postAccountComment", Path: "/ars/v1/hotels/" + env.HotelID + "/accounts/" + id + "/comments", Body: b}, nil
}
