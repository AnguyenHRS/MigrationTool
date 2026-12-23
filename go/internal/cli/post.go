package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"oxi2ohip/internal/exportfile"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"oxi2ohip/internal/audit"
	"oxi2ohip/internal/auth"
	"oxi2ohip/internal/config"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/orchestrator"
	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/preflight"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/tokens"
)

const postUsage = "usage: oxi2ohip post [--dry-run [--sample-requests <n>] | --limit <n>] [--accept-sync-folder] [--restore-store | --new-store <hotel code> | --adopt-store] <folder>"

// runPost handles `post [--dry-run] <folder>`. With --dry-run it plans every request of the
// folder into a run folder next to the job store and prints the summary; exit 1 when
// problems or waiting reservations were found. Without it, it posts (see runLivePost).
func runPost(ctx context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	fset := newFlagSet("post", g, stderr)
	dryRun := fset.Bool("dry-run", false, "write the planned requests instead of posting")
	limit := fset.Int("limit", 0, "post at most n records (files), in plan order; the next run continues")
	sample := fset.Int("sample-requests", 0, "with --dry-run: write at most n request files, taken in turn from each operation (0 = all)")
	var sf storeFlags
	addStoreFlags(fset, &sf)
	if err := fset.Parse(args); err != nil {
		return exitError
	}
	if fset.NArg() == 0 {
		fmt.Fprintln(stderr, postUsage)
		return exitError
	}
	folder := fset.Arg(0)
	if err := fset.Parse(fset.Args()[1:]); err != nil { // flags after the folder
		return exitError
	}
	if fset.NArg() != 0 {
		fmt.Fprintln(stderr, postUsage)
		return exitError
	}
	files, err := xmlFiles(folder, false) // the top level only: subfolders are never posted
	if err != nil {
		fmt.Fprintln(stderr, "post:", err)
		return exitError
	}
	if len(files) == 0 {
		fmt.Fprintf(stderr, "post: no .xml files in %s\n", folder)
		return exitError
	}
	if *limit < 0 || (*limit > 0 && *dryRun) {
		fmt.Fprintln(stderr, "post: --limit takes a number of at least 1, and only for a live post")
		return exitError
	}
	if *sample < 0 || (*sample > 0 && !*dryRun) {
		fmt.Fprintln(stderr, "post: --sample-requests takes a number of at least 1, and only with --dry-run")
		return exitError
	}
	if *dryRun && (sf.acceptSync || sf.restore || sf.newStore != "" || sf.adopt) {
		fmt.Fprintln(stderr, "post: --accept-sync-folder, --restore-store, --new-store and --adopt-store are only for a live post")
		return exitError
	}
	if !*dryRun {
		return runLivePost(ctx, files, *limit, sf, g, stdout, stderr)
	}
	in, err := loadCommonInput(g, firstResort(files), stderr)
	if err != nil {
		fmt.Fprintln(stderr, "post:", err)
		return exitError
	}
	// Before any option is built: every one of them takes the date from in.
	if in.businessDate, err = dryRunBusinessDate(ctx, g, stderr); err != nil {
		fmt.Fprintln(stderr, "post:", err)
		return exitError
	}
	ropt, err := reservationOptions(in, g, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "post:", err)
		return exitError
	}
	// Card numbers are only looked up: the request files keep the {{card:...}} placeholder.
	if _, _, err := withCardNumbers(ctx, &ropt, files, in.settings, nil, stderr); err != nil {
		fmt.Fprintln(stderr, "post:", err)
		return exitError
	}

	// The plan reads the files in several stages: each is parsed once, on every core (phase 29c).
	ctx = oxi.WithParsed(ctx, files, runtime.NumCPU())

	// A dry run reads the job store when there is one and never creates or changes it.
	st, err := store.OpenReadOnly(g.store)
	switch {
	case errors.Is(err, os.ErrNotExist):
		st = nil
	case err != nil:
		fmt.Fprintln(stderr, "post:", err)
		return exitError
	default:
		defer st.Close()
	}

	plan, err := orchestrator.BuildPlan(ctx, files, orchestrator.Options{
		Profile: profileOptions(in), Reservation: ropt, Block: blockOptions(in), Package: packageOptions(in), Rate: rateOptions(in), Restriction: restrictionOptions(in), Workers: in.settings.Workers, Store: st,
		UpdateChanged: in.settings.UpdateChangedRecords, ResendUnchanged: in.settings.ResendUnchangedRecords, CreateEmbedded: in.settings.CreateProfileFromReservationXML,
	})
	if err != nil {
		fmt.Fprintln(stderr, "post:", err)
		return exitError
	}
	summary, err := orchestrator.WriteDryRunSample(plan, g.runsDir(), time.Now(), *sample)
	if err != nil {
		fmt.Fprintln(stderr, "post:", err)
		return exitError
	}
	if err := writeJSON(stdout, summary); err != nil {
		fmt.Fprintln(stderr, "post:", err)
		return exitError
	}
	if summary.Problems.Errors > 0 || len(summary.Waiting) > 0 {
		return exitProblems
	}
	return exitOK
}

