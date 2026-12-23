package ui

// Hotel workspaces (phase 20b, decisions.md 2026-11-07): every file of a hotel lives in its own
// folder hotels/<HotelID>-UAT or hotels/<HotelID>-PRD, so the UAT and production systems of one
// hotel never share a job store, a mapping or a Post gate. The app remembers the selected hotel
// and its own switches in hotels/app.json; each hotel remembers its screens' choices in
// runs/oxi2ohip-ui.json inside its folder.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/fsutil"
	"oxi2ohip/internal/report"
	"oxi2ohip/internal/store"
)

const (
	hotelsDir     = "hotels"
	appStateFile  = "app.json"   // hotels/app.json: the app-wide state
	hotelFile     = "hotel.json" // who the folder is for
	legacyHotelID = "HRSSG"      // the hotel of the setup before 20b (decisions.md 2026-11-07 (2))
	suffixUAT     = "-UAT"
	suffixPRD     = "-PRD"
)

// hotelIDPattern is an OPERA Cloud Hotel ID as a folder name: letters, digits, _ and -.
var hotelIDPattern = regexp.MustCompile(`^[A-Z0-9][A-Z0-9_-]{0,19}$`)

// Hotel is hotel.json: which hotel and system a folder is for. Fields are in sorted key order.
type Hotel struct {
	Completed *Completion `json:"completed,omitempty"` // "Mark migration complete" (phase 20h)
	Created   string      `json:"created"`
	HotelID   string      `json:"hotelId"`
	// InHouse: "no guests in house" or the accepted differences (phase 62g, verify_inhouse.go).
	InHouse *InHouseDecision `json:"inHouse,omitempty"`
	// Ledgers: per ledger kind, "not used" or its accepted differences (phase 62c, ledgers.go).
	Ledgers     map[string]LedgerDecision `json:"ledgers,omitempty"`
	MappingFrom string                    `json:"mappingFrom"` // the hotel (or, for the first copy, the folder) the mapping came from
	Production  bool                      `json:"production"`
}

// Key is the hotel's folder name, <HotelID>-UAT or <HotelID>-PRD.
func (h Hotel) Key() string { return hotelKey(h.HotelID, h.Production) }

func hotelKey(id string, production bool) string {
	if production {
		return id + suffixPRD
	}
	return id + suffixUAT
}

// HotelCard is what Home and the credentials screen show of a hotel: no secret value, only
// which keys are set (config.EnvStatus). Problem says why its commands are refused ("" = none).
type HotelCard struct {
	// Completed is the "migration complete" mark; PostedSinceComplete: a live post started, or a
	// ledger line was posted (phase 62c), after it, so Verify should run again (the mark stays,
	// phase 20h).
	Completed           *Completion `json:"completed,omitempty"`
	PostedSinceComplete bool        `json:"postedSinceComplete"`
	// OpenSteps: jobs not done in a marked hotel's store (phase 21d). A mark made before the
	// check "No open steps" existed stays, and Verify is asked again. Counted only when marked.
	OpenSteps  int              `json:"openSteps"`
	Env        config.EnvStatus `json:"env"`
	HotelID    string           `json:"hotelId"`
	Key        string           `json:"key"`
	Paths      Paths            `json:"paths"` // fixed by the folder, shown read-only
	Problem    string           `json:"problem"`
	Production bool             `json:"production"`
	Selected   bool             `json:"selected"`
}

// AddHotelRequest is the Add hotel form.
type AddHotelRequest struct {
	ConfirmID   string `json:"confirmId"`   // the Hotel ID typed again when Production is ticked
	HotelID     string `json:"hotelId"`     // the OPERA Cloud Hotel ID
	MappingFrom string `json:"mappingFrom"` // key of the hotel whose mapping is copied
	Production  bool   `json:"production"`  // the "Production system" box
}

// appState is hotels/app.json. Fields are in sorted key order.
type appState struct {
	AI    *AISettings `json:"ai,omitempty"`
	Hotel string      `json:"hotel"` // the selected hotel's key; "" = none
	// The old screens' keys (group, newLayout, layout) went with them in phase 20i; an older
	// file that still holds them loads as before (unknown keys are ignored).
}

