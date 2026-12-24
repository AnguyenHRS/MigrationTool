package cli

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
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
	"oxi2ohip/internal/v5report"
)

const utilityUsage = "usage: oxi2ohip utility check <kind> <file.csv> | utility post [--dry-run] [--accept-sync-folder] [--restore-store | --new-store <hotel code> | --adopt-store] <kind> <file.csv> | utility compare <kind> <file.csv> <V5 report>  (report: .pdf for the ledgers, the Room Status .txt for room-status and ooo-oos; kinds: room-status, ooo-oos, deposit-ledger, guest-ledger, ar-ledger)"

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
	if len(args) > 0 && args[0] == "compare" {
		return runUtilityCompare(ctx, args[1:], g, stdout, stderr)
	}
	if len(args) == 0 || (args[0] != "check" && args[0] != "post") {
		fmt.Fprintln(stderr, utilityUsage)
		return exitError
	}
	sub := args[0]
	fs := newFlagSet("utility "+sub, g, stderr)
	dryRun := fs.Bool("dry-run", false, "post: write the planned requests instead of posting")
	onlyLines := fs.String("lines", "", "post, ledger kinds: only these CSV line numbers (e.g. 3,5); every other line is left out")
	var sf storeFlags
	addStoreFlags(fs, &sf)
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
	if len(pos) != 2 || fs.NArg() != 0 || (sub == "check" && (*dryRun || *onlyLines != "")) || (sf.any() && (sub != "post" || *dryRun)) {
		fmt.Fprintln(stderr, utilityUsage)
		return exitError
	}
	kind, path := pos[0], pos[1]
	columns, ok := utilityColumns[kind]
	if !ok {
		return fail(fmt.Errorf("unknown kind %q (built so far: room-status, ooo-oos, deposit-ledger, guest-ledger, ar-ledger)", kind))
	}
	selected, err := parseLines(*onlyLines)
	if err != nil {
		return fail(err)
	}
	if selected != nil && kind != utility.KindAR && kind != utility.KindDeposit && kind != utility.KindGuest {
		return fail(fmt.Errorf("--lines is for the ledger kinds (ar-ledger, deposit-ledger, guest-ledger), not %s", kind))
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
	// The same connection pool as post and update (phase 32j); the utilities read and post settings
	// workers records at once (phase 55b), one connection each.
	client, closeIdle, err := connectBreaker(g, !live, calls, nil, settingsWorkers(g), stderr)
	if err != nil {
		return fail(err)
	}
	defer closeIdle()
	var st *store.Store
	var key store.HotelKey
	if live {
		// The hotel's post lock, then the post's store checks (phases 32e, 32m, 32n).
		var release func() error
		if st, key, release, err = openLivePostStore(ctx, g, sf, stderr); err != nil {
			return fail(err)
		}
		defer release()
	} else if st, err = openUtilityStore(g.store, false); err != nil {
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
		if dir, run, err = orchestrator.NewRunFolder(g.runsDir(), time.Now()); err != nil {
			return fail(err)
		}
		// An interrupted post summed up and a used store copied before the run (phase 32n).
		if err := beforeLiveRun(ctx, st, g.runsDir(), run, stderr); err != nil {
			return fail(err)
		}
		calls.start(st, run)
		if err := st.StartPostRun(ctx, key, run, "utility "+kind); err != nil {
			return fail(err)
		}
		// Every accepted write's body kept in audit.db (phase 33b), drained when the run ends.
		defer openAudit(ctx, st, g.store, calls, run, g.mapping, stderr)()
	}
	u := newUtilityKind(kind, rows, set, client, st, stderr, g.settings, false, settingsWorkers(g))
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
	if selected != nil {
		// Only the chosen lines are sent; a chosen line that is not Ready stops everything.
		if rs, err = u.(lineSelector).only(selected); err != nil {
			return fail(err)
		}
	}

	if !live {
		if dir, run, err = orchestrator.NewRunFolder(g.runsDir(), time.Now()); err != nil {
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

// newUtilityKind is the utility of a kind; verify is the comparison with a V5 report (ledgers:
// OPERA Cloud is read for every line and the posting settings are not checked; OO/OS: the cloud
// ranges of the business date are read too).
func newUtilityKind(kind string, rows []csvin.Row, set *mapping.Set, client *ohip.Client, st *store.Store, stderr io.Writer, settings string, verify bool, workers int) utilityKind {
	switch kind {
	case utility.KindOutOfOrder:
		return &oooKind{rows: rows, set: set, client: client, st: st, verify: verify, workers: workers}
	case utility.KindDeposit:
		return &depositKind{rows: rows, set: set, client: client, st: st, stderr: stderr, settings: settings, verify: verify, workers: workers}
	case utility.KindGuest:
		return &guestKind{rows: rows, set: set, client: client, st: st, stderr: stderr, settings: settings, verify: verify, workers: workers}
	case utility.KindAR:
		return &arKind{rows: rows, client: client, st: st, stderr: stderr, settings: settings, verify: verify, workers: workers}
	}
	return &roomStatusKind{rows: rows, set: set, client: client, st: st, workers: workers}
}

// utilityComparison is what `utility compare` prints. The hashes and the time tell later whether
// it still holds: another file, or a posting since, makes it out of date (phase 62b). Fields are
// in sorted key order.
type utilityComparison struct {
	CSVFile    string                 `json:"csvFile"`
	CSVHash    string                 `json:"csvHash"` // SHA-256
	Currencies []string               `json:"currencies,omitempty"`
	Kind       string                 `json:"kind"`
	Out        string                 `json:"out"`    // the run folder
	ReadAt     string                 `json:"readAt"` // UTC, before the first read of OPERA Cloud
	Report     string                 `json:"report"` // the report file
	ReportHash string                 `json:"reportHash"`
	Rows       []utility.CompareRow   `json:"rows"`
	Summary    map[string]int         `json:"summary"`
	Totals     []utility.CompareTotal `json:"totals"`
}

// runUtilityCompare is `utility compare <ledger kind> <csv> <report.pdf>` (phase 16f): it reads
// the V5 report, checks the export as `utility check` does (read-only, OPERA Cloud read for every
// line), and matches each report line with its export line and what OPERA Cloud holds. For a
// ledger it also reads what an earlier run posted that V5 no longer has (phase 62b). It writes
// compare.json and compare.csv in a run folder and exits 1 when a line does not match.
func runUtilityCompare(ctx context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	fail := func(err error) int {
		fmt.Fprintln(stderr, "utility compare:", err)
		return exitError
	}
	fs := newFlagSet("utility compare", g, stderr)
	if err := fs.Parse(args); err != nil {
		return exitError
	}
	pos := fs.Args()
	if len(pos) >= 3 { // flags may also follow the files
		if err := fs.Parse(pos[3:]); err != nil {
			return exitError
		}
		pos = pos[:3]
	}
	if len(pos) != 3 || fs.NArg() != 0 {
		fmt.Fprintln(stderr, utilityUsage)
		return exitError
	}
	kind, path, reportPath := pos[0], pos[1], pos[2]
	rooms := kind == utility.KindOutOfOrder || kind == utility.KindRoomStatus
	if kind != utility.KindAR && kind != utility.KindDeposit && kind != utility.KindGuest && !rooms {
		return fail(fmt.Errorf("unknown kind %q (kinds: room-status, ooo-oos, deposit-ledger, guest-ledger, ar-ledger)", kind))
	}
	// Hashed before they are read: a file saved again meanwhile then counts as changed.
	csvHash, err := utility.FileHash(path)
	if err != nil {
		return fail(err)
	}
	reportHash, err := utility.FileHash(reportPath)
	if err != nil {
		return fail(err)
	}
	// The report first: a report that does not add up, or of another hotel than the export,
	// stops before any OPERA Cloud call.
	var rep *v5report.Report
	var roomLines []v5report.RoomLine
	if rooms {
		if strings.EqualFold(filepath.Ext(reportPath), ".pdf") {
			return fail(errors.New("room status and OO/OS are checked against the Room Status report as delimited data (.txt), not the PDF"))
		}
		roomLines, err = v5report.ReadRoomStatus(reportPath)
	} else {
		rep, err = v5report.Load(kind, reportPath)
	}
	if err != nil {
		return fail(err)
	}
	rows, err := csvin.Load(path, utilityColumns[kind])
	if err != nil {
		return fail(err)
	}
	if rooms {
		if err := sameResort(roomLines, rows); err != nil {
			return fail(err)
		}
	}
	set, err := mapping.Load(g.mapping)
	if err != nil {
		return fail(err)
	}
	readAt := time.Now().UTC().Format(time.RFC3339)
	calls := &callLog{stderr: stderr}
	client, err := connectWith(g, true, calls, stderr)
	if err != nil {
		return fail(err)
	}
	st, err := openUtilityStore(g.store, false)
	if err != nil {
		return fail(err)
	}
	if st != nil {
		defer st.Close()
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Minute)
	defer cancel()
	u := newUtilityKind(kind, rows, set, client, st, stderr, g.settings, true, settingsWorkers(g))
	if _, err := u.check(ctx); err != nil {
		return fail(err)
	}
	in := utility.LeftoverInput{Store: st, Workers: settingsWorkers(g)}
	if st == nil && !rooms {
		fmt.Fprintln(stderr, "no job store: money posted by an earlier run that V5 no longer has cannot be looked up")
	}
	var c utility.Comparison
	var left []utility.Leftover
	switch k := u.(type) {
	case *arKind:
		if left, err = utility.LeftoverAR(ctx, k.lines, in, client); err == nil {
			c, err = utility.CompareAR(rep, k.lines, left...)
		}
	case *depositKind:
		if in.KeyColumn, err = keyColumn(g.settings); err != nil {
			return fail(err)
		}
		if left, err = utility.LeftoverDeposits(ctx, k.lines, in, client); err == nil {
			c, err = utility.CompareDeposits(rep, k.lines, left...)
		}
	case *guestKind:
		if left, err = utility.LeftoverGuest(ctx, k.lines, in, client); err == nil {
			c, err = utility.CompareGuest(rep, k.lines, left...)
		}
	case *roomStatusKind:
		c = utility.CompareRoomStatus(roomLines, k.rs, k.set.File("RoomsMapping"), k.cloud)
	case *oooKind:
		c = utility.CompareOutOfOrder(roomLines, k.lines, k.in)
	}
	if err != nil {
		return fail(err)
	}
	dir, _, err := orchestrator.NewRunFolder(g.runsDir(), time.Now())
	if err != nil {
		return fail(err)
	}
	abs, err := filepath.Abs(reportPath)
	if err != nil {
		abs = reportPath
	}
	csvAbs, err := filepath.Abs(path)
	if err != nil {
		csvAbs = path
	}
	out := utilityComparison{CSVFile: csvAbs, CSVHash: csvHash, Currencies: c.Currencies, Kind: kind, Out: dir, ReadAt: readAt,
		Report: abs, ReportHash: reportHash, Rows: c.Rows, Summary: c.Summary, Totals: c.Totals}
	if out.Rows == nil {
		out.Rows = []utility.CompareRow{}
	}
	if err := writeFileJSON(filepath.Join(dir, "compare.json"), out); err != nil {
		return fail(err)
	}
	if err := writeCompareCSV(filepath.Join(dir, "compare.csv"), c); err != nil {
		return fail(err)
	}
	if err := writeJSON(stdout, out); err != nil {
		return fail(err)
	}
	if c.HasDifferences() {
		return exitProblems
	}
	return exitOK
}

// writeCompareCSV writes the rows of a comparison, then the totals (no names: the reports' names
// are never read).
func writeCompareCSV(path string, c utility.Comparison) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	w := csv.NewWriter(f)
	w.Write([]string{"status", "account", "key", "date", "page", "report", "csv", "cloud", "cloud_id", "csv_lines", "problem"})
	for _, r := range c.Rows {
		var lines []string
		for _, l := range r.Lines {
			lines = append(lines, strconv.Itoa(l))
		}
		page := ""
		if r.Page > 0 {
			page = strconv.Itoa(r.Page)
		}
		w.Write([]string{r.Status, r.Account, r.Key, r.Date, page, r.Report, r.CSV, r.Cloud, r.CloudID, strings.Join(lines, " "), r.Problem})
	}
	for _, t := range c.Totals {
		if t.Label != "" { // room kinds: rooms per status
			w.Write([]string{"STATUS TOTAL", "", t.Label, "", "", t.Report, t.CSV, t.Cloud, "", "", ""})
			continue
		}
		label := "TOTAL"
		if t.Account != "" {
			label = "ACCOUNT TOTAL"
		}
		w.Write([]string{label, t.Account, "", "", "", t.Report, t.CSV, t.Cloud, "", "", "printed " + t.Printed})
	}
	w.Flush()
	if err := w.Error(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// parseLines reads `--lines 3,5` (nil when empty).
func parseLines(s string) (map[int]bool, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	sel := map[int]bool{}
	for _, f := range strings.Split(s, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(f))
		if err != nil || n < 2 {
			return nil, fmt.Errorf("--lines %q: CSV line numbers (2 or more, the header is line 1), separated by commas", s)
		}
		sel[n] = true
	}
	return sel, nil
}

// lineSelector is a ledger kind that can post only some of its lines (`--lines`).
type lineSelector interface {
	only(sel map[int]bool) ([]utility.Result, error)
}

// selectLines leaves out every Ready line that is not chosen (Ignore, "not selected"); a chosen
// line that is missing or not Ready is an error, so nothing is posted.
func selectLines(rows []*utility.Result, sel map[int]bool) error {
	byLine := map[int]*utility.Result{}
	for _, r := range rows {
		byLine[r.Line] = r
	}
	var lines []int
	for n := range sel {
		lines = append(lines, n)
	}
	sort.Ints(lines)
	for _, n := range lines {
		r, ok := byLine[n]
		switch {
		case !ok:
			return fmt.Errorf("line %d is not a line of the file: nothing posted", n)
		case r.Status != utility.Ready:
			p := ""
			if r.Problem != "" {
				p = " (" + r.Problem + ")"
			}
			return fmt.Errorf("line %d is %s%s, not Ready: nothing posted", n, r.Status, p)
		}
	}
	for _, r := range rows {
		if r.Status == utility.Ready && !sel[r.Line] {
			r.Status, r.Severity, r.Problem = utility.Ignore, "warning", "not selected: only lines "+joinInts(lines)+" are posted"
		}
	}
	return nil
}

func joinInts(ns []int) string {
	s := make([]string, len(ns))
	for i, n := range ns {
		s[i] = strconv.Itoa(n)
	}
	return strings.Join(s, ", ")
}

func (k *depositKind) only(sel map[int]bool) ([]utility.Result, error) {
	rows := make([]*utility.Result, len(k.lines))
	for i := range k.lines {
		rows[i] = &k.lines[i].Result
	}
	err := selectLines(rows, sel)
	return utility.DepositResults(k.lines), err
}

func (k *guestKind) only(sel map[int]bool) ([]utility.Result, error) {
	rows := make([]*utility.Result, len(k.lines))
	for i := range k.lines {
		rows[i] = &k.lines[i].Result
	}
	err := selectLines(rows, sel)
	return utility.GuestResults(k.lines), err
}

func (k *arKind) only(sel map[int]bool) ([]utility.Result, error) {
	rows := make([]*utility.Result, len(k.lines))
	for i := range k.lines {
		rows[i] = &k.lines[i].Result
	}
	err := selectLines(rows, sel)
	return utility.ARResults(k.lines), err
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
	workers int // settings workers: records read and posted at once (phase 55b)
	rows    []csvin.Row
	set     *mapping.Set
	client  *ohip.Client
	st      *store.Store
	rs      []utility.Result
	cloud   map[string]ohip.RoomHK // the rooms as read by the check (utility compare)
}

func (k *roomStatusKind) check(ctx context.Context) ([]utility.Result, error) {
	cloud, err := k.client.HousekeepingRooms(ctx)
	if err != nil {
		return nil, err
	}
	k.cloud = cloud
	// A room set by an earlier run (a done job) is never sent again, even when the hotel
	// changed it since: the check then warns with both statuses (phase 62h).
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
	sum, err := utility.PostRoomStatus(ctx, k.client, k.st, k.workers, file, hash, k.rs)
	return sum, k.rs, err
}

// oooKind is the out-of-order / out-of-service utility (phase 16b).
type oooKind struct {
	workers int // settings workers: records read and posted at once (phase 55b)
	rows    []csvin.Row
	set     *mapping.Set
	client  *ohip.Client
	st      *store.Store
	lines   []utility.OOORow
	in      utility.OOOInput // as read by the check (utility compare)
	verify  bool             // a comparison with the V5 report: the business date's ranges are read too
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
	start, end, ok := utility.SpanOf(first)
	if k.verify { // the report is a snapshot of the business date: rooms only on it need their range
		if !ok || in.BusinessDate < start {
			start = in.BusinessDate
		}
		if !ok || in.BusinessDate > end {
			end = in.BusinessDate
		}
		ok = true
	}
	if ok {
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
	k.in = in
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
	sum, err := utility.PostOutOfOrder(ctx, k.client, k.st, k.workers, file, hash, k.lines)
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
	workers  int // settings workers: records read and posted at once (phase 55b)
	rows     []csvin.Row
	set      *mapping.Set
	client   *ohip.Client
	st       *store.Store
	stderr   io.Writer
	settings string // the settings file (cashierId)
	cashier  int
	lines    []utility.DepositRow
	verify   bool // a comparison with the V5 report (utility compare)
}

// check reads the settings' cashier and payment method, the hotel's cashiers, business date and
// payment methods, then each line's reservation.
func (k *depositKind) check(ctx context.Context) ([]utility.Result, error) {
	var setup utility.PostingSetup
	var err error
	if !k.verify { // a comparison posts nothing: no posting settings needed
		if setup, err = loadPostingSetup(ctx, k.client, k.settings, false); err != nil {
			return nil, err
		}
	}
	k.cashier = setup.CashierID
	in := utility.DepositInput{PostingSetup: setup, HotelID: k.client.HotelID(), Store: k.st, Verify: k.verify, Workers: k.workers,
		Log: func(format string, a ...any) { fmt.Fprintf(k.stderr, format+"\n", a...) }}
	if in.KeyColumn, err = keyColumn(k.settings); err != nil {
		return nil, err
	}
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
	sum, err := utility.PostDeposits(ctx, k.client, k.st, k.client.HotelID(), k.cashier, k.workers, file, hash, k.lines)
	return sum, utility.DepositResults(k.lines), err
}

// keyColumn is the setting extractIdColumn (phase 37h): the column whose ID finds a ledger
// line's reservation ("" = Auto = CONFIRMATION_NO, the PMSID).
func keyColumn(settingsPath string) (string, error) {
	s, err := config.LoadSettings(settingsPath)
	if err != nil {
		return "", err
	}
	return s.ExtractIDColumn, nil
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
	cashiers, err := client.GetListOfValuesFor(ctx, "Cashiers", "HotelCode", client.HotelID())
	if err != nil {
		return p, err
	}
	for _, c := range cashiers {
		if id, err := strconv.Atoi(c.Code); err == nil {
			p.Cashiers[id] = c.Description
		}
	}
	// An interface cashier is not attached to a user, so the list above lacks it: look the
	// settings' cashier up by ID (decisions.md 2026-11-30).
	if _, ok := p.Cashiers[p.CashierID]; !ok && p.CashierID != 0 {
		it, found, err := client.GetCashier(ctx, p.CashierID)
		if err != nil {
			return p, err
		}
		if found {
			p.Cashiers[p.CashierID] = it.Description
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
	workers  int // settings workers: records read and posted at once (phase 55b)
	rows     []csvin.Row
	set      *mapping.Set
	client   *ohip.Client
	st       *store.Store
	stderr   io.Writer
	settings string
	setup    utility.PostingSetup
	lines    []utility.GuestRow
	verify   bool
}

// check reads the posting settings and lists and the hotel's rooms (for lines without the ID of
// the key column, phase 37h), then each reservation once.
func (k *guestKind) check(ctx context.Context) ([]utility.Result, error) {
	var err error
	if !k.verify {
		if k.setup, err = loadPostingSetup(ctx, k.client, k.settings, true); err != nil {
			return nil, err
		}
	}
	in := utility.GuestInput{PostingSetup: k.setup, Rooms: k.set.File("RoomsMapping"), CloudRooms: map[string]bool{},
		HotelID: k.client.HotelID(), Store: k.st, Verify: k.verify, Workers: k.workers,
		Log: func(format string, a ...any) { fmt.Fprintf(k.stderr, format+"\n", a...) }}
	if in.KeyColumn, err = keyColumn(k.settings); err != nil {
		return nil, err
	}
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
		body, err := utility.GuestBody(r, k.client.HotelID(), k.setup)
		if err != nil {
			return utility.Summary{}, err
		}
		path := "/csh/v1/hotels/{hotelId}/reservations/" + r.Reservation + "/charges"
		seq++
		name := strings.ReplaceAll(r.Key, "/", "-")
		if err := writeRequest(dir, seq, store.EntityGuestLedger, name, "POST", "postBillingCharges", path, body); err != nil {
			return utility.Summary{}, err
		}
	}
	return utility.GuestSummary(k.lines, true), nil
}

func (k *guestKind) post(ctx context.Context, file, hash string) (utility.Summary, []utility.Result, error) {
	sum, err := utility.PostGuestLedger(ctx, k.client, k.st, k.client.HotelID(), k.setup, k.workers, file, hash, k.lines)
	return sum, utility.GuestResults(k.lines), err
}

// arKind is the AR-ledger utility (phase 16e).
type arKind struct {
	workers  int // settings workers: records read and posted at once (phase 55b)
	rows     []csvin.Row
	client   *ohip.Client
	st       *store.Store
	stderr   io.Writer
	settings string
	setup    utility.PostingSetup
	lines    []utility.ARRow
	verify   bool
}

// check reads the cashier settings and list, then each AR account once and its MIG-AR postings.
func (k *arKind) check(ctx context.Context) ([]utility.Result, error) {
	var err error
	if !k.verify {
		if k.setup, err = loadPostingSetup(ctx, k.client, k.settings, false); err != nil {
			return nil, err
		}
	}
	settings, err := config.LoadSettings(k.settings)
	if err != nil {
		return nil, err
	}
	// arAccounts off: the accounts come from the hotel's list (phase 22d); the others are not migrated.
	in := utility.ARInput{PostingSetup: k.setup, HotelID: k.client.HotelID(), Store: k.st, Verify: k.verify, ListedOnly: !settings.ARAccounts, Workers: k.workers,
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
	sum, err := utility.PostARLedger(ctx, k.client, k.st, k.client.HotelID(), k.setup.CashierID, k.workers, file, hash, k.lines)
	return sum, utility.ARResults(k.lines), err
}

// sameResort refuses a Room Status report of another hotel than the export (RESORT).
func sameResort(report []v5report.RoomLine, rows []csvin.Row) error {
	rep, exp := "", ""
	if len(report) > 0 {
		rep = report[0].Resort
	}
	for _, r := range rows {
		if exp = r.Get("RESORT"); exp != "" {
			break
		}
	}
	if rep != "" && exp != "" && !strings.EqualFold(rep, exp) {
		return fmt.Errorf("the report is of hotel %s, the export of hotel %s", rep, exp)
	}
	return nil
}