// dryRunBusinessDate reads the hotel's business date for the dry run (phase 62d): the post
// moves, turns into day use, leaves out and checks in by it, so a plan without it shows other
// records than the post sends. One GET through the read-only client. A read that fails stops
// the dry run. Without a .env file the dry run stays offline, and says so.
func dryRunBusinessDate(ctx context.Context, g *globals, stderr io.Writer) (string, error) {
	if _, _, err := config.Load(g.env); errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(stderr, "warning: no %s file: no business date read, so the check-in counts and the date rules are not applied\n", g.env)
		return "", nil
	}
	client, err := connectReadOnly(g, stderr) // reports any other .env error
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	return client.GetBusinessDate(ctx)
}

// settingsWorkers is the settings' workers, read before connecting so the connection pool fits
// them (phase 32j). A settings file that does not load gives the default here; the post then
// stops on it with the usual message when it reads its input.
func settingsWorkers(g *globals) int {
	s, err := config.LoadSettings(g.settings)
	if err != nil || s.Workers < 1 {
		return config.DefaultWorkers
	}
	return s.Workers
}

// runLivePost posts the folder's profiles to OPERA Cloud (UAT unless ALLOW_PRODUCTION),
// each with its AR account, then its reservations, resolving codes against the live
// catalogue unless --catalogue is given. It prints the summary; exit 1 when anything failed,
// was invalid, waits or is unfinished.
func runLivePost(ctx context.Context, files []string, limit int, sf storeFlags, g *globals, stdout, stderr io.Writer) int {
	// The run trail (phase 32d): every line of stderr also goes to the run's post.log, the
	// lines before the run folder exists included (held until it is opened).
	trail := orchestrator.NewTrail(nil)
	defer trail.Close()
	stderr = io.MultiWriter(stderr, trail.Writer())
	fail := func(err error) int {
		fmt.Fprintln(stderr, "post:", err)
		return exitError
	}
	// Connect before the store is opened, so a bad .env never creates one; the call log starts
	// writing once the store is there (connect makes no call).
	calls := &callLog{stderr: stderr}
	// The outage breaker (phase 32f) pauses the post's control; one is made when the caller
	// gave none, so the probe below has it before the post starts.
	if orchestrator.ControlFrom(ctx) == nil {
		ctx = orchestrator.WithControl(ctx, orchestrator.NewControl())
	}
	ctrl := orchestrator.ControlFrom(ctx)
	breaker := newPostBreaker(stderr) // off (limit 0) until the settings are read
	client, closeIdle, err := connectBreaker(g, false, calls, breaker, settingsWorkers(g), stderr)
	if err != nil {
		return fail(err)
	}
	// The pool's kept connections close with the run (an app session runs many posts).
	defer closeIdle()
	token, secrets, err := liveTokens(g, stderr)
	if err != nil {
		return fail(err)
	}
	// One post to an OPERA Cloud hotel at a time, from whichever store or folder (phase 32m).
	key := store.HotelKey{Host: client.Host(), Hotel: client.HotelID()}
	releaseHotel, err := store.HotelLock(key)
	if err != nil {
		return fail(err)
	}
	defer releaseHotel()
	// The store's place, condition and identity are checked before anything is written to it
	// (phases 32e, 32m): sync folder, missing or blank store of a hotel that posted, a store
	// other than the hotel's, quick_check.
	st, err := openForPost(ctx, g.store, key, sf, stderr)
	if err != nil {
		return fail(err)
	}
	defer st.Close()
	st.SetSecrets(secrets) // tokens are masked in everything stored
	trail.SetMask(st.Mask) // and in the trail
	// A post killed earlier is summed up first (phase 32d): its results kept in results.jsonl
	// are replayed and its run folder gets the summary it never wrote.
	recovered, err := orchestrator.Recover(ctx, st, g.runsDir())
	if err != nil {
		return fail(fmt.Errorf("recovering an interrupted post: %w", err))
	}
	for _, r := range recovered {
		fmt.Fprintf(stderr, "warning: the post %s was interrupted; its summary is in %s\n", r.Run, r.Dir)
	}
	dir, run, err := orchestrator.NewRunFolder(g.runsDir(), time.Now())
	if err != nil {
		return fail(err)
	}
	// The run folder gets its post.log only once the input is read and the hotel checked (phase
	// 32m, review H4): a post that stops before leaves no trace that reads as post history. Its
	// lines are held until then; they went to stderr anyway.
	trailOpen := false
	defer func() {
		if !trailOpen {
			os.Remove(dir) // only while still empty
		}
	}()
	trail.Line("post %s started: %d files, limit %d", run, len(files), limit)
	calls.start(st, run)
	in, err := onlineInput(ctx, client, g, files, stderr)
	if err != nil {
		return fail(err)
	}
	if in.hotel != client.HotelID() {
		return fail(fmt.Errorf("hotel %q from the export does not match the configured hotel %q", in.hotel, client.HotelID()))
	}
	// Another stamp type than the store's profiles carry would create them all again (phase 48).
	if t := stampType(in.settings); t != "" {
		if why, err := st.StampTypeChange(ctx, "", t); err != nil {
			return fail(err)
		} else if why != "" {
			return fail(fmt.Errorf("setting v5IdKeywordType %s refused: %s", t, why))
		}
	}
	ropt := baseReservationOptions(in)
	// Only cards with a token are kept in the body; the token goes into the request alone.
	ropt.HasToken = func(rid, last4 string) bool { _, ok := token(rid, last4); return ok }
	cardsFrom := time.Now()
	cards, err := postCardNumbers(ctx, &ropt, files, in.settings, stderr)
	if err != nil {
		return fail(err)
	}
	if cards != nil {
		trail.Line("card numbers of %d files read in %s", len(files), time.Since(cardsFrom).Round(time.Millisecond))
	}
	st.SetSecrets(append(secrets, cards.Secrets()...)) // card numbers are masked like tokens
	cardNumber := liveCardNumbers(cards, client.UAT(), in.settings.CardBrands)
	if cards != nil {
		// A card goes as a number only when one can be sent: on UAT, only card types that
		// have a test number, or a masked or partial value (sent as is, decisions.md
		// 2026-11-21); any other card falls back to defaultPaymentMethod.
		ropt.HasCardNumber = func(rid, last4 string) bool { _, ok := cardNumber(rid, last4); return ok }
	}
	if err := trail.Open(dir); err != nil {
		return fail(fmt.Errorf("run trail: %w", err))
	}
	trailOpen = true
	// A result the store refuses after a send is kept here (phase 32c; replayed at start, 32d).
	st.SetResultJournal(filepath.Join(dir, "results.jsonl"), run)
	// A copy of the store just before the run starts, once its input is ready (a post that
	// stops on its input does not rotate a backup out); an empty store has nothing to lose.
	if used, err := st.HasJobs(ctx); err != nil {
		return fail(fmt.Errorf("job store: %w", err))
	} else if used {
		b, err := st.Backup("store-" + run)
		if err != nil {
			return fail(err)
		}
		trail.Line("job store backed up to %s", b)
	}
	// The run's row, the store's ID and the hotel's record naming this store (phase 32m).
	if err := st.StartPostRun(ctx, key, run, "post"); err != nil {
		return fail(err)
	}
	if t := stampType(in.settings); t != "" {
		if err := st.SetStampType(ctx, t); err != nil { // the type this store's profiles carry
			return fail(err)
		}
	}
	// The store's first post records the V5 resort of its export; validate warns when a later
	// one has another (phase 50). The files are read for it only while none is recorded.
	if r, err := st.V5Resort(ctx); err != nil {
		return fail(err)
	} else if r == "" {
		if err := st.NoteV5Resort(ctx, preflight.MostCommonResort(ctx, files)); err != nil {
			return fail(err)
		}
	}
	// Every accepted write's body kept in audit.db (phase 33b); drained when the run returns,
	// Stop and errors included, before the store closes.
	defer openAudit(ctx, st, g.store, calls, run, g.mapping, stderr)()
	// From here on calls failing in a row pause the post; the CLI tries OPERA Cloud again by
	// itself, the app (Manual) waits for Resume or Stop.
	breaker.SetLimit(in.settings.PauseAfterErrors)
	if !ctrl.Manual {
		probeDone := make(chan struct{})
		probed := make(chan struct{})
		go func() {
			defer close(probed)
			probeLoop(ctx, client, breaker, ctrl, probeDone, stderr)
		}()
		defer func() { close(probeDone); <-probed }()
	}

	// Without --verbose the lines go to post.log only (with it, stderr copies them there).
	logf := func(format string, args ...any) {
		if g.verbose {
			fmt.Fprintf(stderr, format+"\n", args...)
		} else {
			trail.Line(format, args...)
		}
	}
	res, err := orchestrator.Post(ctx, files, orchestrator.PostOptions{
		Profile: profileOptions(in), Reservation: ropt, Block: blockOptions(in), Package: packageOptions(in), Rate: rateOptions(in), Token: token, CardNumber: cardNumber,
		Restriction: restrictionOptions(in),
		Workers:     in.settings.Workers, Store: st, Cloud: client,
		MatchFields: in.settings.ProfileMatchFields,
		ARAccounts:  in.settings.ARAccounts, ARType: in.settings.ARAccountType, AddARAddress: in.settings.AddMissingARAddress,
		ARPlaceholderText:     in.settings.MissingARAddressText,
		StampType:             stampType(in.settings),
		CombineShares:         in.settings.CombineShares,
		CheckIn:               in.settings.CheckIn,
		CheckInIgnoreWarnings: in.settings.CheckInIgnoreWarnings,
		ForceAssignRoom:       in.settings.ForceAssignRoom,
		UpdateChanged:         in.settings.UpdateChangedRecords,
		ResendUnchanged:       in.settings.ResendUnchangedRecords,
		CreateEmbedded:        in.settings.CreateProfileFromReservationXML,
		CancellationSync:      in.settings.CancellationSync,
		Log:                   logf,
		Trail:                 trail,
		Limit:                 limit,
		VerifyDelays:          verifyDelays,
	})
	if err != nil {
		return fail(err)
	}
	summary, err := orchestrator.WritePost(res, dir, run)
	if err != nil {
		return fail(err)
	}
	if b, err := json.Marshal(summary); err == nil {
		st.FinishRun(ctx, run, string(b))
	}
	if err := st.Checkpoint(); err != nil {
		fmt.Fprintln(stderr, "warning: job store checkpoint:", err)
	}
	if err := writeJSON(stdout, summary); err != nil {
		return fail(err)
	}
	p, a, r := summary.Profiles, summary.ARAccounts, summary.Reservations
	if summary.Problems.Errors > 0 || p.Failed+p.Invalid+p.Unfinished+a.Failed+a.Unfinished > 0 ||
		r.Failed+r.Invalid+r.Unfinished+r.Waiting+summary.Routing.Failed+summary.Routing.Unfinished > 0 {
		return exitProblems
	}
	if c := summary.RoomRouting; c != nil && c.Failed+c.Unfinished+c.Waiting > 0 {
		return exitProblems
	}
	if s := summary.Shares; s != nil && s.Failed+s.Invalid+s.Unfinished+s.Waiting > 0 {
		return exitProblems
	}
	if b := summary.Blocks; b != nil && b.Failed+b.Invalid+b.Unfinished+b.Waiting > 0 {
		return exitProblems
	}
	if l := summary.BlockLinks; l != nil && l.Failed+l.Unfinished+l.Waiting > 0 {
		return exitProblems
	}
	if c := summary.CheckIns; c != nil && c.Failed+c.Invalid+c.Unfinished+c.Waiting > 0 {
		return exitProblems
	}
	if c := summary.Cancels; c != nil && c.Failed+c.Invalid+c.Unfinished+c.Waiting > 0 {
		return exitProblems
	}
	if s := summary.Stays; s != nil && s.Failed+s.Invalid+s.Unfinished+s.Waiting > 0 {
		return exitProblems
	}
	return exitOK
}