// hotelState is a hotel's runs/oxi2ohip-ui.json: its screens' choices and its Post gate, so
// the step bar survives a restart. Fields are in sorted key order.
type hotelState struct {
	ExportFolder   string                 `json:"exportFolder"`
	Gate           gateState              `json:"gate"`
	Reports        map[string]string      `json:"reports,omitempty"`
	Subfolders     map[string]bool        `json:"subfolders,omitempty"`
	Utility        map[string]string      `json:"utility,omitempty"`
	UtilityChecked map[string]string      `json:"utilityChecked,omitempty"`
	UtilityWaiting map[string]waitingFile `json:"utilityWaiting,omitempty"`
}

// gateState is the Post gate of one hotel: per export folder, the fingerprints of its last
// clean online validate and dry run (hashes only, see App.fingerprint).
type gateState struct {
	DryCancel map[string]bool       `json:"dryCancel,omitempty"`
	DryChoice map[string]PostChoice `json:"dryChoice,omitempty"`
	DryRun    map[string]string     `json:"dryRun,omitempty"`
	Forced    map[string]bool       `json:"forced,omitempty"`
	// MapChecked: per folder, the fingerprint of its last mapping check without an error (23e).
	MapChecked map[string]string `json:"mapChecked,omitempty"`
	Validated  map[string]string `json:"validated,omitempty"`
	// Run folders (not fingerprints) of the last dry run and the last Step 5 post of each
	// folder, for the progress totals and the results screen after a restart (phase 20d).
	DryOut   map[string]string `json:"dryOut,omitempty"`
	LastPost map[string]string `json:"lastPost,omitempty"`
}

func (a *App) hotelsPath(elem ...string) string {
	return filepath.Join(append([]string{a.root, hotelsDir}, elem...)...)
}

// hotelPaths are the fixed paths of a hotel folder, all absolute. The catalogue is used only
// once it holds a snapshot (Load cloud lists writes it).
func hotelPaths(dir string) Paths {
	p := Paths{
		Env:      filepath.Join(dir, ".env"),
		Mapping:  filepath.Join(dir, "mapping"),
		Settings: filepath.Join(dir, "settings.json"),
		Store:    filepath.Join(dir, store.StoreDirName, "store.db"),
		Tokens:   filepath.Join(dir, "tokens.csv"),
	}
	if c := filepath.Join(dir, "catalogue"); isSnapshot(c) {
		p.Catalogue = c
	}
	return p
}

// moveHotelStore moves a hotel's job store from runs/ to store/ (phase 34a), once: a folder
// already moved, or without a store, is left as it is. A refused move (a run holds the store,
// or a store is in both places) leaves every file where it was.
func moveHotelStore(dir string) error {
	_, err := store.MoveStore(filepath.Join(dir, "runs", "store.db"), filepath.Join(dir, store.StoreDirName, "store.db"))
	return err
}

func readHotel(dir string) (Hotel, error) {
	var h Hotel
	raw, err := os.ReadFile(filepath.Join(dir, hotelFile))
	if err != nil {
		return h, err
	}
	if err := json.Unmarshal(raw, &h); err != nil {
		return h, fmt.Errorf("%s: %w", hotelFile, err)
	}
	if h.Key() != filepath.Base(dir) {
		return h, fmt.Errorf("%s says %s, the folder is %s", hotelFile, h.Key(), filepath.Base(dir))
	}
	return h, nil
}

// saveHotel changes the selected hotel's hotel.json. edit gets a copy, its Ledgers map included
// (never nil), so the hotel in use only changes once the file is written; refused when another
// hotel than key was selected meanwhile.
func (a *App) saveHotel(key string, edit func(*Hotel)) (Hotel, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.hotel == nil || a.hotel.Key() != key {
		return Hotel{}, errors.New("the hotel was switched meanwhile")
	}
	h := *a.hotel
	h.Ledgers = map[string]LedgerDecision{}
	maps.Copy(h.Ledgers, a.hotel.Ledgers)
	edit(&h)
	if err := writeJSON(filepath.Join(a.hotelsPath(key), hotelFile), h); err != nil {
		return Hotel{}, err
	}
	a.hotel = &h
	return h, nil
}

