// Package ui is the back end of the desktop app (phase 9): the methods the five screens call.
// It runs the same commands as the CLI (internal/cli), so the app and the command line never
// drift, and it never hands a secret, a token or a request body to the screen: .env values
// stay write-only (config.EnvStatus), and the log is the CLI's verbose lines (IDs, outcomes).
package ui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	stdlog "log"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/cli"
	"oxi2ohip/internal/config"
	"oxi2ohip/internal/fsutil"
	"oxi2ohip/internal/mapping"
	"oxi2ohip/internal/oxi"
	"oxi2ohip/internal/preflight"
	"oxi2ohip/internal/progress"
	"oxi2ohip/internal/store"
)

// Paths are the files and folders the commands use (the CLI's global flags).
type Paths struct {
	Catalogue string `json:"catalogue"` // snapshot folder for offline checks; "" = none
	Env       string `json:"env"`
	Mapping   string `json:"mapping"`
	Settings  string `json:"settings"`
	Store     string `json:"store"`
	Tokens    string `json:"tokens"`
}

// Result is the outcome of one command: its exit code, its JSON output (or text) and the
// lines it wrote to stderr.
type Result struct {
	ExitCode int             `json:"exitCode"`
	Log      []string        `json:"log"`
	Output   json.RawMessage `json:"output,omitempty"` // stdout when it is JSON
	Text     string          `json:"text,omitempty"`   // stdout otherwise
	// Files is each file's outcome of an online validate (Ready, Failed, Ignore; the paths
	// with forward slashes); empty when an error names no file, so nothing can be sorted.
	Files map[string]string `json:"files,omitempty"`
}

// PostChoice is what the Post screen sets for one run (the dry run and the live post).
type PostChoice struct {
	// CancellationSync cancels in OPERA Cloud the reservations cancelled in V5, creating them
	// first when the cloud lacks them (decisions.md 2026-10-24).
	CancellationSync bool `json:"cancellationSync"`
	// ARAccounts creates the AR account of each profile that has an AR number (setting
	// arAccounts; the screens start with it on, as the settings default, phase 20x).
	ARAccounts    bool `json:"arAccounts"`
	CheckIn       bool `json:"checkIn"`
	CombineShares bool `json:"combineShares"`
}

// Gate tells the Post screen whether a live post of a folder is allowed: only after a clean
// online validate and a clean dry run of the same files, mapping, settings and .env. Clean
// means every file of the folder is Ready (the Failed and Ignore ones moved out), or forced:
// the user keeps them in the post, whose own checks still refuse each invalid record.
type Gate struct {
	DryRun    bool   `json:"dryRun"`
	Files     int    `json:"files"`  // XML files in the folder now (top level, what post reads)
	Forced    bool   `json:"forced"` // validated with Failed or Ignore files kept in the folder
	Reason    string `json:"reason"` // why not, "" when allowed
	Validated bool   `json:"validated"`
	// Store is the kind of job store problem behind Reason (storeSync, storeMissing or
	// storeCorrupt, phase 32e; storeOther, phase 32m); Backup the newest backup's name, "" when there is none.
	Store  string `json:"store,omitempty"`
	Backup string `json:"backup,omitempty"`
}

// App holds the app state. Its exported methods are bound to the front end.
type App struct {
	root  string // working folder (the repository or the install folder)
	paths Paths

	// Injected by main (Wails runtime); tests set their own.
	Emit         func(event string, data any)
	PickFolder   func(title, start string) (string, error)
	PickSaveFile func(title, dir, name, kind string) (string, error) // kind "excel" (a workbook) or "csv"
	PickOpenFile func(title, dir, kind string) (string, error)       // kind "excel", "db", "csv", "pdf", "txt", "extract" or "avail"
	run          func(ctx context.Context, args []string, stdout, stderr io.Writer) int
	// Quit closes the app (runtime.Quit); CloseAfterPost calls it once the post has drained.
	Quit func()

	mu     sync.Mutex
	busy   bool
	cancel context.CancelFunc
	// busyWhat is the command that holds busy, for the app log when another one is refused.
	busyWhat string
	// round is the Step 5 post from its start until the page has sorted its files
	// (PostFinished); closing is set once the user chose to close after it, quitting once the
	// app quits (closepost.go).
	round    *postRound
	closing  bool
	quitting bool
	// checkCancel stops a whole Validate, which may run two commands (lists, then the check):
	// between them cancel is nil, so a Stop pressed then would be lost without it.
	checkCancel context.CancelFunc
	// cards: the card cache between the two parts of one Check (phase 56b, checkcards.go).
	cards        *checkCards
	exportFolder string          // the export folder last chosen (saved, see uiState)
	subfolders   map[string]bool // screen -> "Include subfolders" (saved)
	// codes keeps the last read of an export's V5 codes for the Mapping screen, so its calls
	// around one "Map codes" click do not read every file again (cli.CodesCache).
	codes     cli.CodesCache
	validated map[string]string // folder -> fingerprint of the last clean online validate
	dryRun    map[string]string // folder -> fingerprint of the last clean dry run
	// mapChecked: folder -> fingerprint at its last mapping check without an error (phase 23e);
	// Step 3 keeps that check while the files and the mapping are unchanged.
	mapChecked map[string]string
	dryCancel  map[string]bool // folder -> the cancellationSync choice of that dry run
	// dryChoice: folder -> every choice of that dry run (phase 20x): Step 5 shows the ticks
	// again after a restart, and the live post is refused when a choice that changes the plan
	// (Cancel reservations, Combine shares) differs. A state saved before 20x has dryCancel only.
	dryChoice    map[string]PostChoice
	forced       map[string]bool   // folder -> that validate kept Failed or Ignore files (Gate.Forced)
	dryOut       map[string]string // folder -> run folder of its last dry run (Step 5 totals)
	lastPost     map[string]string // folder -> run folder of its last post from Step 5
	post         *postCtl          // the Step 5 post running now (post.go)
	guard        storeGuardState   // the job store checks of Step 5 (storeguard.go)
	storeMoveErr string            // why the hotel's store could not move from runs/ to store/ (phase 34a)
	utilityFiles map[string]string // utility kind -> CSV file last chosen (saved)
	reportFiles  map[string]string // ledger kind -> V5 report PDF last chosen (saved)
	// utility kind -> "<file>|<hash>" of its last check with no error (utility.go)
	utilityChecked map[string]string
	// updateReady: per Update OPERA Cloud action, the input its last check found something to
	// send for ("" for the job store, else "<file>|<hash>"; phase 22c). The post stays closed
	// until then and closes again after a post.
	updateReady map[string]string
	// ledger kind -> its CSV file's Waiting lines from the last check or post (saved, phase 20e)
	utilityWaiting map[string]waitingFile
	recheck        map[string]recheckGate // ledger kind -> the last "check the waiting lines again"

	// Hotel workspaces (hotels.go). Before SetupHotels (and in the tests of the screens) the
	// app works on the paths of the working folder, as before 20b.
	hotelsOn bool
	hotel    *Hotel // the selected hotel; nil = none
	switches int    // bumped on every hotel switch, so a result is never filed under the next hotel

	ai   aiState // the AI assistant (ai.go)
	mode string  // "" or ModeAssistant (the assistant's own window)

	hashes hashCache // the fingerprint's file hashes (hashcache.go)
}

// sharedMapping is the repository's shared mapping folder, which the editor never writes
// (hard rule 8); the hotel works on a copy (e.g. runs/mapping-uat-HRSSG).
const sharedMapping = "mapping"