// liveTokens loads the token file for a live post. Without one no card is posted (each is
// reported as a warning by the transformer), never a placeholder.
// The second result is every token of the file, only for masking what the store keeps.
func liveTokens(g *globals, stderr io.Writer) (orchestrator.TokenFunc, []string, error) {
	tf, err := tokens.Load(g.tokens)
	switch {
	case err == nil:
		return func(rid, last4 string) (string, bool) {
			e, ok := tf.Lookup(rid, last4)
			return e.Token.Reveal(), ok
		}, tf.Secrets(), nil
	case errors.Is(err, os.ErrNotExist) && g.tokens == defaultTokens:
		noTokenFile(g, stderr)
		return func(string, string) (string, bool) { return "", false }, nil, nil
	}
	return nil, nil, err
}

// callLog writes each OHIP call of a post to the store's HttpRequest table (metadata only,
// masked) once start has named the store and run. A write gets its row before it is sent
// (HttpResponseCode -1) and is refused when that row cannot be written (phase 32c); a read's
// row is committed in a batch by the store's writer, at the latest when the store closes
// (phase 55c). A failed
// write reaches the store's OnWriteError, which stops a post; here it is reported once.
type callLog struct {
	mu     sync.Mutex
	st     *store.Store
	run    string
	stderr io.Writer
	once   sync.Once

	// The audit copy of accepted writes (phase 33b), set by openAudit for a live post, utility
	// post or update post. auditMu is held for reading while a body is queued, so detaching
	// the writer (before it is drained) waits for the Adds in flight.
	auditMu     sync.RWMutex
	audit       *audit.Writer
	missing     atomic.Int64 // accepted writes without an audit tag (reported once)
	missingOnce sync.Once
}

