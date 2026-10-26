package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/csvin"
	"oxi2ohip/internal/jsonout"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/orchestrator"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/utility"
)

const utilityUsage = "usage: oxi2ohip utility check <kind> <file.csv> | utility post [--dry-run] <kind> <file.csv>  (kinds: room-status, ooo-oos, deposit-ledger, guest-ledger, ar-ledger)"

// utilityRun is what `utility post` prints, with --dry-run and without. Fields are in sorted
// key order.
type utilityRun struct {
	Kind    string           `json:"kind"`
	Mode    string           `json:"mode"` // "dry-run" or "post"
	Out     string           `json:"out"`  // the run folder
	Rows    []utility.Result `json:"rows"`
	Run     string           `json:"run"`
	Summary utility.Summary  `json:"summary"`
}

// dryRunRequest is one planned request file, as `post --dry-run` writes them.
type dryRunRequest struct {
	Body      json.RawMessage `json:"body"`
	Method    string          `json:"method"`
	Operation string          `json:"operation"`
	Path      string          `json:"path"`
}

// runUtility handles the CSV utilities (phase 16a: room status; 16b: out of order / service; 16c: deposit ledger; 16d: guest ledger):
//   - `utility check <kind> <csv>`: parse the file and read OPERA Cloud (read-only transport);
//     prints one result per line, exit 1 when a line has an error;
//   - `utility post --dry-run <kind> <csv>`: the same check, then the planned requests in a run
//     folder next to the job store (read-only: no change in the cloud or the store);
//   - `utility post <kind> <csv>`: the same check, then the requests sent and read back, one job
//     per row; exit 1 when a row is invalid or failed.
func runUtility(ctx context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	fail := func(err error) int {
		fmt.Fprintln(stderr, "utility:", err)
		return exitError
	}
	if len(args) == 0 || (args[0] != "check" && args[0] != "post") {
		fmt.Fprintln(stderr, utilityUsage)
		return exitError
	}
	sub := args[0]
	fs := newFlagSet("utility "+sub, g, stderr)
	dryRun := fs.Bool("dry-run", false, "post: write the planned requests instead of posting")
	if err := fs.Parse(args[1:]); err != nil {
		return exitError
	}
	pos := fs.Args()
	if len(pos) >= 2 { // flags may also follow the kind and the file
		if err := fs.Parse(pos[2:]); err != nil {
			return exitError
		}
		pos = pos[:2]
	}
	if len(pos) != 2 || fs.NArg() != 0 || (sub == "check" && *dryRun) {
		fmt.Fprintln(stderr, utilityUsage)
		return exitError
	}
	kind, path := pos[0], pos[1]
	columns, ok := utilityColumns[kind]
	if !ok {
		return fail(fmt.Errorf("unknown kind %q (built so far: room-status, ooo-oos, deposit-ledger, guest-ledger, ar-ledger)", kind))
	}
	rows, err := csvin.Load(path, columns)
	if err != nil {
		return fail(err)
	}
	set, err := mapping.Load(g.mapping)
	if err != nil {
		return fail(err)
	}
	live := sub == "post" && !*dryRun

	calls := &callLog{stderr: stderr}
	client, err := connectWith(g, !live, calls.record, stderr)
	if err != nil {
		return fail(err)
	}
	st, err := openUtilityStore(g.store, live)
	if err != nil {
		return fail(err)
	}
	if st != nil {
		defer st.Close()
	}
	// The deposit ledger reads each reservation (758 lines in the sample: about 1500 reads).
	ctx, cancel := context.WithTimeout(ctx, 60*time.Minute)
	defer cancel()
	// A live post is a run of the job store from its first call, so the HttpRequest rows hold the
	// reads before the post too (a re-run that sends nothing shows its reads only).
	var dir, run string
	if live {
		if dir, run, err = orchestrator.NewRunFolder(filepath.Dir(g.store), time.Now()); err != nil {
			return fail(err)
		}
		calls.start(st, run)
		if err := st.StartRun(ctx, run, "utility "+kind); err != nil {
			return fail(err)
		}
	}
	var u utilityKind = &roomStatusKind{rows: rows, set: set, client: client, st: st}
	switch kind {
	case utility.KindOutOfOrder:
		u = &oooKind{rows: rows, set: set, client: client, st: st}
	case utility.KindDeposit:
		u = &depositKind{rows: rows, set: set, client: client, st: st, stderr: stderr, settings: g.settings}
	case utility.KindGuest:
		u = &guestKind{rows: rows, set: set, client: client, st: st, stderr: stderr, settings: g.settings}
	case utility.KindAR:
		u = &arKind{rows: rows, client: client, st: st, stderr: stderr, settings: g.settings}
	}
	rs, err := u.check(ctx)
	if err != nil {
		return fail(err)
	}
	if sub == "check" {
		if err := writeJSON(stdout, rs); err != nil {
			return fail(err)
		}
		if utility.HasErrors(rs) {
			return exitProblems
		}
		return exitOK
	}

	if !live {
		if dir, run, err = orchestrator.NewRunFolder(filepath.Dir(g.store), time.Now()); err != nil {
			return fail(err)
		}
	}
	out := utilityRun{Kind: kind, Mode: "dry-run", Out: dir, Run: run}
	if live {
		out.Mode = "post"
		hash, err := utility.FileHash(path)
		if err != nil {
			return fail(err)
		}
		abs, err := filepath.Abs(path)
		if err != nil {
			abs = path
		}
		if out.Summary, rs, err = u.post(ctx, abs, hash); err != nil {
			return fail(err)
		}
	} else if out.Summary, err = u.plan(dir); err != nil {
		return fail(err)
	}
	out.Rows = rs
	if err := writeFileJSON(filepath.Join(dir, "summary.json"), out); err != nil {
		return fail(err)
	}
	if live {
		if b, err := json.Marshal(out.Summary); err == nil {
			st.FinishRun(ctx, run, string(b))
		}
	}
	if err := writeJSON(stdout, out); err != nil {
		return fail(err)
	}
	if out.Summary.Invalid > 0 || out.Summary.Failed > 0 || out.Summary.Waiting > 0 {
		return exitProblems
	}
	return exitOK
}