// ---- loading and saving the state ----

// loadAppState reads hotels/app.json and the selected hotel's own state. A selected hotel whose
// folder is gone leaves no hotel selected (its commands are refused until one is picked).
func (a *App) loadAppState() {
	var s appState
	if raw, err := os.ReadFile(a.hotelsPath(appStateFile)); err == nil {
		json.Unmarshal(raw, &s)
	}
	if s.AI != nil {
		a.ai.settings = *s.AI
	}
	if s.Hotel != "" {
		if h, err := readHotel(a.hotelsPath(s.Hotel)); err == nil {
			a.useHotel(h)
			return
		}
	}
	a.useHotel(Hotel{}) // none
}

// useHotel switches every path and the per-hotel state to h (zero Hotel = none selected); the
// caller holds a.mu or owns a.
func (a *App) useHotel(h Hotel) {
	a.switches++
	a.dropCheckCards() // phase 56b: no cards of the old hotel are kept
	a.exportFolder, a.subfolders = "", nil
	a.utilityFiles, a.reportFiles, a.utilityChecked = nil, nil, nil
	a.utilityWaiting, a.recheck = nil, nil
	a.validated, a.dryRun, a.dryCancel, a.forced = map[string]string{}, map[string]string{}, map[string]bool{}, map[string]bool{}
	a.dryOut, a.lastPost, a.dryChoice = map[string]string{}, map[string]string{}, map[string]PostChoice{}
	a.mapChecked = map[string]string{}
	if h.HotelID == "" {
		a.hotel, a.paths = nil, Paths{}
		return
	}
	a.hotel = &h
	dir := a.hotelsPath(h.Key())
	a.storeMoveErr = ""
	if err := moveHotelStore(dir); err != nil {
		a.storeMoveErr = err.Error()
	}
	a.paths = hotelPaths(dir)
	a.writeMissingOptions()
	var s hotelState
	if raw, err := os.ReadFile(a.hotelStatePath()); err == nil {
		json.Unmarshal(raw, &s)
	}
	a.exportFolder, a.subfolders = s.ExportFolder, s.Subfolders
	a.utilityFiles, a.reportFiles, a.utilityChecked = s.Utility, s.Reports, s.UtilityChecked
	a.utilityWaiting = s.UtilityWaiting
	for m, saved := range map[*map[string]string]map[string]string{&a.validated: s.Gate.Validated, &a.dryRun: s.Gate.DryRun, &a.dryOut: s.Gate.DryOut, &a.lastPost: s.Gate.LastPost, &a.mapChecked: s.Gate.MapChecked} {
		if saved != nil {
			*m = saved
		}
	}
	if s.Gate.DryChoice != nil {
		a.dryChoice = s.Gate.DryChoice
	}
	for m, saved := range map[*map[string]bool]map[string]bool{&a.dryCancel: s.Gate.DryCancel, &a.forced: s.Gate.Forced} {
		if saved != nil {
			*m = saved
		}
	}
}

func (a *App) hotelStatePath() string {
	return filepath.Join(a.hotelsPath(a.hotel.Key()), "runs", "oxi2ohip-ui.json")
}

// saveHotelsState writes hotels/app.json and the selected hotel's state; the caller holds a.mu.
func (a *App) saveHotelsState() error {
	s := appState{}
	ai := a.ai.settings
	s.AI = &ai
	if a.hotel != nil {
		s.Hotel = a.hotel.Key()
	}
	if err := writeJSON(a.hotelsPath(appStateFile), s); err != nil {
		return err
	}
	if a.hotel == nil {
		return nil
	}
	return writeJSON(a.hotelStatePath(), hotelState{
		ExportFolder: a.exportFolder, Subfolders: a.subfolders,
		Utility: a.utilityFiles, Reports: a.reportFiles, UtilityChecked: a.utilityChecked,
		UtilityWaiting: a.utilityWaiting,
		Gate: gateState{Validated: a.validated, DryRun: a.dryRun, DryCancel: a.dryCancel, DryChoice: a.dryChoice, Forced: a.forced, DryOut: a.dryOut,
			LastPost: a.lastPost, MapChecked: a.mapChecked},
	})
}