// setAudit hands the accepted writes to w from now on (nil: no longer).
func (l *callLog) setAudit(w *audit.Writer) {
	l.auditMu.Lock()
	l.audit = w
	l.auditMu.Unlock()
}

// keep queues the audit copy of an answered write: a 2xx only, so a failed try stays in
// HttpRequest alone. Never the body on the wire: the one its wrapper tagged (ohip.AuditTag).
func (l *callLog) keep(id, run string, c ohip.Recorded) {
	if c.Status < 200 || c.Status > 299 {
		return
	}
	// The OAuth token request changes nothing in OPERA (and holds the client secret). It is never
	// kept, even when it carries a write's audit tag: a write that is the run's first call (an
	// update post reads nothing first, phase 55) fetches the token inside its own context.
	if strings.HasSuffix(c.Path, auth.TokenPath) {
		return
	}
	l.auditMu.RLock()
	defer l.auditMu.RUnlock()
	if l.audit == nil {
		return
	}
	if c.Audit == nil {
		l.missing.Add(1)
		l.missingOnce.Do(func() {
			fmt.Fprintf(l.stderr, "warning: audit: a write without a kept body (%s %s)\n", c.Method, c.Path)
		})
		return
	}
	job, _ := store.JobFrom(c.Ctx)
	l.audit.Add(audit.Entry{CallID: id, Run: run, Entity: job.Entity, SrcID: job.SrcID, Step: job.Step,
		Operation: c.Audit.Op, Method: c.Method, Path: c.Path, HTTPStatus: c.Status, DstID: c.Audit.CloudID,
		SentAt: c.Time, Body: c.Audit.Body})
}