// New returns the app for a working folder with the CLI's default paths.
func New(root string) *App {
	a := &App{
		root: root,
		paths: Paths{Env: ".env", Settings: "settings.json", Mapping: "mapping", Store: "runs/store.db",
			Tokens: "tokens.csv"},
		run:        cli.Run,
		Emit:       func(string, any) {},
		validated:  map[string]string{},
		mapChecked: map[string]string{},
		dryRun:     map[string]string{},
		dryCancel:  map[string]bool{},
		dryChoice:  map[string]PostChoice{},
		forced:     map[string]bool{},
		dryOut:     map[string]string{},
		lastPost:   map[string]string{},
	}
	a.loadState()
	return a
}

// uiState is what the app remembers between starts: the export folder and the paths (paths
// only: the .env file's location, never its values). Fields are in sorted key order.
type uiState struct {
	ExportFolder string            `json:"exportFolder"`
	Paths        *Paths            `json:"paths,omitempty"`
	Subfolders   map[string]bool   `json:"subfolders,omitempty"` // screen -> "Include subfolders"
	AI           *AISettings       `json:"ai,omitempty"`
	Reports      map[string]string `json:"reports,omitempty"` // ledger kind -> V5 report PDF
	Utility      map[string]string `json:"utility,omitempty"` // utility kind -> CSV file
	// The old screens' keys (group, newLayout, layout) went with them in phase 20i; an older
	// file that still holds them loads as before (unknown keys are ignored).
}

// statePath is runs/oxi2ohip-ui.json under the working folder (gitignored with runs/).
func (a *App) statePath() string { return filepath.Join(a.root, "runs", "oxi2ohip-ui.json") }

// loadState restores the remembered folder and paths; a missing or broken file leaves the
// defaults. A catalogue path that no longer holds a snapshot is dropped (it would stop validate).
func (a *App) loadState() {
	raw, err := os.ReadFile(a.statePath())
	if err != nil {
		return
	}
	var s uiState
	if json.Unmarshal(raw, &s) != nil {
		return
	}
	a.exportFolder = s.ExportFolder
	a.subfolders = s.Subfolders
	a.utilityFiles, a.reportFiles = s.Utility, s.Reports
	if s.AI != nil {
		a.ai.settings = *s.AI
	}
	if s.Paths != nil {
		a.paths = *s.Paths
		if a.paths.Catalogue != "" && !isSnapshot(a.abs(a.paths.Catalogue)) {
			a.paths.Catalogue = ""
		}
	}
}

// saveState writes the remembered folder and paths; the caller holds a.mu. With hotel
// workspaces it writes the app-wide and the hotel's state files instead (hotels.go).
func (a *App) saveState() error {
	if a.hotelsOn {
		return a.saveHotelsState()
	}
	p := a.paths
	ai := a.ai.settings
	raw, err := json.MarshalIndent(uiState{ExportFolder: a.exportFolder, Paths: &p, Subfolders: a.subfolders, AI: &ai,
		Reports: a.reportFiles, Utility: a.utilityFiles}, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteAtomic(a.statePath(), append(raw, '\n'), 0o644)
}

// ExportFolder is the export folder last chosen (remembered between starts).
func (a *App) ExportFolder() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.exportFolder
}

// Subfolders tells whether a screen ("validate", "validateMapping", "mapping") includes
// subfolders (remembered between starts; off by default).
func (a *App) Subfolders(screen string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.subfolders[screen]
}

// The app always updates the records already in OPERA Cloud whose export changed (the setting
// updateChangedRecords is on in every run it starts; decisions.md 2026-11-18). There is no
// switch, and no files are set aside into UPDATE.

// SetSubfolders remembers a screen's "Include subfolders" box.
func (a *App) SetSubfolders(screen string, on bool) error {
	if err := a.licensed(); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.subfolders == nil {
		a.subfolders = map[string]bool{}
	}
	a.subfolders[screen] = on
	return a.saveState()
}

// SetExportFolder remembers the export folder the screens share. A folder outside the hotel
// folder is refused and not saved (phase 20v).
func (a *App) SetExportFolder(folder string) error {
	if err := a.licensed(); err != nil {
		return err
	}
	if err := a.checkExportFolder(folder); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.exportFolder != strings.TrimSpace(folder) {
		a.dropCheckCards() // another folder: no cards of the old one are kept
	}
	a.exportFolder = strings.TrimSpace(folder)
	return a.saveState()
}

// Paths returns the current paths.
func (a *App) Paths() Paths {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.paths
}

var errPathsFixed = errors.New("the paths are fixed by the hotel folder; switch hotels on Home")

// pathsFixed tells whether the paths come from the hotel folder (hotel workspaces on).
func (a *App) pathsFixed() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.hotelsOn
}