// writeJSON writes v next to path and renames it, so a crash never leaves half a file.
func writeJSON(path string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteAtomic(path, append(raw, '\n'), 0o644)
}

// ---- the one-time copy of the setup before 20b ----

// SetupHotels turns hotel workspaces on (main calls it once at start). The first time, it copies
// the current setup into hotels/HRSSG-UAT and selects it (decisions.md 2026-11-07 (2)): the
// .env and the token file are copied as files, never read; the originals stay where they are,
// the old state file included. Later starts only read hotels/app.json. A package function so
// Wails does not bind it (phase 20i).
func SetupHotels(a *App) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.hotelsOn {
		return nil
	}
	if fileExists(a.hotelsPath(appStateFile)) {
		a.hotelsOn = true
		a.loadAppState()
		return nil
	}
	h := Hotel{HotelID: legacyHotelID, MappingFrom: a.paths.Mapping, Created: time.Now().Format(time.RFC3339)}
	dst := a.hotelsPath(h.Key())
	if !dirExists(dst) {
		if err := a.copyLegacy(h, dst); err != nil {
			return fmt.Errorf("copy the current setup into %s: %w", filepath.Join(hotelsDir, h.Key()), err)
		}
	} else if existing, err := readHotel(dst); err == nil {
		h = existing
	}
	// What the old state file remembered for the screens moves to the hotel, except the paths
	// (now fixed by the folder) and the Post gate (never saved before).
	export, sub, util, rep := a.exportFolder, a.subfolders, a.utilityFiles, a.reportFiles
	a.hotelsOn = true
	a.useHotel(h)
	if !fileExists(a.hotelStatePath()) { // a hotel folder that already has its own state keeps it
		a.exportFolder, a.subfolders, a.utilityFiles, a.reportFiles = export, sub, util, rep
	}
	return a.saveHotelsState()
}

// copyLegacy copies the files of the current paths into a new hotel folder, built under a
// temporary name and renamed at the end so a failed copy leaves no half hotel behind. Only
// files are copied (byte for byte): nothing is parsed, so no secret is read.
func (a *App) copyLegacy(h Hotel, dst string) error {
	p := a.paths
	tmp, err := os.MkdirTemp(a.hotelsPath(), ".new-")
	if errors.Is(err, fs.ErrNotExist) {
		if err = os.MkdirAll(a.hotelsPath(), 0o755); err == nil {
			tmp, err = os.MkdirTemp(a.hotelsPath(), ".new-")
		}
	}
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	files := []struct{ from, to string }{
		{p.Env, ".env"}, {p.Tokens, "tokens.csv"}, {p.Settings, "settings.json"},
	}
	storeFile := a.abs(p.Store)
	for _, ext := range []string{"", "-wal", "-shm"} {
		files = append(files, struct{ from, to string }{storeFile + ext, filepath.Join(store.StoreDirName, "store.db"+ext)})
	}
	for _, f := range files {
		if f.from == "" || !fileExists(a.abs(f.from)) {
			continue
		}
		if err := copyFile(a.abs(f.from), filepath.Join(tmp, f.to)); err != nil {
			return err
		}
	}
	if err := copyMappingFiles(a.abs(p.Mapping), filepath.Join(tmp, "mapping")); err != nil {
		return err
	}
	if p.Catalogue != "" && dirExists(a.abs(p.Catalogue)) {
		if err := copyTree(a.abs(p.Catalogue), filepath.Join(tmp, "catalogue"), nil); err != nil {
			return err
		}
	}
	// AI sessions, without a handover in flight (that belongs to the windows open now).
	if ai := filepath.Join(store.RunsDir(storeFile), "ai"); dirExists(ai) {
		skip := func(rel string) bool { return rel == "handoff.json" }
		if err := copyTree(ai, filepath.Join(tmp, "runs", "ai"), skip); err != nil {
			return err
		}
	}
	for _, d := range []string{"mapping", "catalogue", "runs", store.StoreDirName} {
		if err := os.MkdirAll(filepath.Join(tmp, d), 0o755); err != nil {
			return err
		}
	}
	if err := writeJSON(filepath.Join(tmp, hotelFile), h); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if b := filepath.Base(dst); b == ".env" || b == "tokens.csv" {
		mode = 0o600
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// copyMappingFiles copies the mapping files (*.json) of a folder; nothing else of it.
func copyMappingFiles(src, dst string) error {
	files, err := filepath.Glob(filepath.Join(src, "*.json"))
	if err != nil {
		return err
	}
	for _, f := range files {
		if err := copyFile(f, filepath.Join(dst, filepath.Base(f))); err != nil {
			return err
		}
	}
	return nil
}

// copyTree copies the regular files under src (skip gets the slash path relative to src).
func copyTree(src, dst string, skip func(rel string) bool) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if skip != nil && skip(filepath.ToSlash(rel)) {
			return nil
		}
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		if !d.Type().IsRegular() {
			return nil // links and devices are not part of a setup
		}
		return copyFile(path, filepath.Join(dst, rel))
	})
}