func (l *callLog) start(st *store.Store, run string) {
	l.mu.Lock()
	l.st, l.run = st, run
	l.mu.Unlock()
}

func (l *callLog) target() (*store.Store, string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.st, l.run
}

func (l *callLog) call(run string, c ohip.Recorded) store.Call {
	job, _ := store.JobFrom(c.Ctx)
	return store.Call{RunID: run, Job: job, Time: c.Time, Method: c.Method,
		Path: c.Path, Status: c.Status, Duration: c.Duration, Problem: c.Problem}
}

func (l *callLog) warn(err error) {
	if err != nil {
		l.once.Do(func() { fmt.Fprintln(l.stderr, "warning: the call log could not be written:", err) })
	}
}

// Record logs a read once it is answered.
func (l *callLog) Record(c ohip.Recorded) {
	st, run := l.target()
	if st == nil {
		return
	}
	l.warn(st.RecordCall(context.Background(), l.call(run, c)))
}

// Start logs a write before it is sent; the answer is added by the returned finish.
func (l *callLog) Start(c ohip.Recorded) (func(ohip.Recorded), error) {
	st, run := l.target()
	if st == nil {
		return func(ohip.Recorded) {}, nil // before the store is open (token): nothing to log in
	}
	id, err := st.StartCall(context.Background(), l.call(run, c))
	if err != nil {
		l.warn(err)
		return nil, err
	}
	return func(c ohip.Recorded) {
		// Never cancelled: the answer of a sent write is kept.
		l.warn(st.FinishCall(context.Background(), id, l.call(run, c)))
		l.keep(id, run, c)
	}, nil
}