// setPaths changes the paths of the working folder (no hotel workspaces: the tests). A catalogue
// folder must hold a snapshot (or be empty). The Post gate fingerprints the files behind the
// paths, so a change that matters closes it again. Not bound since phase 20i: the paths are
// fixed by the hotel folder.
func (a *App) setPaths(p Paths) (Paths, error) {
	if a.pathsFixed() {
		return a.Paths(), errPathsFixed
	}
	if p.Catalogue != "" && !isSnapshot(a.abs(p.Catalogue)) {
		return a.Paths(), fmt.Errorf("%s is not a catalogue snapshot: use Load OC Codes in Step 3 Map, or leave it empty", p.Catalogue)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.paths = p
	return a.paths, a.saveState()
}

// isSnapshot tells whether dir holds a catalogue snapshot (catalogue snapshot --out).
func isSnapshot(dir string) bool {
	_, err := catalogue.Read(dir)
	return err == nil
}

// FindRoot returns the working folder for the app: start, or the nearest parent (up to five
// levels) holding a .env file or a mapping folder, so a double-click on
// go/build/bin/oxi2ohip-ui.exe works in the repository.
func FindRoot(start string) string {
	dir := start
	for i := 0; i <= 5; i++ {
		if fileExists(filepath.Join(dir, ".env")) || dirExists(filepath.Join(dir, sharedMapping)) {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return start
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// Browse opens a folder dialog (empty result when cancelled).
func (a *App) Browse(title, start string) (string, error) {
	if a.PickFolder == nil {
		return "", errors.New("no folder dialog")
	}
	return a.PickFolder(title, a.abs(start))
}

func (a *App) abs(p string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(a.root, p)
}

// runsDir is the absolute folder of the run folders: <hotel>/runs for a hotel's store in
// <hotel>/store (phase 34a), else the store's own folder (store.RunsDir).
func (a *App) runsDir() string { return store.RunsDir(a.abs(a.paths.Store)) }

// ---- Connection ----

// EnvStatus describes the .env file without a credential value.
func (a *App) EnvStatus() (config.EnvStatus, error) {
	a.mu.Lock()
	on, h, p := a.hotelsOn, a.hotel, a.paths
	a.mu.Unlock()
	if on && h == nil {
		return config.EnvStatus{Set: map[string]bool{}, Problems: []string{}}, errors.New("no hotel selected: pick or add a hotel on Home")
	}
	st, err := config.ReadEnvStatus(a.abs(p.Env))
	if on {
		st = hotelEnvStatus(*h, st)
	}
	return st, err
}

// SaveEnv writes the given connection keys (empty values are left as they are) and returns the
// new status. The values are never logged or returned.
func (a *App) SaveEnv(values map[string]string) (config.EnvStatus, error) {
	if err := a.checkHotelValues(values); err != nil {
		return config.EnvStatus{}, err
	}
	if err := config.UpdateEnv(a.abs(a.Paths().Env), values); err != nil {
		return config.EnvStatus{}, err
	}
	return a.EnvStatus()
}

// TestConnection gets a token and reads the hotel's business date (ping).
func (a *App) TestConnection() (Result, error) {
	if err := a.licensed(); err != nil {
		return Result{}, err
	}
	return a.command(context.Background(), nil, "ping")
}

// ---- Validate (screens 2 and 4) ----

// Validate lists the problems of a folder: offline (screen 2, no cloud call) or online with the
// mapping and the cloud (screen 4, read-only), with each file's outcome (Result.Files). An
// online validate opens the Post gate when every file of the folder is Ready, or with force
// when every error names its file (the user keeps the Failed and Ignore files in the post).
// A validate with subfolders never opens it: the post reads the folder itself only.
func (a *App) Validate(folder string, offline, subfolders, force bool) (r Result, err error) {
	if err := a.licensed(); err != nil {
		return Result{}, err
	}
	if err := a.checkExportFolder(folder); err != nil {
		return Result{}, err
	}
	args := []string{"validate", a.abs(folder)}
	if offline {
		args = append(args, "--offline")
	}
	if subfolders {
		args = append(args, "--subfolders")
	}
	// Cancelled reservations are checked as the cancel post-phase will post them (their
	// reason codes); whether they are posted is the Post screen's choice, checked by its dry run.
	// UpdateYN = No: files already in OPERA Cloud whose export changed are set aside (Update).
	settings, cleanup, err := a.settingsWith(map[string]any{"cancellationSync": true, "updateChangedRecords": true})
	if err != nil {
		return Result{}, err
	}
	defer cleanup()
	var outcomes string
	if !offline {
		f, err := os.CreateTemp(a.runsDir(), "validate-files-*.json")
		if err != nil {
			return Result{}, err
		}
		f.Close()
		outcomes = f.Name()
		defer os.Remove(outcomes)
		args = append(args, "--files", outcomes)
	}
	gen := a.switchCount()
	// Step 2's progress bar (phase 20w): the run reports its parts through the context.
	// The online check owns the download of the cloud lists: with no saved copy, or one older
	// than 24 h, it loads them once (the bar's lists part) and saves them; the checks after it read
	// the saved copy (lists.go).
	load := !offline && a.ListsAge().Stale
	bar := newCheckProgress(offline, !load && a.Paths().Catalogue != "", func(e CheckEvent) { a.Emit("check", e) })
	ctx, stop := context.WithCancel(progress.With(context.Background(), bar.report))
	a.mu.Lock()
	a.checkCancel = stop
	a.mu.Unlock()
	// One card reading per Check (phase 56b): the offline part reads the cards into a new cache,
	// the online part reads only the files that changed since. Any older cards go here.
	var cards *oxi.CardCache
	if offline {
		cards = oxi.NewCardCache()
		a.mu.Lock()
		a.dropCheckCards()
		a.mu.Unlock()
	} else {
		cards = a.takeCheckCards(a.abs(folder), gen)
	}
	if cards != nil {
		ctx = oxi.WithCardCache(ctx, cards)
	}
	// The app log says how each part of a Check ended: without it a stopped or failed Check looked
	// the same as one cut off by closing the app (phase 56d). Before stop(), which cancels ctx.
	started := time.Now()
	defer func() { stdlog.Print(checkEnd(offline, r, err, ctx.Err() != nil, time.Since(started))) }()
	defer func() {
		stop()
		a.mu.Lock()
		a.checkCancel = nil
		a.mu.Unlock()
	}()
	if load {
		if r, err := a.refreshLists(ctx); err != nil || r.ExitCode != cli.ExitOK {
			return r, err // no check on lists that did not load; the log says why
		}
	}
	if err := ctx.Err(); err != nil {
		return Result{ExitCode: cli.ExitError, Log: []string{"validate: stopped"}}, nil
	}
	r, err = a.command(ctx, []string{"--settings", settings}, args...)
	if err == nil && r.ExitCode != cli.ExitError {
		defer bar.finish() // 100 once the result is complete; a check that failed has none
	}
	// Only a whole offline part leaves its cards for the online part: a stopped or failed one
	// keeps nothing.
	if offline && err == nil && r.ExitCode != cli.ExitError && ctx.Err() == nil {
		a.keepCheckCards(cards, a.abs(folder), gen)
	}
	if err != nil || offline {
		return r, err
	}
	if raw, err := os.ReadFile(outcomes); err == nil && json.Unmarshal(raw, &r.Files) != nil {
		r.Files = nil
	}
	var issues []struct{ Severity string }
	ok := r.ExitCode != cli.ExitError && json.Unmarshal(r.Output, &issues) == nil && len(r.Files) > 0 && !subfolders
	ready := true
	for f, o := range r.Files {
		if o != preflight.FileReady && sameDir(a.abs(f), a.abs(folder)) {
			ready = false
		}
	}
	a.mark(gen, func() map[string]string { return a.validated }, folder, ok && (ready || force))
	a.mu.Lock()
	if a.switches == gen {
		a.forced[a.abs(folder)] = ok && !ready && force
		a.saveState()
	}
	a.mu.Unlock()
	return r, nil
}

// sameDir tells whether file sits directly in dir (any case, either slash).
func sameDir(file, dir string) bool {
	return strings.EqualFold(filepath.Clean(filepath.Dir(file)), filepath.Clean(dir))
}

// ---- Mapping (screen 3) ----

// MappingFile is one file of a mapping folder, for the list.
type MappingFile struct {
	CloudChecked bool     `json:"cloudChecked"` // the catalogue snapshot holds the file's cloud list
	CloudCodes   int      `json:"cloudCodes"`
	CloudFound   int      `json:"cloudFound"` // cloud codes in the cloud list (all of them when the list is not known)
	Conflicts    int      `json:"conflicts"`  // V5 codes under more than one cloud code
	Excluded     []string `json:"excluded"`   // mapping.Excluded: V5 codes left out on purpose; a row of only these is never Not found
	Listed       []string `json:"listed"`     // the V5 codes the file lists: a listed code is counted by its row, never also as an export code to map
	Missing      bool     `json:"missing"`    // an optional file the folder does not have yet (created on save)
	Name         string   `json:"name"`
	NotInCloud   int      `json:"notInCloud"` // cloud codes with V5 codes that the cloud list lacks (validation errors)
	Optional     bool     `json:"optional"`   // mapping.Exceptions: unmapped codes are normal, never added by AddExportCodes
	V5Codes      int      `json:"v5Codes"`
}

// MappingFiles lists the mapping files of the current mapping folder.
func (a *App) MappingFiles() ([]MappingFile, error) {
	if err := a.licensed(); err != nil {
		return nil, err
	}
	paths, err := filepath.Glob(filepath.Join(a.abs(a.paths.Mapping), "*.json"))
	if err != nil {
		return nil, err
	}
	var cat *catalogue.Catalogue
	if a.paths.Catalogue != "" {
		cat, _ = catalogue.Read(a.abs(a.paths.Catalogue)) // no snapshot: nothing is checked
	}
	out := []MappingFile{}
	for _, p := range paths {
		d, err := mapping.ReadDoc(p)
		if err != nil {
			out = append(out, MappingFile{Name: filepath.Base(p)})
			continue
		}
		f := MappingFile{Name: filepath.Base(p), CloudCodes: len(d.Collection), CloudFound: len(d.Collection), Optional: isException(filepath.Base(p)), Excluded: mapping.ExcludedOf(filepath.Base(p))}
		seen := map[string]int{}
		f.Listed = []string{}
		for _, e := range d.Collection {
			f.V5Codes += len(e.V5)
			for _, c := range e.V5 {
				if seen[c]++; seen[c] == 1 {
					f.Listed = append(f.Listed, c)
				} else if seen[c] == 2 {
					f.Conflicts++
				}
			}
		}
		// As `mapping check` against the cloud: a cloud code with V5 codes that the list lacks
		// fails validation and would be refused by OPERA Cloud.
		if cat != nil && cat.KnowsList(f.Name) {
			f.CloudChecked = true
			f.CloudFound = 0
			inCloud := cat.InCloud(f.Name)
			for _, e := range d.Collection {
				// The list's X→Y counts only codes OPERA Cloud has, with or without V5 codes.
				if inCloud(e.Cloud) {
					f.CloudFound++
				} else if strings.TrimSpace(e.Cloud) != "" && len(e.V5) > 0 && !mapping.OnlyExcluded(f.Name, e.V5) {
					f.NotInCloud++
				}
			}
		}
		out = append(out, f)
	}
	for name := range mapping.Optional {
		if !slices.ContainsFunc(out, func(f MappingFile) bool { return strings.EqualFold(f.Name, name+".json") }) {
			out = append(out, MappingFile{Name: name + ".json", Missing: true, Optional: isException(name), Excluded: mapping.ExcludedOf(name)})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// isOptional reports whether a mapping file (with .json) is one a folder may lack.
func isOptional(name string) bool { return mapping.Optional[strings.TrimSuffix(name, ".json")] }

// isException reports whether a mapping file (with .json) lists only the codes that differ, so
// a code it lacks needs no mapping.
func isException(name string) bool { return mapping.Exceptions[strings.TrimSuffix(name, ".json")] }

// readDoc reads a mapping file; an optional file the folder does not have yet reads as empty.
func readDoc(path string) (*mapping.Doc, error) {
	d, err := mapping.ReadDoc(path)
	if errors.Is(err, os.ErrNotExist) && isOptional(filepath.Base(path)) {
		return mapping.NewDoc(), nil
	}
	return d, err
}

// MappingDoc is one mapping file for the editor, with the cloud codes known for it.
type MappingDoc struct {
	Cloud    []catalogue.Item `json:"cloud"` // the file's cloud list from the snapshot; empty when none
	Doc      *mapping.Doc     `json:"doc"`
	Name     string           `json:"name"`
	Note     string           `json:"note"`     // after a save: what else was updated (the pair file updates ToGroup)
	ReadOnly bool             `json:"readOnly"` // the shared mapping/ folder
}

// ReadMapping loads one file of the current mapping folder.
func (a *App) ReadMapping(name string) (MappingDoc, error) {
	if err := a.licensed(); err != nil {
		return MappingDoc{}, err
	}
	path, err := a.mappingPath(name)
	if err != nil {
		return MappingDoc{}, err
	}
	d, err := readDoc(path)
	if err != nil {
		return MappingDoc{}, err
	}
	out := MappingDoc{Doc: d, Name: filepath.Base(path), ReadOnly: a.isShared(), Cloud: []catalogue.Item{}}
	if a.paths.Catalogue != "" {
		if cat, err := catalogue.Read(a.abs(a.paths.Catalogue)); err == nil {
			if items := cat.Items(name); items != nil {
				out.Cloud = items
			}
			// The Global override lists cloud preferences (GROUP|CODE) under Y or N: the editor
			// shows each preference with OPERA Cloud's flag (decisions.md 2026-11-23).
			if strings.TrimSuffix(name, ".json") == mapping.PreferenceGlobalFile {
				out.Cloud = cat.Items(mapping.PreferencePairFile)
			}
		}
	}
	return out, nil
}

// SaveMapping writes the edited content of one file in its original layout. The shared
// mapping/ folder is refused.
func (a *App) SaveMapping(name string, edited mapping.Doc) (MappingDoc, error) {
	if err := a.licensed(); err != nil {
		return MappingDoc{}, err
	}
	if a.isShared() {
		return MappingDoc{}, errors.New("the shared mapping/ folder is read-only; choose a copy (e.g. runs/mapping-uat-HRSSG)")
	}
	path, err := a.mappingPath(name)
	if err != nil {
		return MappingDoc{}, err
	}
	d, err := readDoc(path) // keeps the file's layout; an optional file is created
	if err != nil {
		return MappingDoc{}, err
	}
	before := pairGroups(d.Collection) // read now: the collection is rewritten in place below
	d.DefaultValue, d.MigrateAsIs = edited.DefaultValue, edited.MigrateAsIs
	d.Collection = d.Collection[:0]
	for _, e := range edited.Collection {
		v5 := []string{}
		for _, c := range e.V5 {
			if c = strings.TrimSpace(c); c != "" {
				v5 = append(v5, c)
			}
		}
		d.Collection = append(d.Collection, mapping.Entry{Cloud: strings.TrimSpace(e.Cloud), V5: v5})
	}
	if err := mapping.WriteDoc(path, d); err != nil {
		return MappingDoc{}, err
	}
	note := ""
	if strings.TrimSuffix(name, ".json") == mapping.PreferencePairFile {
		if note, err = a.syncToGroup(before, pairGroups(d.Collection)); err != nil {
			return MappingDoc{}, fmt.Errorf("%s saved, but %s.json was not updated: %w", name, mapping.PreferenceToGroupFile, err)
		}
	}
	out, err := a.ReadMapping(name)
	out.Note = note
	return out, err
}

// pairGroups reads preference pairs ("GROUP|CODE" <- "TYPE|CODE") as V5 code -> the groups its
// pairs send it to.
func pairGroups(collection []mapping.Entry) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for _, e := range collection {
		group, _, ok := strings.Cut(e.Cloud, "|")
		if !ok || group == "" {
			continue
		}
		for _, v := range e.V5 {
			if _, code, ok := strings.Cut(v, "|"); ok && code != "" {
				if out[code] == nil {
					out[code] = map[string]bool{}
				}
				out[code][group] = true
			}
		}
	}
	return out
}

// syncToGroup keeps HotelPreferencesToGroupMapping in step with the saved preference pairs
// (decisions.md 2026-10-23): each V5 code a pair moves is listed under its group; a code no
// pair moves any more is taken out; one whose pairs go to two groups is left out (the pairs
// decide). Other entries, the original's included, stay as they are. It says what changed.
func (a *App) syncToGroup(before, after map[string]map[string]bool) (string, error) {
	path := filepath.Join(a.abs(a.paths.Mapping), mapping.PreferenceToGroupFile+".json")
	d, err := mapping.ReadDoc(path)
	if errors.Is(err, os.ErrNotExist) {
		return mapping.PreferenceToGroupFile + ".json is not in this folder; not updated", nil
	}
	if err != nil {
		return "", err
	}
	without := func(code string) (was bool) {
		for i := range d.Collection {
			n := len(d.Collection[i].V5)
			d.Collection[i].V5 = slices.DeleteFunc(d.Collection[i].V5, func(c string) bool { return c == code })
			was = was || len(d.Collection[i].V5) < n
		}
		return was
	}
	var changed, removed, split []string
	for _, code := range sortedKeys(after) {
		groups := sortedKeys(after[code])
		if len(groups) > 1 {
			// Said once: when the code leaves the file, or its pairs' groups changed.
			if without(code) || !maps.Equal(before[code], after[code]) {
				split = append(split, code+" ("+strings.Join(groups, ", ")+")")
			}
			continue
		}
		at := slices.IndexFunc(d.Collection, func(e mapping.Entry) bool { return e.Cloud == groups[0] })
		if at >= 0 && slices.Contains(d.Collection[at].V5, code) {
			continue // already listed there
		}
		without(code)
		if at < 0 {
			d.Collection = append(d.Collection, mapping.Entry{Cloud: groups[0]})
			at = len(d.Collection) - 1
		}
		d.Collection[at].V5 = append(d.Collection[at].V5, code)
		changed = append(changed, code+" → "+groups[0])
	}
	for _, code := range sortedKeys(before) {
		if after[code] == nil {
			without(code)
			removed = append(removed, code)
		}
	}
	if len(changed)+len(removed)+len(split) == 0 {
		return "", nil
	}
	// A group the sync emptied goes too; one that had no V5 codes before stays, as in the original.
	kept := d.Collection[:0]
	for _, e := range d.Collection {
		if len(e.V5) > 0 || !touched(e.Cloud, before, after) {
			kept = append(kept, e)
		}
	}
	d.Collection = kept
	if err := mapping.WriteDoc(path, d); err != nil {
		return "", err
	}
	var parts []string
	if len(changed) > 0 {
		parts = append(parts, strings.Join(changed, ", "))
	}
	if len(removed) > 0 {
		parts = append(parts, "removed "+strings.Join(removed, ", "))
	}
	if len(split) > 0 {
		parts = append(parts, "left out (pairs go to two groups): "+strings.Join(split, ", "))
	}
	return mapping.PreferenceToGroupFile + " updated: " + strings.Join(parts, "; "), nil
}

// touched reports whether a group is one the saved pairs send a code to, now or before.
func touched(group string, before, after map[string]map[string]bool) bool {
	for _, m := range []map[string]map[string]bool{before, after} {
		for _, gs := range m {
			if gs[group] {
				return true
			}
		}
	}
	return false
}

// CopyMapping copies every mapping file of the current folder, byte for byte, into a new
// working folder runs/mapping-<name> next to the job store and switches to it, so the shared
// mapping/ folder (read-only, hard rule 8) is never edited. An existing, non-empty folder is
// refused rather than overwritten.
func (a *App) CopyMapping(name string) (Paths, error) {
	if err := a.licensed(); err != nil {
		return Paths{}, err
	}
	if a.pathsFixed() {
		return a.Paths(), errors.New("a hotel works on its own mapping folder; a new hotel copies another hotel's mapping in Add hotel")
	}
	name = strings.TrimSpace(name)
	if !copyName.MatchString(name) {
		return a.Paths(), fmt.Errorf("name %q: use letters, digits, - and _ only", name)
	}
	src := a.abs(a.paths.Mapping)
	files, err := filepath.Glob(filepath.Join(src, "*.json"))
	if err != nil || len(files) == 0 {
		return a.Paths(), fmt.Errorf("no mapping files in %s", a.paths.Mapping)
	}
	rel := filepath.Join(store.RunsDir(a.paths.Store), "mapping-"+name)
	dst := a.abs(rel)
	if entries, err := os.ReadDir(dst); err == nil && len(entries) > 0 {
		return a.Paths(), fmt.Errorf("%s already has files; choose another name", rel)
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return a.Paths(), err
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return a.Paths(), err
		}
		if err := os.WriteFile(filepath.Join(dst, filepath.Base(f)), b, 0o644); err != nil {
			return a.Paths(), err
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.paths.Mapping = rel
	return a.paths, a.saveState()
}

var copyName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)

// ResetMapping clears the given files of the current (working) mapping folder: each keeps its
// defaultValue and migrateAsIs and its own layout, but loses every mapping. The shared mapping/
// folder is refused. It returns how many V5 codes were removed.
func (a *App) ResetMapping(names []string) (int, error) {
	if err := a.licensed(); err != nil {
		return 0, err
	}
	if a.isShared() {
		return 0, errors.New("the shared mapping/ folder is read-only; make a working copy first")
	}
	if len(names) == 0 {
		return 0, errors.New("no file chosen")
	}
	removed := 0
	for _, name := range names {
		path, err := a.mappingPath(name)
		if err != nil {
			return removed, err
		}
		d, err := mapping.ReadDoc(path)
		if err != nil {
			return removed, fmt.Errorf("%s: %w", name, err)
		}
		for _, e := range d.Collection {
			removed += len(e.V5)
		}
		d.Collection = []mapping.Entry{}
		if err := mapping.WriteDoc(path, d); err != nil {
			return removed, fmt.Errorf("%s: %w", name, err)
		}
	}
	return removed, nil
}

// CheckMapping runs mapping check on the current folder: online against the cloud, or offline
// (against the catalogue snapshot when one is set).
func (a *App) CheckMapping(offline bool) (Result, error) {
	if err := a.licensed(); err != nil {
		return Result{}, err
	}
	args := []string{"mapping", "check"}
	if offline {
		args = append(args, "--offline")
	} else if a.Paths().Catalogue == "" {
		// Not checked against the cloud directly: the lists are downloaded once and saved, then the
		// check reads them (the CLI reads a named copy), here and in the checks after it.
		if r, err := a.refreshLists(context.Background()); err != nil || r.ExitCode != cli.ExitOK {
			return r, err
		}
	}
	r, err := a.command(context.Background(), nil, args...)
	if err == nil && !offline {
		a.noteMapCheck(r) // Step 3 shows a check without an error while nothing changes (23e); advisory
	}
	return r, err
}

// ExportCodes lists, per mapping file, the V5 codes an export folder uses and what each
// resolves to now (mapping codes; offline, codes only).
// A read of the same unchanged files is reused (ForgetExportCodes reads them again).
func (a *App) ExportCodes(folder string, subfolders bool) (Result, error) {
	if err := a.licensed(); err != nil {
		return Result{}, err
	}
	defer timed("ExportCodes")()
	return a.command(a.codesCtx(), nil, codesArgs(a.abs(folder), subfolders)...)
}

// ForgetExportCodes makes the next ExportCodes or AddExportCodes read the export's files again
// (the Mapping screen's "Read the XML files").
func (a *App) ForgetExportCodes() {
	a.codes.Forget()
}

// codesCtx is the context of a read of the export's codes. Its files' parsing is reported as the
// event "codes" with the percent done (0-100), once per change, for the Map step's status; a
// read answered from the cache reports nothing.
func (a *App) codesCtx() context.Context {
	last := -1
	var mu sync.Mutex
	report := func(part string, done, total int) {
		if part != progress.Files || total <= 0 {
			return
		}
		pct := done * 100 / total
		mu.Lock()
		changed := pct != last
		last = pct
		mu.Unlock()
		if changed {
			a.Emit("codes", pct)
		}
	}
	return cli.WithCodesCache(progress.With(context.Background(), report), &a.codes)
}

// NewCodes are the V5 codes an export uses that one mapping file does not list yet. Unresolved
// (they go nowhere today) and Defaulted (they took the file's default value) are subsets of
// Codes, for the preview. Fields are in sorted key order.
type NewCodes struct {
	Codes      []string `json:"codes"`
	Defaulted  []string `json:"defaulted"`
	File       string   `json:"file"`
	Unresolved []string `json:"unresolved"`
}

// AddExportCodes finds, for every mapping file of the current folder, every V5 code the export
// uses that the file does not list yet, whatever resolves it today, so the mapping table shows
// all of them and each can be changed. With apply, each is mapped as is (under the OPERA Cloud
// code of the same name, merged into it when the file has that cloud code) and the file is saved
// in its own layout; without, nothing is written (preview). A code that took the default value
// now posts as itself (Not found when the cloud lacks it). The exception files are left alone.
func (a *App) AddExportCodes(folder string, subfolders, apply bool) ([]NewCodes, error) {
	if err := a.licensed(); err != nil {
		return nil, err
	}
	if apply && a.isShared() {
		return nil, errors.New("the shared mapping/ folder is read-only; make a working copy first")
	}
	r, err := a.command(a.codesCtx(), nil, codesArgs(a.abs(folder), subfolders)...)
	if err != nil {
		return nil, err
	}
	var found map[string][]cli.ExportCode
	if r.ExitCode != cli.ExitOK || json.Unmarshal(r.Output, &found) != nil {
		last := "the export could not be read"
		if n := len(r.Log); n > 0 {
			last = r.Log[n-1]
		}
		return nil, errors.New(last)
	}
	out := []NewCodes{}
	for _, name := range sortedKeys(found) {
		if isException(name) {
			continue // its codes need no mapping (it lists exceptions only)
		}
		path, err := a.mappingPath(name)
		if err != nil {
			continue
		}
		d, err := readDoc(path) // an optional file the folder lacks is created
		if err != nil {
			continue // not in this folder (or broken: mapping check reports it)
		}
		known := map[string]bool{}
		for _, e := range d.Collection {
			for _, c := range e.V5 {
				known[c] = true
			}
		}
		nc := NewCodes{File: name, Codes: []string{}, Defaulted: []string{}, Unresolved: []string{}}
		for _, c := range found[name] {
			if known[c.Code] {
				continue
			}
			nc.Codes = append(nc.Codes, c.Code)
			switch {
			case c.Cloud == "":
				nc.Unresolved = append(nc.Unresolved, c.Code)
			case c.Rule == string(mapping.RuleDefault):
				nc.Defaulted = append(nc.Defaulted, c.Code)
			}
		}
		fresh := nc.Codes
		if len(fresh) == 0 {
			continue
		}
		out = append(out, nc)
		if !apply {
			continue
		}
		for _, c := range fresh {
			added := false
			for i := range d.Collection {
				if d.Collection[i].Cloud == c {
					d.Collection[i].V5 = append(d.Collection[i].V5, c)
					added = true
					break
				}
			}
			if !added {
				d.Collection = append(d.Collection, mapping.Entry{Cloud: c, V5: []string{c}})
			}
		}
		if err := mapping.WriteDoc(path, d); err != nil {
			return out, fmt.Errorf("%s: %w", name, err)
		}
	}
	return out, nil
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// RefreshCatalogue saves the cloud lists (read-only) into runs/catalogue-ui and uses that
// snapshot for the editor and the offline checks.
func (a *App) RefreshCatalogue() (Result, error) {
	if err := a.licensed(); err != nil {
		return Result{}, err
	}
	return a.refreshLists(context.Background())
}

// refreshLists is RefreshCatalogue with a context (Step 2's Check passes its progress bar). The
// load time is stamped next to the lists (lists.go): the lists' age and the Post gate's
// fingerprint read it.
func (a *App) refreshLists(ctx context.Context) (Result, error) {
	dir := filepath.Join(store.RunsDir(a.paths.Store), "catalogue-ui")
	if a.pathsFixed() {
		dir = filepath.Join(filepath.Dir(a.Paths().Env), "catalogue") // the hotel folder's own
	}
	r, err := a.command(ctx, nil, "catalogue", "snapshot", "--out", a.abs(dir))
	if err == nil && r.ExitCode == cli.ExitOK {
		if err := stampLists(a.abs(dir), time.Now()); err != nil {
			return r, err
		}
		a.mu.Lock()
		a.paths.Catalogue = dir
		a.saveState()
		a.mu.Unlock()
	}
	return r, err
}

func (a *App) mappingPath(name string) (string, error) {
	if name == "" || name != filepath.Base(name) || !strings.HasSuffix(name, ".json") {
		return "", fmt.Errorf("not a mapping file name: %q", name)
	}
	return filepath.Join(a.abs(a.paths.Mapping), name), nil
}

// MappingShared tells the Mapping screen whether the mapping folder in use is the repository's
// shared mapping/ (read-only, hard rule 8). The page used to guess it from the folder's name,
// which also locked every hotel's own hotels/<key>/mapping (fixed after 20c).
func (a *App) MappingShared() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.isShared()
}

func (a *App) isShared() bool {
	m, err1 := filepath.Abs(a.abs(a.paths.Mapping))
	s, err2 := filepath.Abs(filepath.Join(a.root, sharedMapping))
	return err1 == nil && err2 == nil && strings.EqualFold(filepath.Clean(m), filepath.Clean(s))
}

// ---- Post (screen 5) ----

// DryRun plans every request of a folder without a cloud call, with the Post screen's choice;
// a dry run without errors opens the second half of the Post gate.
func (a *App) DryRun(folder string, choice PostChoice) (Result, error) {
	if err := a.licensed(); err != nil {
		return Result{}, err
	}
	if err := a.checkExportFolder(folder); err != nil {
		return Result{}, err
	}
	choice = a.fixedChoice(choice)
	settings, cleanup, err := a.runSettings(choice)
	if err != nil {
		return Result{}, err
	}
	defer cleanup()
	gen := a.switchCount()
	// 100 request files to look at, not one per request: the Review step needs the counts and
	// the problems, and a 72,000-request folder spent minutes writing files nobody opens.
	r, err := a.command(context.Background(), []string{"--settings", settings}, "post", "--dry-run", "--sample-requests", "100", a.abs(folder))
	if err != nil {
		return r, err
	}
	var s struct {
		Problems struct{ Errors int } `json:"problems"`
	}
	a.mu.Lock()
	forced := a.forced[a.abs(folder)]
	a.mu.Unlock()
	// Kept Failed files have errors in the dry run too; the post refuses those records.
	clean := r.ExitCode != cli.ExitError && json.Unmarshal(r.Output, &s) == nil && (s.Problems.Errors == 0 || forced)
	a.mark(gen, func() map[string]string { return a.dryRun }, folder, clean)
	var out struct{ Out string }
	json.Unmarshal(r.Output, &out)
	a.mu.Lock()
	if a.switches == gen {
		a.dryCancel[a.abs(folder)] = choice.CancellationSync
		a.dryChoice[a.abs(folder)] = choice
		if out.Out != "" {
			a.dryOut[a.abs(folder)] = out.Out
		}
		a.saveState()
	}
	a.mu.Unlock()
	return r, nil
}

// FolderFiles counts the XML files a command reads in a folder (the top level, or with its
// subfolders; Success, Failed and Pending never), for the "N files" lines and to notice files
// moved in or out since.
func (a *App) FolderFiles(folder string, subfolders bool) (int, error) {
	if err := a.licensed(); err != nil {
		return 0, err
	}
	files, err := listXML(a.abs(folder), subfolders)
	return len(files), err
}

// listXML is the CLI's file rule (internal/cli xmlFiles): the top level, or with subfolders
// those below too; the sort folders are never read.
func listXML(dir string, subfolders bool) ([]string, error) {
	var out []string
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && p != dir {
			if !subfolders || cli.IsSortFolder(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.IsDir() && strings.EqualFold(filepath.Ext(p), ".xml") {
			out = append(out, p)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("folder %s: %w", dir, err)
	}
	sort.Strings(out)
	return out, nil
}

func codesArgs(folder string, subfolders bool) []string {
	args := []string{"mapping", "codes", folder}
	if subfolders {
		args = append(args, "--subfolders")
	}
	return args
}

// MoveFiles moves files that are directly in folder into its subfolder target (Success, Failed
// or Pending, created when missing). A name already there gets -2, -3, ...; nothing is
// overwritten. It returns where each file went.
func (a *App) MoveFiles(folder string, files []string, target string) ([]string, error) {
	if err := a.licensed(); err != nil {
		return nil, err
	}
	defer timed("MoveFiles")()
	return a.moveFiles(folder, files, target)
}

// moveFiles is MoveFiles without the licence check and the timing.
func (a *App) moveFiles(folder string, files []string, target string) ([]string, error) {
	if !cli.IsSortFolder(target) {
		return nil, fmt.Errorf("%q is not one of %s", target, strings.Join(cli.SortFolders, ", "))
	}
	for _, s := range cli.SortFolders {
		if strings.EqualFold(s, target) {
			target = s
		}
	}
	dir := a.abs(folder)
	dest := filepath.Join(dir, target)
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return nil, err
	}
	moved := []string{} // an empty list, never null, for the page
	for _, f := range files {
		src := a.abs(f)
		if !strings.EqualFold(filepath.Clean(filepath.Dir(src)), filepath.Clean(dir)) {
			return moved, fmt.Errorf("%s is not directly in %s", f, folder)
		}
		base := filepath.Base(src)
		to := filepath.Join(dest, base)
		ext := filepath.Ext(base)
		for n := 2; fileExists(to); n++ {
			to = filepath.Join(dest, fmt.Sprintf("%s-%d%s", strings.TrimSuffix(base, ext), n, ext))
		}
		if err := os.Rename(src, to); err != nil {
			return moved, err
		}
		moved = append(moved, to)
	}
	return moved, nil
}

// LogClientError writes an error of the page (a screen that failed to render, an unhandled
// promise) to the app log, so a blank or broken screen can be explained. Message and stack
// only: the page never sends form values here.
func (a *App) LogClientError(message, detail string) {
	stdlog.Printf("page error: %s\n%s", firstN(message, 2000), firstN(detail, 8000))
}

func firstN(s string, n int) string {
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}

// RunProblems reads the problems of a dry run or post (problems.json in its run folder): why a
// record failed, waits or was left out. Returned as JSON text (the page parses it).
func (a *App) RunProblems(runFolder string) (string, error) {
	if err := a.licensed(); err != nil {
		return "", err
	}
	defer timed("RunProblems")()
	raw, err := os.ReadFile(filepath.Join(a.abs(runFolder), "problems.json"))
	if err != nil {
		return "", err
	}
	if !json.Valid(raw) {
		return "", fmt.Errorf("problems.json in %s is not valid JSON", runFolder)
	}
	return string(raw), nil
}

// runFiles reads the outcome of each file of a live post (files.json in its run folder).
func (a *App) runFiles(runFolder string) (map[string]string, error) {
	raw, err := os.ReadFile(filepath.Join(a.abs(runFolder), "files.json"))
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	return out, json.Unmarshal(raw, &out)
}

// noFilesReason is the gate's reason for a folder with no XML file (phase 20u).
const noFilesReason = "no XML file is left in the folder: put the next export in the folder, then Check"

// PostGate tells whether a live post of the folder is allowed now. A folder with no XML file is
// never open, and seeing it empty ends the round (phase 20u, decisions.md 2026-11-11): the
// folder's check, dry run, forced and cancel choice are forgotten, so the next export needs
// Check and Review; its last post stays for Step 5 and the step bar.
//
// A folder outside the hotel folder (phase 20v) is closed with the reason, and its saved
// entries are left as they are.
func (a *App) PostGate(folder string) Gate {
	defer timed("PostGate")()
	if err := a.checkExportFolder(folder); err != nil {
		return Gate{Reason: err.Error()}
	}
	fp, err := a.fingerprint(folder)
	old := a.listsOld() // before the lock: it takes it
	storeKind, storeReason, storeBackup := a.storeProblem()
	a.mu.Lock()
	defer a.mu.Unlock()
	if err == nil && xmlCount(fp) == 0 {
		a.endRound(a.abs(folder))
		return Gate{Reason: noFilesReason}
	}
	g := Gate{Validated: err == nil && covers(a.validated[a.abs(folder)], fp), DryRun: err == nil && covers(a.dryRun[a.abs(folder)], fp)}
	if err == nil {
		g.Files = xmlCount(fp)
	}
	g.Forced = g.Validated && a.forced[a.abs(folder)]
	switch {
	case err != nil:
		g.Reason = err.Error()
	case storeKind != "":
		// The store comes before the checks: a post with a lost or damaged store creates
		// records again, however clean the dry run was.
		g.Reason, g.Store, g.Backup = storeReason, storeKind, storeBackup
	case !g.Validated:
		g.Reason = "run the online check (Step 2 Check) on this folder first, without subfolders, and move its Failed and Ignore files out (or tick Post all files)"
	case !g.DryRun:
		g.Reason = "run a dry run of this folder first, without errors"
	case old:
		// The checks and the dry run read these lists; a post must not rest on lists a day old.
		g.Reason = "the OPERA Cloud lists are older than 24 hours: run the online check (Step 2 Check) again, it loads them, then the dry run"
	}
	return g
}

// endRound forgets the folder's validate, dry run, forced and cancel choice and its dry run's
// run folder (not its last post) and saves the state when something was removed; a.mu is held.
func (a *App) endRound(folder string) {
	removed := false
	for _, m := range []map[string]string{a.validated, a.dryRun, a.dryOut, a.mapChecked} {
		if _, ok := m[folder]; ok {
			delete(m, folder)
			removed = true
		}
	}
	for _, m := range []map[string]bool{a.forced, a.dryCancel} {
		if _, ok := m[folder]; ok {
			delete(m, folder)
			removed = true
		}
	}
	if _, ok := a.dryChoice[folder]; ok {
		delete(a.dryChoice, folder)
		removed = true
	}
	if removed {
		a.saveState()
	}
}

// xmlCount is the number of XML files a fingerprint holds (one part per file after the first).
func xmlCount(fp string) int { return strings.Count(fp, ";") }

// livePost is the gated live post of Step 5: refused unless PostGate allows it; the choice
// overrides the settings file for this run only; each log line is sent as a "log" event (extra:
// post flags such as --limit; ctx may carry the Step 5 control).
func (a *App) livePost(ctx context.Context, folder string, choice PostChoice, extra []string) (Result, error) {
	if g := a.PostGate(folder); g.Reason != "" {
		return Result{}, errors.New("live post refused: " + g.Reason)
	}
	choice = a.fixedChoice(choice)
	a.mu.Lock()
	dryCancel := a.dryCancel[a.abs(folder)]
	dry, known := a.dryChoice[a.abs(folder)]
	a.mu.Unlock()
	if dryCancel != choice.CancellationSync {
		// The dry run decides which cancelled reservations are created and cancelled.
		return Result{}, errors.New("live post refused: the dry run was made with Cancel reservations " + onOff(dryCancel) + "; run the dry run again")
	}
	if known && dry.CombineShares != choice.CombineShares {
		// Combine shares changes the create of the joining leg (sent without its room), so the
		// requests would not be the ones the dry run showed (phase 20x).
		return Result{}, errors.New("live post refused: the dry run was made with Combine shares " + onOff(dry.CombineShares) + "; run the dry run again")
	}
	settings, cleanup, err := a.runSettings(choice)
	if err != nil {
		return Result{}, err
	}
	defer cleanup()
	extra = append(append([]string{}, extra...), a.storeArgs()...)
	args := append(append([]string{"post"}, extra...), a.abs(folder))
	r, err := a.command(ctx, []string{"--settings", settings, "--verbose"}, args...)
	a.notePostRefusal(r) // a store refused at the post's start: Step 5 offers the way out
	return r, err
}

// Report summarises a run of the job store (latest post when run is "").
func (a *App) Report(run string) (Result, error) {
	if err := a.licensed(); err != nil {
		return Result{}, err
	}
	defer timed("Report")()
	args := []string{"report"}
	if run != "" {
		args = append(args, "--run", run)
	}
	return a.command(context.Background(), nil, args...)
}

// Cancel stops the running command (the job store keeps what was done).
func (a *App) Cancel() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancel != nil {
		a.cancel()
	}
	if a.checkCancel != nil {
		a.checkCancel()
	}
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

// runSettings writes a copy of the settings file with the Post screen's choice, next to the
// store, and returns its path.
func (a *App) runSettings(c PostChoice) (string, func(), error) {
	return a.settingsWith(map[string]any{"arAccounts": c.ARAccounts, "checkIn": c.CheckIn, "combineShares": c.CombineShares, "cancellationSync": c.CancellationSync, "updateChangedRecords": true})
}

// settingsWith writes a copy of the settings file with these values, next to the store, and
// returns its path and a cleanup.
func (a *App) settingsWith(values map[string]any) (string, func(), error) {
	s := map[string]any{}
	raw, err := os.ReadFile(a.abs(a.paths.Settings))
	switch {
	case err == nil:
		if err := json.Unmarshal(raw, &s); err != nil {
			return "", nil, fmt.Errorf("settings %s: %w", a.paths.Settings, err)
		}
	case !errors.Is(err, os.ErrNotExist):
		return "", nil, err
	}
	maps.Copy(s, values)
	out, _ := json.MarshalIndent(s, "", "  ")
	f, err := os.CreateTemp(a.runsDir(), "settings-ui-*.json")
	if err != nil {
		return "", nil, err
	}
	f.Write(out)
	f.Close()
	return f.Name(), func() { os.Remove(f.Name()) }, nil
}

// mark records (or clears) a folder's fingerprint in one half of the Post gate and saves it, so
// the gate survives a restart. A result that comes back after a hotel switch (gen differs) is
// dropped: it was made with the other hotel's mapping, settings and .env.
func (a *App) mark(gen int, gate func() map[string]string, folder string, clean bool) {
	fp, err := a.fingerprint(folder)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.switches != gen {
		return
	}
	defer a.saveState()
	m := gate()
	if clean && err == nil {
		m[a.abs(folder)] = fp
	} else {
		delete(m, a.abs(folder))
	}
}

// switchCount is the number of hotel switches so far (see mark).
func (a *App) switchCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.switches
}

// fingerprint hashes what a post depends on (hashed, never read out). It is one hash of the
// mapping folder, the settings, the .env and the token file, then one "name:hash" per XML file
// of the folder, joined by ";". A change after a validate closes the gate; a file that left the
// folder does not (see covers).
func (a *App) fingerprint(folder string) (string, error) {
	h := sha256.New()
	hash := a.hashes.sum // cached by path, size and time (phase 32a)
	add := func(label, path string) error {
		sum, err := hash(path)
		fmt.Fprintf(h, "%s\x00%s\x00%s\n", label, path, sum)
		return err
	}
	files, err := listXML(a.abs(folder), false) // what post reads: the top level only
	if err != nil {
		return "", err
	}
	maps, _ := filepath.Glob(filepath.Join(a.abs(a.paths.Mapping), "*.json"))
	sort.Strings(files)
	sort.Strings(maps)
	parts := []string{""} // the hash of everything but the XML files comes first
	for _, f := range files {
		sum, err := hash(f)
		if err != nil {
			return "", err
		}
		// 64 bits tell a changed file apart; the hotel's state file keeps one entry per file.
		parts = append(parts, filepath.Base(f)+":"+sum[:16])
	}
	for _, f := range maps {
		if err := add("mapping", f); err != nil {
			return "", err
		}
	}
	for _, f := range []string{a.paths.Settings, a.paths.Env, a.paths.Tokens} {
		if err := add("file", a.abs(f)); err != nil {
			return "", err
		}
	}
	if a.paths.Catalogue != "" {
		// The lists' load stamp: loading them again closes the gate (results came from the old ones).
		if err := add("lists", filepath.Join(a.abs(a.paths.Catalogue), listsStamp)); err != nil {
			return "", err
		}
	}
	parts[0] = hex.EncodeToString(h.Sum(nil))
	return strings.Join(parts, ";"), nil
}

// covers tells whether a saved fingerprint still holds for the folder as it is now (user
// decision 2026-11-10): the mapping, settings, .env and token file are the same, and every XML
// file in the folder now was there, unchanged, when the fingerprint was saved. Files that left
// the folder since (posted and sorted, or moved out) do not close the gate: what is left was
// checked and dry-run as it is. A fingerprint saved before this rule never covers.
func covers(saved, now string) bool {
	s, n := strings.Split(saved, ";"), strings.Split(now, ";")
	if saved == "" || s[0] != n[0] {
		return false
	}
	had := map[string]bool{}
	for _, f := range s[1:] {
		had[f] = true
	}
	for _, f := range n[1:] {
		if !had[f] {
			return false
		}
	}
	return true
}

// command runs one CLI command with the current paths (extra global flags first), one at a
// time; stderr lines are kept and sent as "log" events.
// globalArgs are the CLI's global flags for a set of paths, all absolute.
func (a *App) globalArgs(p Paths) []string {
	global := []string{"--env", a.abs(p.Env), "--settings", a.abs(p.Settings), "--mapping", a.abs(p.Mapping),
		"--store", a.abs(p.Store)}
	// A token file named on the command line must exist; without one the CLI posts no cards and
	// says so (warning), so a missing file is left out rather than named.
	if p.Tokens != "" && fileExists(a.abs(p.Tokens)) {
		global = append(global, "--tokens", a.abs(p.Tokens))
	}
	if p.Catalogue != "" {
		global = append(global, "--catalogue", a.abs(p.Catalogue))
	}
	return global
}

// logSinkKey marks a context whose command sends its log lines to the function it holds
// instead of one "log" event per line.
type logSinkKey struct{}

func (a *App) command(ctx context.Context, extra []string, args ...string) (Result, error) {
	if err := a.hotelGuard(); err != nil {
		return Result{}, err
	}
	a.mu.Lock()
	if a.busy {
		what, running := a.busyWhat, a.runningTask()
		a.mu.Unlock()
		stdlog.Printf("refused %q: %q is running", args, what)
		return Result{}, taskRunning(running)
	}
	a.busy, a.busyWhat = true, strings.Join(args, " ")
	ctx, cancel := context.WithCancel(ctx)
	a.cancel = cancel
	p := a.paths
	a.mu.Unlock()
	defer func() {
		cancel()
		a.mu.Lock()
		a.busy, a.cancel, a.busyWhat = false, nil, ""
		a.mu.Unlock()
	}()

	global := append(a.globalArgs(p), extra...) // a later flag wins (flag package)
	var out bytes.Buffer
	emit := func(l string) { a.Emit("log", l) }
	if sink, ok := ctx.Value(logSinkKey{}).(func(string)); ok {
		emit = sink // Step 5's post: its lines go out in batches (phase 32a)
	}
	lw := &lineWriter{emit: emit}
	code, err := a.runSafe(ctx, append(global, args...), &out, lw)
	lw.flush()
	if err != nil {
		return Result{ExitCode: cli.ExitError, Log: append(lw.lines, err.Error())}, nil
	}
	log := lw
	r := Result{ExitCode: code, Log: log.lines}
	if r.Log == nil {
		r.Log = []string{}
	}
	if b := bytes.TrimSpace(out.Bytes()); json.Valid(b) && len(b) > 0 {
		r.Output = json.RawMessage(b)
	} else {
		r.Text = string(b)
	}
	return r, nil
}

// runSafe runs a command and turns a panic on this goroutine into an error (logged with its
// stack to the app log), so a bug in one command does not close the app.
func (a *App) runSafe(ctx context.Context, args []string, stdout, stderr io.Writer) (code int, err error) {
	defer func() {
		if r := recover(); r != nil {
			stdlog.Printf("command %v panicked: %v\n%s", args[len(args)-2:], r, debug.Stack())
			err = fmt.Errorf("internal error: %v (details in runs/oxi2ohip-ui.log)", r)
		}
	}()
	return a.run(ctx, args, stdout, stderr), nil
}

// lineWriter splits a command's stderr into lines.
//
// A post logs from several workers at once, so Write is guarded: unguarded, two workers writing
// at the same moment corrupted the buffer and the app closed right after a live post
// (2026-10-23). The CLI writes to os.Stderr, which is safe already.
type lineWriter struct {
	mu      sync.Mutex
	emit    func(string)
	partial []byte
	lines   []string
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.partial = append(w.partial, p...)
	for {
		i := bytes.IndexByte(w.partial, '\n')
		if i < 0 {
			return len(p), nil
		}
		w.line(string(bytes.TrimRight(w.partial[:i], "\r")))
		w.partial = w.partial[i+1:]
	}
}

func (w *lineWriter) line(l string) {
	w.lines = append(w.lines, l)
	w.emit(l)
}

func (w *lineWriter) flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.partial) > 0 {
		w.line(string(w.partial))
		w.partial = nil
	}
}