// ---- the screens: Home, Add hotel, select ----

// Hotels lists the hotel folders for Home, sorted by key. No secret value is read out.
func (a *App) Hotels() ([]HotelCard, error) {
	entries, err := os.ReadDir(a.hotelsPath())
	if errors.Is(err, fs.ErrNotExist) {
		return []HotelCard{}, nil
	}
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	selected := ""
	if a.hotel != nil {
		selected = a.hotel.Key()
	}
	a.mu.Unlock()
	out := []HotelCard{}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		h, err := readHotel(a.hotelsPath(e.Name()))
		if err != nil {
			continue // not a hotel folder
		}
		out = append(out, a.card(h, selected))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

// Hotel is the selected hotel's card; Key is "" when none is selected (or before 20b's setup).
func (a *App) Hotel() HotelCard {
	a.mu.Lock()
	h := a.hotel
	a.mu.Unlock()
	if h == nil {
		return HotelCard{}
	}
	return a.card(*h, h.Key())
}

func (a *App) card(h Hotel, selected string) HotelCard {
	moveErr := moveHotelStore(a.hotelsPath(h.Key()))
	p := hotelPaths(a.hotelsPath(h.Key()))
	c := HotelCard{HotelID: h.HotelID, Key: h.Key(), Production: h.Production, Selected: h.Key() == selected, Paths: p}
	if h.Completed != nil {
		c.Completed = h.Completed
		c.PostedSinceComplete = postedSince(h.Completed, latestPostIn(p.Store))
		if jobs, _, err := jobsIn(p.Store); err == nil {
			c.OpenSteps = len(report.OpenSteps(jobs, nil))
			c.PostedSinceComplete = c.PostedSinceComplete || postedSince(h.Completed, lastLedgerPost(ledgerPostsOf(jobs)))
		}
	}
	env, err := config.ReadEnvStatus(p.Env)
	c.Env = hotelEnvStatus(h, env)
	if err != nil {
		c.Problem = err.Error()
	} else if err := checkHotelEnv(h, env); err != nil {
		c.Problem = err.Error()
	}
	if moveErr != nil && c.Problem == "" {
		c.Problem = moveErr.Error()
	}
	return c
}

// AddHotel creates a hotel folder: hotel.json, a .env holding only the Hotel ID (and, for a
// production system confirmed by typing the Hotel ID again, the production lock), the mapping
// copied from another hotel and empty catalogue/ and runs/. It copies no secret and no
// settings: the credentials are entered on the hotel's OHIP credentials screen, the posting
// settings in step 1. The new hotel is not selected (SelectHotel does that).
func (a *App) AddHotel(req AddHotelRequest) (HotelCard, error) {
	id := strings.ToUpper(strings.TrimSpace(req.HotelID))
	if !hotelIDPattern.MatchString(id) {
		return HotelCard{}, fmt.Errorf("Hotel ID %q: use 1-20 letters, digits, _ and -", req.HotelID)
	}
	if req.Production && strings.ToUpper(strings.TrimSpace(req.ConfirmID)) != id {
		return HotelCard{}, errors.New("type the Hotel ID again to confirm the production system")
	}
	h := Hotel{HotelID: id, Production: req.Production, MappingFrom: req.MappingFrom, Created: time.Now().Format(time.RFC3339)}
	dst := a.hotelsPath(h.Key())
	if dirExists(dst) {
		return HotelCard{}, fmt.Errorf("%s already exists", h.Key())
	}
	others, err := a.Hotels()
	if err != nil {
		return HotelCard{}, err
	}
	var from string
	switch {
	case req.MappingFrom != "":
		for _, o := range others {
			if o.Key == req.MappingFrom {
				from = o.Paths.Mapping
			}
		}
		if from == "" {
			return HotelCard{}, fmt.Errorf("no hotel %q to copy the mapping from", req.MappingFrom)
		}
	case len(others) > 0:
		return HotelCard{}, errors.New("pick the hotel whose mapping is copied")
	}

	if err := os.MkdirAll(a.hotelsPath(), 0o755); err != nil {
		return HotelCard{}, err
	}
	tmp, err := os.MkdirTemp(a.hotelsPath(), ".new-")
	if err != nil {
		return HotelCard{}, err
	}
	defer os.RemoveAll(tmp)
	for _, d := range []string{"mapping", "catalogue", "runs"} {
		if err := os.MkdirAll(filepath.Join(tmp, d), 0o755); err != nil {
			return HotelCard{}, err
		}
	}
	if from != "" {
		if err := copyMappingFiles(from, filepath.Join(tmp, "mapping")); err != nil {
			return HotelCard{}, err
		}
	}
	env := filepath.Join(tmp, ".env")
	if err := config.UpdateEnv(env, map[string]string{config.KeyHotelID: id}); err != nil {
		return HotelCard{}, err
	}
	if h.Production {
		// The only place that writes the production lock (decisions.md 2026-11-07 (10)).
		if err := config.SetAllowProduction(env); err != nil {
			return HotelCard{}, err
		}
	}
	if err := writeJSON(filepath.Join(tmp, hotelFile), h); err != nil {
		return HotelCard{}, err
	}
	if err := os.Rename(tmp, dst); err != nil {
		return HotelCard{}, err
	}
	return a.card(h, ""), nil
}

// SelectHotel switches the app to another hotel: every path, the job store, the mapping, the
// catalogue, the AI sessions and the Post gate. It is refused while a command or an AI answer
// runs, and while the assistant's own window is open (that process works on the hotel it
// started with).
func (a *App) SelectHotel(key string) (HotelCard, error) {
	if key == "" || key != filepath.Base(key) || strings.HasPrefix(key, ".") {
		return HotelCard{}, fmt.Errorf("not a hotel: %q", key)
	}
	h, err := readHotel(a.hotelsPath(key))
	if err != nil {
		return HotelCard{}, fmt.Errorf("hotel %s: %w", key, err)
	}
	if a.mode == ModeAssistant || a.windowOpen(AssistantLockID) {
		return HotelCard{}, errors.New("close the AI assistant's own window first")
	}
	a.ai.mu.Lock()
	aiBusy := a.ai.busy
	a.ai.mu.Unlock()
	a.mu.Lock()
	if a.busy || aiBusy {
		a.mu.Unlock()
		return HotelCard{}, errors.New("another task is running; switch hotels when it is done")
	}
	if !a.hotelsOn {
		a.mu.Unlock()
		return HotelCard{}, errors.New("hotel workspaces are not set up")
	}
	if a.hotel != nil {
		if err := a.saveHotelsState(); err != nil {
			a.mu.Unlock()
			return HotelCard{}, err
		}
	}
	a.useHotel(h)
	err = a.saveHotelsState()
	a.mu.Unlock()
	// The conversation belongs to the hotel it was held in (its folder is that hotel's runs/ai).
	a.AINew()
	if err != nil {
		return HotelCard{}, err
	}
	a.recoverRuns() // a post of this hotel killed earlier is summed up (phase 32d)
	return a.Hotel(), nil
}

// ---- the system rules (hard rule 7, per hotel) ----

// checkHotelEnv refuses a .env that does not fit its hotel folder: a UAT hotel must have a
// UAT address and never the production lock; a production hotel must have both a production
// address and the lock; the Hotel ID must be the folder's. The messages never name the lock key.
func checkHotelEnv(h Hotel, env config.EnvStatus) error {
	if env.HotelID != "" && !strings.EqualFold(env.HotelID, h.HotelID) {
		return fmt.Errorf("the .env is for hotel %s, this folder is for %s", env.HotelID, h.HotelID)
	}
	uatHost := env.Host == "" || config.IsUATHost(env.Host)
	if h.Production {
		if !env.AllowProduction {
			return errors.New("this production hotel is not unlocked for production; add it again with Production system ticked")
		}
		if env.Host != "" && uatHost {
			return fmt.Errorf("%s is a UAT address (oc-test.com); this hotel is the production system", env.Host)
		}
		return nil
	}
	if env.AllowProduction {
		return errors.New("this UAT hotel's .env unlocks production; a UAT hotel never does: remove that line or add the hotel as a production system")
	}
	if !uatHost {
		return fmt.Errorf("%s is not a UAT address (must end in oc-test.com); this hotel is the UAT system", env.Host)
	}
	return nil
}

// hotelEnvStatus rewrites the problems of a hotel's .env so the production lock is never shown
// by name (decisions.md 2026-11-07 (10)).
func hotelEnvStatus(h Hotel, env config.EnvStatus) config.EnvStatus {
	problems := []string{}
	for _, p := range env.Problems {
		if strings.Contains(p, "ALLOW_PRODUCTION") {
			if err := checkHotelEnv(h, env); err != nil {
				p = err.Error()
			} else {
				continue
			}
		}
		problems = append(problems, p)
	}
	env.Problems = problems
	return env
}

// hotelGuard refuses a command when hotel workspaces are on and no hotel is selected, or the
// selected hotel's .env does not fit its system. Before 20b's setup (and in tests) it allows all.
func (a *App) hotelGuard() error {
	a.mu.Lock()
	on, h, p := a.hotelsOn, a.hotel, a.paths
	a.mu.Unlock()
	if !on {
		return nil
	}
	if h == nil {
		return errors.New("no hotel selected: pick or add a hotel on Home")
	}
	env, err := config.ReadEnvStatus(p.Env)
	if err != nil {
		return err
	}
	if err := checkHotelEnv(*h, env); err != nil {
		return fmt.Errorf("%s: %w", h.Key(), err)
	}
	return nil
}

// checkHotelValues refuses connection values that do not fit the selected hotel, before they
// are written: an address of the other system, or another hotel's ID.
func (a *App) checkHotelValues(values map[string]string) error {
	a.mu.Lock()
	on, h := a.hotelsOn, a.hotel
	a.mu.Unlock()
	if !on {
		return nil
	}
	if h == nil {
		return errors.New("no hotel selected: pick or add a hotel on Home")
	}
	if v := strings.TrimSpace(values[config.KeyHotelID]); v != "" && !strings.EqualFold(v, h.HotelID) {
		return fmt.Errorf("this folder is for hotel %s; add hotel %s on Home instead", h.HotelID, v)
	}
	if v := strings.TrimSpace(values[config.KeyURL]); v != "" {
		u, err := url.Parse(v)
		if err != nil || u.Hostname() == "" {
			return fmt.Errorf("%s is not a valid address", config.KeyURL)
		}
		host := u.Hostname()
		uat := config.IsUATHost(host)
		if h.Production && uat {
			return fmt.Errorf("%s is a UAT address (oc-test.com); this hotel is the production system", host)
		}
		if !h.Production && !uat {
			return fmt.Errorf("%s is not a UAT address (must end in oc-test.com); this hotel is the UAT system", host)
		}
	}
	return nil
}