// xmlFiles lists the .xml files under folder, sorted.
// SortFolders are the subfolders an export folder's files are moved into after a post
// (exportfile.SortFolders).
var SortFolders = exportfile.SortFolders

// IsSortFolder tells whether a folder name is one of SortFolders (any case).
func IsSortFolder(name string) bool { return exportfile.IsSortFolder(name) }

// xmlFiles lists the XML files of folder: the ones directly in it, or with subfolders also
// those below (validate and mapping codes with --subfolders). Post reads the top level only, so
// files set aside in a subfolder are never posted (decisions.md 2026-10-23).
func xmlFiles(folder string, subfolders bool) ([]string, error) {
	return filesWithExt(folder, subfolders, ".xml")
}

// filesWithExt lists the files of folder with the extension (any case), as xmlFiles does.
func filesWithExt(folder string, subfolders bool, ext string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(folder, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && path != folder {
			if !subfolders || IsSortFolder(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.IsDir() && strings.EqualFold(filepath.Ext(path), ext) {
			out = append(out, path)
		}
		return nil
	})
	sort.Strings(out)
	return out, err
}

// firstResort is the V5 resort code of the first readable file: the hotel ID fallback when
// there is no .env (a dry run works offline).
func firstResort(files []string) string {
	for _, f := range files {
		if parsed, err := oxi.ParseFile(f); err == nil {
			if r := strings.TrimSpace(fileResort(parsed)); r != "" {
				return r
			}
		}
	}
	return ""
}

// stampType is the keyword type of the V5 ID stamp (setting v5IdKeywordType), "" when off.
func stampType(s config.Settings) string {
	if s.V5IDKeywordType == nil {
		return ""
	}
	return *s.V5IDKeywordType
}