// openUtilityStore opens the job store for a live post; a check or dry run reads it when it
// exists and never creates or changes it (nil: no store yet).
func openUtilityStore(path string, live bool) (*store.Store, error) {
	if live {
		return store.Open(path)
	}
	st, err := store.OpenReadOnly(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return st, err
}

// utilityColumns are the CSV columns each kind needs.
var utilityColumns = map[string][]string{
	utility.KindRoomStatus: utility.RoomStatusColumns,
	utility.KindOutOfOrder: utility.OutOfOrderColumns,
	utility.KindDeposit:    utility.DepositColumns,
	utility.KindGuest:      utility.GuestColumns,
	utility.KindAR:         utility.ARColumns,
}

// utilityKind is one CSV utility: check reads OPERA Cloud (read-only) and decides each line,
// plan writes the requests of a dry run, post sends them and returns the lines' outcomes.
type utilityKind interface {
	check(ctx context.Context) ([]utility.Result, error)
	plan(dir string) (utility.Summary, error)
	post(ctx context.Context, file, hash string) (utility.Summary, []utility.Result, error)
}

// writeRequest writes one planned request file (requests/<seq>-<entity>-<name>.json).
func writeRequest(dir string, seq int, entity, name, method, operation, path string, body []byte) error {
	reqDir := filepath.Join(dir, "requests")
	if err := os.MkdirAll(reqDir, 0o755); err != nil {
		return err
	}
	req := dryRunRequest{Body: body, Method: method, Operation: operation, Path: path}
	return writeFileJSON(filepath.Join(reqDir, fmt.Sprintf("%04d-%s-%s.json", seq, entity, name)), req)
}

// roomStatusKind is the room-status utility (phase 16a).
type roomStatusKind struct {
	rows   []csvin.Row
	set    *mapping.Set
	client *ohip.Client
	st     *store.Store
	rs     []utility.Result
}

func (k *roomStatusKind) check(ctx context.Context) ([]utility.Result, error) {
	cloud, err := k.client.HousekeepingRooms(ctx)
	if err != nil {
		return nil, err
	}
	// A room set by an earlier run (a done job) is never sent again, even when the hotel
	// changed it since.
	var earlier func(room, status string) bool
	if k.st != nil {
		earlier = func(room, status string) bool {
			j, ok, err := k.st.Get(ctx, store.EntityRoomStatus, room, status)
			return err == nil && ok && j.Status == store.Done
		}
	}
	k.rs, err = utility.CheckRoomStatus(k.rows, k.set.File("RoomsMapping"), cloud, earlier)
	return k.rs, err
}

// plan writes one request file per status (requests/<seq>-roomStatus-<status>.json).
func (k *roomStatusKind) plan(dir string) (utility.Summary, error) {
	for i, c := range utility.PlanRoomStatus(k.rs) {
		body, err := ohip.RoomStatusBody(c.Rooms, c.Status)
		if err != nil {
			return utility.Summary{}, err
		}
		if err := writeRequest(dir, i+1, store.EntityRoomStatus, c.Status, "PUT", "putRoomRelatedStatus", "/hsk/v1/hotels/{hotelId}/rooms/status", body); err != nil {
			return utility.Summary{}, err
		}
	}
	return utility.PlanSummary(k.rs), nil
}

func (k *roomStatusKind) post(ctx context.Context, file, hash string) (utility.Summary, []utility.Result, error) {
	sum, err := utility.PostRoomStatus(ctx, k.client, k.st, file, hash, k.rs)
	return sum, k.rs, err
}

// oooKind is the out-of-order / out-of-service utility (phase 16b).
type oooKind struct {
	rows   []csvin.Row
	set    *mapping.Set
	client *ohip.Client
	st     *store.Store
	lines  []utility.OOORow
}

// check reads the business date, the OOO/OOS reasons and the rooms, then the cloud ranges of
// both kinds over the export's dates.
func (k *oooKind) check(ctx context.Context) ([]utility.Result, error) {
	in := utility.OOOInput{Rooms: k.set.File("RoomsMapping"), Reasons: k.set.File(mapping.OutOfOrderReasonFile),
		CloudRooms: map[string]bool{}, CloudReasons: map[string]bool{}}
	var err error
	if in.BusinessDate, err = k.client.GetBusinessDate(ctx); err != nil {
		return nil, err
	}
	reasons, err := k.client.GetListOfValues(ctx, "OOSReasonsConfig")
	if err != nil {
		return nil, err
	}
	for _, r := range reasons {
		in.CloudReasons[r.Code] = true
	}
	rooms, err := k.client.HousekeepingRooms(ctx)
	if err != nil {
		return nil, err
	}
	for r := range rooms {
		in.CloudRooms[r] = true
	}
	if k.st != nil {
		in.Earlier = func(key, kind string) bool {
			j, ok, err := k.st.Get(ctx, store.EntityOutOfOrder, key, kind)
			return err == nil && ok && j.Status == store.Done
		}
	}
	// A first pass gives the dates to read; the second compares with the cloud ranges.
	first, err := utility.CheckOutOfOrder(k.rows, in)
	if err != nil {
		return nil, err
	}
	if start, end, ok := utility.SpanOf(first); ok {
		for _, kind := range []string{"OO", "OS"} {
			ranges, err := k.client.OutOfOrderRanges(ctx, kind, start, end)
			if err != nil {
				return nil, err
			}
			in.Ranges = append(in.Ranges, ranges...)
		}
	}
	if k.lines, err = utility.CheckOutOfOrder(k.rows, in); err != nil {
		return nil, err
	}
	return utility.Results(k.lines), nil
}

// plan writes one request file per call (requests/<seq>-outOfOrder-<kind>-<start>.json).
func (k *oooKind) plan(dir string) (utility.Summary, error) {
	for i, c := range utility.PlanOutOfOrder(k.lines) {
		body, err := ohip.OutOfOrderBody(c.Rooms, c.Reason, c.ReturnStatus, c.Start, c.End, c.Remarks)
		if err != nil {
			return utility.Summary{}, err
		}
		op, path := "postOutOfOrderRooms", "/hsk/v1/hotels/{hotelId}/rooms/outOfOrderRooms"
		if c.Kind == "OS" {
			op, path = "postOutOfServiceRooms", "/hsk/v1/hotels/{hotelId}/rooms/outOfServiceRooms"
		}
		if err := writeRequest(dir, i+1, store.EntityOutOfOrder, c.Kind+"-"+c.Start, "POST", op, path, body); err != nil {
			return utility.Summary{}, err
		}
	}
	return utility.PlanSummary(utility.Results(k.lines)), nil
}

func (k *oooKind) post(ctx context.Context, file, hash string) (utility.Summary, []utility.Result, error) {
	sum, err := utility.PostOutOfOrder(ctx, k.client, k.st, file, hash, k.lines)
	return sum, utility.Results(k.lines), err
}

func writeFileJSON(path string, v any) error {
	b, err := jsonout.Marshal(v)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

// depositKind is the deposit-ledger utility (phase 16c).
type depositKind struct {
	rows     []csvin.Row
	set      *mapping.Set
	client   *ohip.Client
	st       *store.Store
	stderr   io.Writer
	settings string // the settings file (cashierId)
	cashier  int
	lines    []utility.DepositRow
}

// check reads the settings' cashier and payment method, the hotel's cashiers, business date and
// payment methods, then each line's reservation.
func (k *depositKind) check(ctx context.Context) ([]utility.Result, error) {
	setup, err := loadPostingSetup(ctx, k.client, k.settings, false)
	if err != nil {
		return nil, err
	}
	k.cashier = setup.CashierID
	in := utility.DepositInput{PostingSetup: setup, HotelID: k.client.HotelID(), Store: k.st,
		Log: func(format string, a ...any) { fmt.Fprintf(k.stderr, format+"\n", a...) }}
	if in.BusinessDate, err = k.client.GetBusinessDate(ctx); err != nil {
		return nil, err
	}
	if k.lines, err = utility.CheckDeposits(ctx, k.rows, in, k.client); err != nil {
		return nil, err
	}
	return utility.DepositResults(k.lines), nil
}

// plan writes one request file per deposit (requests/<seq>-deposit-<V5 reservation>.json).
func (k *depositKind) plan(dir string) (utility.Summary, error) {
	seq := 0
	for _, r := range k.lines {
		if r.Status != utility.Ready {
			continue
		}
		body, err := ohip.DepositBody(k.client.HotelID(), r.Reservation, k.cashier, r.Method, float64(r.Cents)/100, r.Currency, r.Reference, r.Remark)
		if err != nil {
			return utility.Summary{}, err
		}
		seq++
		if err := writeRequest(dir, seq, store.EntityDeposit, r.Key, "POST", "postDepositPayment", "/csh/v1/hotels/{hotelId}/reservations/"+r.Reservation+"/depositPayments", body); err != nil {
			return utility.Summary{}, err
		}
	}
	return utility.DepositSummary(k.lines, true), nil
}

func (k *depositKind) post(ctx context.Context, file, hash string) (utility.Summary, []utility.Result, error) {
	sum, err := utility.PostDeposits(ctx, k.client, k.st, k.client.HotelID(), k.cashier, file, hash, k.lines)
	return sum, utility.DepositResults(k.lines), err
}

// loadPostingSetup reads the settings every migration posting uses (cashier, payment method,
// with codes the transaction code) and the hotel's lists they are checked against.
func loadPostingSetup(ctx context.Context, client *ohip.Client, settingsPath string, codes bool) (utility.PostingSetup, error) {
	p := utility.PostingSetup{Cashiers: map[int]string{}, CloudMethods: map[string]bool{}, CloudCodes: map[string]bool{}}
	settings, err := config.LoadSettings(settingsPath)
	if err != nil {
		return p, err
	}
	if settings.CashierID != nil {
		p.CashierID = *settings.CashierID
	}
	if settings.MigrationPaymentMethod != nil {
		p.PaymentMethod = *settings.MigrationPaymentMethod
	}
	if settings.MigrationTransactionCode != nil {
		p.TransactionCode = *settings.MigrationTransactionCode
	}
	cashiers, err := client.GetListOfValues(ctx, "Cashiers")
	if err != nil {
		return p, err
	}
	for _, c := range cashiers {
		if id, err := strconv.Atoi(c.Code); err == nil {
			p.Cashiers[id] = c.Description
		}
	}
	methods, err := client.GetHotelLOV(ctx, "getPaymentMethodsLOV")
	if err != nil {
		return p, err
	}
	for _, m := range methods {
		p.CloudMethods[m.Code] = true
	}
	if codes {
		list, err := client.GetHotelLOV(ctx, "getTransactionCodesLOV")
		if err != nil {
			return p, err
		}
		for _, c := range list {
			p.CloudCodes[c.Code] = true
		}
	}
	return p, nil
}

// guestKind is the guest-ledger utility (phase 16d).
type guestKind struct {
	rows     []csvin.Row
	set      *mapping.Set
	client   *ohip.Client
	st       *store.Store
	stderr   io.Writer
	settings string
	setup    utility.PostingSetup
	lines    []utility.GuestRow
}

// check reads the posting settings and lists and the hotel's rooms (for lines without
// RESV_NAME_ID), then each reservation once.
func (k *guestKind) check(ctx context.Context) ([]utility.Result, error) {
	var err error
	if k.setup, err = loadPostingSetup(ctx, k.client, k.settings, true); err != nil {
		return nil, err
	}
	in := utility.GuestInput{PostingSetup: k.setup, Rooms: k.set.File("RoomsMapping"), CloudRooms: map[string]bool{},
		HotelID: k.client.HotelID(), Store: k.st,
		Log: func(format string, a ...any) { fmt.Fprintf(k.stderr, format+"\n", a...) }}
	rooms, err := k.client.HousekeepingRooms(ctx)
	if err != nil {
		return nil, err
	}
	for r := range rooms {
		in.CloudRooms[r] = true
	}
	if k.lines, err = utility.CheckGuestLedger(ctx, k.rows, in, k.client); err != nil {
		return nil, err
	}
	return utility.GuestResults(k.lines), nil
}

// plan writes one request file per line (requests/<seq>-guestLedger-<confirmation>-<window>.json).
func (k *guestKind) plan(dir string) (utility.Summary, error) {
	seq := 0
	for _, r := range k.lines {
		if r.Status != utility.Ready {
			continue
		}
		op, body, err := utility.GuestBody(r, k.client.HotelID(), k.setup)
		if err != nil {
			return utility.Summary{}, err
		}
		path := "/csh/v1/hotels/{hotelId}/reservations/" + r.Reservation + "/charges"
		if op == "postBillingPayment" {
			path = "/csh/v1/hotels/{hotelId}/reservations/" + r.Reservation + "/payments"
		}
		seq++
		name := strings.ReplaceAll(r.Key, "/", "-")
		if err := writeRequest(dir, seq, store.EntityGuestLedger, name, "POST", op, path, body); err != nil {
			return utility.Summary{}, err
		}
	}
	return utility.GuestSummary(k.lines, true), nil
}

func (k *guestKind) post(ctx context.Context, file, hash string) (utility.Summary, []utility.Result, error) {
	sum, err := utility.PostGuestLedger(ctx, k.client, k.st, k.client.HotelID(), k.setup, file, hash, k.lines)
	return sum, utility.GuestResults(k.lines), err
}

// arKind is the AR-ledger utility (phase 16e).
type arKind struct {
	rows     []csvin.Row
	client   *ohip.Client
	st       *store.Store
	stderr   io.Writer
	settings string
	setup    utility.PostingSetup
	lines    []utility.ARRow
}

// check reads the cashier settings and list, then each AR account once and its MIG-AR postings.
func (k *arKind) check(ctx context.Context) ([]utility.Result, error) {
	var err error
	if k.setup, err = loadPostingSetup(ctx, k.client, k.settings, false); err != nil {
		return nil, err
	}
	in := utility.ARInput{PostingSetup: k.setup, HotelID: k.client.HotelID(), Store: k.st,
		Log: func(format string, a ...any) { fmt.Fprintf(k.stderr, format+"\n", a...) }}
	if k.lines, err = utility.CheckARLedger(ctx, k.rows, in, k.client); err != nil {
		return nil, err
	}
	return utility.ARResults(k.lines), nil
}

// plan writes one request file per line (requests/<seq>-arLedger-<account>-<invoice>.json).
func (k *arKind) plan(dir string) (utility.Summary, error) {
	seq := 0
	for _, r := range k.lines {
		if r.Status != utility.Ready {
			continue
		}
		body, err := utility.ARBody(r, k.client.HotelID(), k.setup.CashierID)
		if err != nil {
			return utility.Summary{}, err
		}
		seq++
		name := strings.ReplaceAll(r.Key, "/", "-")
		if err := writeRequest(dir, seq, store.EntityARLedger, name, "POST", "postAROldBalances", "/ars/v1/oldBalances", body); err != nil {
			return utility.Summary{}, err
		}
	}
	return utility.ARSummary(k.lines, true), nil
}

func (k *arKind) post(ctx context.Context, file, hash string) (utility.Summary, []utility.Result, error) {
	sum, err := utility.PostARLedger(ctx, k.client, k.st, k.client.HotelID(), k.setup.CashierID, file, hash, k.lines)
	return sum, utility.ARResults(k.lines), err
}
