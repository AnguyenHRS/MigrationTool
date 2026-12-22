package orchestrator

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"oxi2ohip/internal/config"
	"oxi2ohip/internal/ohip"
	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// Cloud is the part of ohip.Client the live post uses; tests pass a fake.
type Cloud interface {
	SearchProfileIDs(ctx context.Context, q ohip.ProfileQuery) ([]string, error)
	GetProfileDetails(ctx context.Context, id string) (json.RawMessage, error)
	ProfileStayCount(ctx context.Context, id string) (int, error)
	CreateProfile(ctx context.Context, op string, body []byte) (string, error)
	FindARAccounts(ctx context.Context, accountNo string) ([]ohip.ARAccount, error)
	CreateARAccount(ctx context.Context, body []byte) (string, error)
	FindReservations(ctx context.Context, extSystem, id string) ([]string, error)
	CreateReservation(ctx context.Context, body []byte) (string, error)
	ReservationRouting(ctx context.Context, reservationID string) ([]ohip.RoutedFolio, error)
	CreateRouting(ctx context.Context, reservationID string, body []byte) error
	ReservationFixedCharges(ctx context.Context, reservationID string) ([]ohip.FixedChargeKey, error)
	CreateFixedCharge(ctx context.Context, reservationID string, body []byte) error
	ItemAvailability(ctx context.Context, start, end string, codes []string) (map[string]map[string]int, error)
	ProfileKeywords(ctx context.Context, profileID string) ([]ohip.KeywordKey, error)
	AddProfileKeywords(ctx context.Context, profileID string, body []byte) error
	ProfileForUpdate(ctx context.Context, id string) (json.RawMessage, error)
	UpdateProfile(ctx context.Context, profileID string, body []byte) error
	ProfilePreferences(ctx context.Context, profileID string) ([]ohip.ProfilePreference, error)
	AddProfilePreferences(ctx context.Context, profileID string, body []byte) error
	ProfileNegotiatedRates(ctx context.Context, profileID string) ([]ohip.NegotiatedKey, error)
	CreateNegotiatedRates(ctx context.Context, body []byte) error
	ProfileRelationships(ctx context.Context, profileID string) ([]ohip.RelationshipKey, error)
	AddProfileRelationship(ctx context.Context, sourceID, targetID string, body []byte) error
	ProfileCommissionAccounts(ctx context.Context, profileID string) ([]ohip.CommissionAccountKey, error)
	AddProfileCommissionAccount(ctx context.Context, profileID string, body []byte) error
	SetProfileCommissionAccount(ctx context.Context, profileID string, body []byte) error
	DeleteProfileCommissionAccount(ctx context.Context, profileID string, k ohip.CommissionAccountKey) error
	// Phase 59d: the deletes of a profile's own steps re-synced on a changed export.
	RemoveProfileKeywords(ctx context.Context, profileID string, body []byte) error
	DeletePreference(ctx context.Context, profileID string, k ohip.PreferenceKey, global bool) error
	DeleteNegotiatedRate(ctx context.Context, profileID string, k ohip.NegotiatedKey) error
	DeleteARAccount(ctx context.Context, accountID string) error
	ProfileCashiering(ctx context.Context, profileID string) ([]ohip.CashieringDetail, error)
	ChangeProfileCashiering(ctx context.Context, profileID string, body []byte) error
	ReservationShares(ctx context.Context, reservationID string) ([]string, error)
	CombineShares(ctx context.Context, mainID string, body []byte) error
	BreakShare(ctx context.Context, reservationID string) error
	FindBlocks(ctx context.Context, code string) ([]ohip.BlockHit, error)
	CreateBlock(ctx context.Context, body []byte) (string, error)
	ChangeBlockStatus(ctx context.Context, blockID string, body []byte) error
	GetAvailability(ctx context.Context, from, to time.Time) (ohip.Availability, error)
	SetBlockAllocation(ctx context.Context, blockID string, body []byte) error
	BlockInventory(ctx context.Context, blockID string, arrival time.Time, nights int) (map[string]map[string]int, error)
	BlockRates(ctx context.Context, blockID string, arrival time.Time, nights int) (map[string]map[string]ohip.BlockRate, error)
	BlockGrid(ctx context.Context, blockID string, arrival time.Time, nights int, criteria ...string) (map[string]map[string]map[string]int, error)
	ReadBlock(ctx context.Context, blockID string) (*ohip.BlockRead, error)
	UpdateBlock(ctx context.Context, blockID string, body []byte) error
	ShiftBlock(ctx context.Context, blockID string, body []byte) error
	BlockReservations(ctx context.Context, blockID string) ([]ohip.BlockReservation, error)
	GetReservationStay(ctx context.Context, reservationID string) (ohip.ReservationStay, error)
	AssignRoom(ctx context.Context, reservationID string, body []byte) error
	CheckIn(ctx context.Context, reservationID string, body []byte) error
	CancelReservation(ctx context.Context, reservationID string, body []byte) (string, error)
	ReinstateReservation(ctx context.Context, reservationID string, body []byte) (json.RawMessage, error)
	FindStayRecords(ctx context.Context, profileID, arrival string) ([]ohip.StayHit, error)
	CreateStayRecord(ctx context.Context, body []byte) (string, error)
	GetStayRecord(ctx context.Context, id string) (ohip.StayHit, error)
	GetReservationRoomStay(ctx context.Context, reservationID string) (json.RawMessage, error)
	GetRatePlan(ctx context.Context, code string) (ohip.RatePlanHit, error)
	CreateRatePlan(ctx context.Context, body []byte) error
	CreateRatePlanSchedules(ctx context.Context, code string, body []byte) error
	UpdateRatePlan(ctx context.Context, code string, body []byte) error
	UpdateRatePlanSchedules(ctx context.Context, code string, body []byte) error
	ReadRatePlan(ctx context.Context, code string) (*ohip.RatePlanDetails, error)
	GetPackage(ctx context.Context, code string) (bool, error)
	CreatePackage(ctx context.Context, code string, body []byte) error
	ReadPackage(ctx context.Context, code string) (json.RawMessage, error)
	UpdatePackage(ctx context.Context, code string, body []byte) error
	UpdateReservation(ctx context.Context, reservationID string, body []byte) error
	ReservationForUpdate(ctx context.Context, reservationID string) (json.RawMessage, error)

	// Restrictions (phase 14c).
	GetRestrictions(ctx context.Context, start, end, ratePlanCode string) ([]ohip.RestrictionHit, error)
	CreateRestriction(ctx context.Context, body []byte) error
	GetBlockRestrictions(ctx context.Context, blockID, start, end string) ([]ohip.RestrictionHit, error)
	CreateBlockRestriction(ctx context.Context, blockID string, body []byte) error
}

// PostOptions configure a live post.
type PostOptions struct {
	Profile     transform.ProfileOptions
	Reservation transform.ReservationOptions // ProfileID is set from the store; HasToken must be set
	Block       transform.BlockOptions       // ProfileID is set from the store
	Package     transform.PackageOptions     // ForecastGroups from the cloud
	Rate        transform.RateOptions        // BaseRate and Package are set from the store
	Restriction transform.RestrictionOptions // block IDs come from the store or the cloud
	Token       TokenFunc                    // nil: no token file, so no card is posted
	// CardNumber gives the number sent for a {{card:...}} placeholder (setting
	// postCardNumbers): the export's number on a production host, the test number of the
	// card type on UAT. Nil: no card number is sent.
	CardNumber TokenFunc
	// UpdateChanged (setting updateChangedRecords): records already in the cloud whose export
	// changed are updated (phase 19); off: they are skipped with a warning.
	UpdateChanged bool
	// ResendUnchanged (setting resendUnchangedRecords, phase 47): a done record whose export is
	// unchanged, or whose version is in OPERA Cloud already, is sent again through the update
	// path. The CLI refuses it with UpdateChanged off. resent counts them (set by Post).
	ResendUnchanged bool
	resent          *resends
	// CreateEmbedded (setting createProfileFromReservationXML, phase 40b): a profile inside a
	// reservation or block file is created from that copy. It uses its file's limit slot, so
	// it is created only for a file the limit takes. Off: never created.
	CreateEmbedded bool
	// runReservations are this run's reservation exports by V5 ID, set by Post: a block shift
	// moves the block's reservations only when their exports are in the run (phase 19f).
	runReservations map[string]reservationSource
	Workers         int
	Store           *store.Store // read-write
	Cloud           Cloud
	MatchFields     []string // settings profileMatchFields
	ARAccounts      bool     // settings arAccounts
	ARType          string   // settings arAccountType
	// AddARAddress (setting addMissingARAddress, phase 53): a cloud profile without the AR
	// address gets the V5 primary address added as one before its AR account is created.
	AddARAddress bool
	// ARPlaceholderText (setting missingARAddressText, phase 53b): with AddARAddress, a V5
	// profile without any address gets an AR address with only this line; "" = none.
	ARPlaceholderText string
	// StampType is the keyword type of the V5 ID stamp (setting v5IdKeywordType, phase 22b);
	// "" = no stamp search. The stamp itself is added by the transform (ProfileOptions).
	StampType string
	// CombineShares runs the share post-phase (settings combineShares). Off: no share call.
	CombineShares bool
	// CheckIn runs the check-in post-phase (settings checkIn), after the shares. Off: no
	// check-in call. Needs Reservation.BusinessDate.
	CheckIn bool
	// CheckInIgnoreWarnings: postCheckIn with ignoreWarnings true (settings
	// checkInIgnoreWarnings).
	CheckInIgnoreWarnings bool
	// ForceAssignRoom: every postRoomAssignment with all the override flags (settings
	// forceAssignRoom, phase 46a); each room so assigned is reported.
	ForceAssignRoom bool
	// CancellationSync runs the cancel post-phase (settings cancellationSync), last: a
	// reservation cancelled in V5 is cancelled in the cloud. Off: no cancel call. Must match
	// Reservation.CancellationSync.
	CancellationSync bool
	// VerifyDelays are the waits before each verify after a create with an unknown outcome;
	// their count bounds the creates per job and run. Nil: DefaultVerifyDelays.
	VerifyDelays []time.Duration
	// Log receives one line per finished job (V5 ID, outcome, cloud ID; never a body).
	Log func(format string, args ...any)
	// Trail receives each finished record and every problem as soon as it is known (post.log
	// and problems.jsonl of the run, phase 32d); nil: none.
	Trail *Trail
	// Limit (post --limit, phase 20d): at most Limit files have their own records written
	// (created, updated or cancelled), in plan order; 0 = no limit. A profile inside a
	// reservation or block file is created only with CreateEmbedded, limit or not.
	Limit int
	// gate is set by Post from Limit and the context's Control.
	gate *recordGate
	// waitMain is set by Post with combineShares on: the joining share legs that are not
	// created until their main leg is in OPERA Cloud (phase 21b), V5 ID -> the main leg's.
	waitMain map[string]string
}

// DefaultVerifyDelays: wait before searching for a create whose answer was lost, so the
// cloud's search sees the new record. Two verifies, then the job stays inflight for the
// next run.
var DefaultVerifyDelays = []time.Duration{5 * time.Second, 20 * time.Second}

// PostCounts are the profile outcomes of a run. Fields are in sorted key order.
type PostCounts struct {
	Created          int `json:"created"`
	Failed           int `json:"failed"`                 // this run, or earlier and the file is unchanged
	FromReservations int `json:"fromReservations"`       // of created + matched: from an embedded copy
	Invalid          int `json:"invalid"`                // not posted: error problems
	Matched          int `json:"matched"`                // an identical cloud profile exists; its ID is used
	Skipped          int `json:"skipped"`                // done in an earlier run
	Superseded       int `json:"superseded,omitempty"`   // older messages, not posted (phase 59a; older than OPERA Cloud, 59b)
	Unfinished       int `json:"unfinished"`             // outcome unknown; verified on the next run
	UpdateFailed     int `json:"updateFailed,omitempty"` // of Failed: in OPERA Cloud already, the update refused (phase 41b)
	Updated          int `json:"updated,omitempty"`      // in the cloud already, updated from a newer export (phase 19)
}

// ARCounts are the AR account outcomes of a run. Fields are in sorted key order.
type ARCounts struct {
	Created    int `json:"created"`
	Existing   int `json:"existing"` // already on the profile (this or an earlier run)
	Failed     int `json:"failed"`
	Unfinished int `json:"unfinished"`
	Updated    int `json:"updated,omitempty"` // a changed export deleted values V5 no longer has (phase 59d)
	Waiting    int `json:"waiting,omitempty"` // relationships: the other profile has no cloud ID yet
}

// PostResult is the outcome of a live post.
type PostResult struct {
	Profiles       PostCounts
	ARAccounts     ARCounts
	Reservations   ResCounts
	Routing        ARCounts               // reservations with routing: posted, already there, failed, unfinished
	RoomRouting    *RoomRoutingCounts     // reservations routing to another reservation (phase 17l); nil when none does
	FixedCharges   *ARCounts              // reservations with fixed charges (phase 17c); nil when none has any
	Keywords       *ARCounts              // profiles with keywords (phase 17e); nil when none has any
	Preferences    *ARCounts              // profiles with preferences (phase 17r); nil when none has any
	Negotiated     *ARCounts              // profiles with negotiated rates (phase 17g); nil when none has any
	Commissions    *ARCounts              // travel-agent commission accounts (phase 17m); nil when none is sent
	ProfileRouting *ARCounts              // profiles with routing codes (phase 31a); nil when none has any
	Relationships  *ARCounts              // profile relationships (phase 17t); nil when no profile has one
	Shares         *ShareCounts           // nil when the combineShares post-phase is off
	CheckIns       *CheckInCounts         // nil when the checkIn post-phase is off
	Cancels        *CancelCounts          // nil when the cancellationSync post-phase is off
	Stays          *ResCounts             // nil when the run has no stay files
	BlockLinks     *BlockLinkCounts       // nil when the store has no block link
	Blocks         *BlockCounts           // nil when the run has no block files
	Rates          *RateCounts            // nil when the run has no rate files
	Packages       *PackageCounts         // nil when the run has no package files
	Restrictions   *RestrictionPostCounts // nil when the run has no restriction files
	// Changed is the number of files set aside into UPDATE (Update changed records = No).
	Changed int
	// Limit is the post --limit of the run (0: none); NotSent counts per kind the records kept
	// back by the limit or a stop (nothing sent; the next run takes them). Stopped: the user
	// stopped the run, so the post-phases were left for the next run.
	Limit   int
	NotSent map[string]int
	Stopped bool
	// Files is each XML file of the run and its outcome (FileSuccess, FileFailed, FilePending,
	// FileNotSent, FileIgnore, FileUpdate),
	// for sorting the export folder; written to files.json.
	Files map[string]string
	// FileKinds counts the processed files per kind of their own record, FilesProcessed all of
	// them (phase 39c): the kinds add up to the files the sort moves into a folder.
	FileKinds      map[string]*FileKindCounts
	FilesProcessed int
	Problems       []Issue
}

type outcome int

const (
	outCreated outcome = iota
	outMatched
	outSkipped
	outFailed
	outInvalid
	outUnfinished
	outNone    // no AR account to make
	outWaiting // reservation: a profile it needs has no cloud ID yet
	outPast    // reservation: departs by the business date, not migrated (Ignore)
	outUpdated // in the cloud already, updated from a newer export (phase 19)
	outChanged // in the cloud already, export changed, not updated: the file goes to UPDATE
	outNotSent // kept back by post --limit or a stop: nothing sent, the next run takes it (phase 20d)
	outIgnored // block: status Cancel, Lost or Refused in OPERA Cloud, not migrated (Ignore, phase 28b)
	// outUpdateFailed: in OPERA Cloud already, the update from a newer export was refused or read
	// back different (phase 37c): counted as failed, the file goes to UPDATE (phase 37f).
	outUpdateFailed
)

// jobResult is written by exactly one worker into its own slot. Reservation jobs use
// profile for their own outcome.
type jobResult struct {
	profile, ar outcome
	routing     outcome // reservation jobs only
	fixed       outcome // reservation jobs only: its fixed charges (phase 17c)
	keywords    outcome // profile jobs only: its keywords (phase 17e)
	preferences outcome // profile jobs only: its preferences (phase 17r)
	negotiated  outcome // profile jobs only: its negotiated rates (phase 17g)
	commission  outcome // profile jobs only: its commission account (phase 17m)
	// profileRouting: profile jobs only: its routing codes (phase 31a)
	profileRouting outcome
	problems       []Issue
	// clean: profile jobs only: created clean in this run (phase 32o), see readFirst.
	clean bool
	// limitSkipped: profile jobs only: a profile inside a reservation or block file not created
	// because the post has a record limit (user 2026-11-07); its file is sorted by limitFailed.
	limitSkipped bool
	// reinstated: reservation jobs only: reinstated in OPERA Cloud this run (phase 59f).
	reinstated bool
}

// Post creates the profiles of files in OPERA Cloud, each with its AR account when the
// profile has an AR number, then, once all profiles are finished, the reservations, each
// through a pool of opt.Workers. Every create is preceded by the duplicate search (profiles:
// identity; reservations: PMSID), so a job left inflight by a crash is verified, never
// re-created blindly.
func Post(ctx context.Context, files []string, opt PostOptions) (*PostResult, error) {
	files = append([]string(nil), files...)
	sort.Strings(files)
	if opt.VerifyDelays == nil {
		opt.VerifyDelays = DefaultVerifyDelays
	}
	if opt.Log == nil {
		opt.Log = func(string, ...any) {}
	}
	if ControlFrom(ctx) == nil {
		ctx = WithControl(ctx, NewControl()) // a store failure must be able to stop the run
	}
	opt.gate = newRecordGate(ControlFrom(ctx), opt.Limit)
	opt.resent = &resends{}
	defer ControlFrom(ctx).Posting()()
	storeErr := stopOnStoreFailure(ctx, opt.Store)
	defer opt.Store.OnWriteError(nil)
	// A small limit is a test post ("post 1 record, check it in OPERA Cloud"): it must be
	// exactly the first n records in plan order, so one at a time. A larger limit is a real
	// batch (the Post step always sends a number, "Post the rest" included), so it keeps the
	// setting workers: the gate still lets at most n files through, but with several workers
	// a record may overtake one at most workers-1 places before it, which then waits for the
	// next post (user, 2026-11-21: a 4999-record post ran with one worker).
	if opt.Limit > 0 && opt.Limit <= opt.Workers {
		opt.Workers = 1
	}
	// Update changed records = No: files whose records are in the cloud already and changed
	// are set aside (UPDATE) before anything is read or sent, for a later batch (phase 19).
	// The older messages of a profile or block set aside leave the run with it, for Ignore (59a).
	files, changed, olderAside := withoutChanged(ctx, opt, files)
	profiles, reservations, blocks, stays, rates, problems := collectSourcesSkipping(ctx, files, opt.Reservation, blockSkip(opt.Block))
	pkgs, pkgIssues := collectPackages(ctx, files)
	// Phase 39c: each file's kind and own records, and which were in OPERA Cloud before the post;
	// an export older than OPERA Cloud's version counts as processed (Ignore).
	recs := mainRecords(profiles, reservations, blocks, stays, rates, pkgs)
	// Phase 59b: an export older than the version in OPERA Cloud leaves the run, for Ignore.
	older, err := dropOlder(ctx, opt.Store, &profiles, &reservations, &blocks, &stays, &rates, &pkgs)
	if err != nil {
		return nil, err
	}
	opt.Reservation.SkippedBlocks = skippedBlocks(ctx, blocks, opt.Block, opt.Store)
	res := &PostResult{Problems: opt.Trail.add(nil, append(append(append(changedIssues(changed), olderAside...), problems...), older.issues...)...), Changed: len(changed), Limit: opt.Limit}
	defer func() {
		res.Stopped = opt.gate.stopped()
		if w := resendWarning(opt.resent.count(), "sent"); w != "" {
			res.Problems = opt.Trail.add(res.Problems, Issue{Entity: "run", Severity: transform.SeverityWarning, Problem: w})
		}
		if err := storeErr(); err != nil {
			res.Problems = opt.Trail.add(res.Problems, Issue{Entity: "store", Severity: transform.SeverityError,
				Problem: "the job store could not be written (" + err.Error() + "); the run stopped after the current records, the next run checks them"})
		}
	}()
	outcomes := newFileOutcomes(files)
	own := ownRecords(profiles, reservations, blocks)
	limitSkipped := map[string]bool{} // files with a profile inside not created because of the limit
	for f := range changed {
		outcomes[f] = FileUpdate
		opt.Log("file %s: %s", f, ChangedProblem(changed[f]))
	}
	for _, i := range olderAside {
		outcomes[i.File] = FileIgnore
		opt.Log("file %s: %s", i.File, i.Problem)
	}
	opt.runReservations = runReservationsOf(reservations)
	for _, r := range reservations {
		res.Reservations.Superseded += len(r.superseded)
	}
	for _, p := range problems {
		if p.Severity == transform.SeverityError {
			outcomes.set(p.File, FileFailed) // not readable or not usable: not posted, fixed in the file or the mapping
		}
	}
	for _, i := range older.issues {
		opt.Log("%s %s: %s", i.Entity, i.SrcID, i.Problem)
	}
	for f := range older.ignore {
		outcomes[f] = FileIgnore // never posted: not in Failed or Pending, where it could be posted later
	}

	hashes := fileHashes{}
	res.Problems = opt.Trail.add(res.Problems, pkgIssues...)
	opt.filesTotal(filesToTake(files, len(changed)+len(older.ignore), opt.Limit))
	runFiles := recordFiles(ctx, opt, profiles, reservations, blocks, stays, rates, pkgs, &hashes)
	// The older exports are recorded too: the RawFile view shows each file the run read.
	runFiles = append(runFiles, recordFiles(ctx, opt, older.profiles, older.reservations, older.blocks, older.stays, older.rates, older.pkgs, &hashes)...)
	if len(changed) > 0 {
		// Files set aside are recorded too, so the old tool's RawFile view shows each such
		// version as NotUpdated (parsed only, never transformed).
		aside := make([]string, 0, len(changed)+len(olderAside))
		for f := range changed {
			aside = append(aside, f)
		}
		for _, i := range olderAside {
			aside = append(aside, i.File)
		}
		sort.Strings(aside)
		ap, ar, ab, as, art, _ := collectSources(ctx, aside, opt.Reservation)
		apk, _ := collectPackages(ctx, aside)
		runFiles = append(runFiles, recordFiles(ctx, opt, ap, ar, ab, as, art, apk, &hashes)...)
	}
	defer func() {
		// Only this run's files: the hotel's other RawFile rows cannot have changed (phase 32g).
		if err := opt.Store.UpdateRunFileStatuses(context.Background(), runFiles); err != nil {
			opt.Log("warning: file statuses not updated: %v", err)
		}
	}()
	locks := &keyedLocks{}
	results := make([]jobResult, len(profiles))
	profilePanic := func(i int, p any) {
		results[i] = panicResult(store.EntityProfile, profiles[i].file, profiles[i].v5, p)
		opt.event("profile", profiles[i].v5, profiles[i].file, results[i])
	}
	opt.stage("profiles", len(profiles))
	runPoolOnPanic(ctx, opt.Workers, len(profiles), func(ctx context.Context, i int) {
		if opt.closed(profiles[i].file) {
			results[i] = notSentResult()
		} else {
			results[i] = postProfile(ctx, profiles[i], hashes.of(profiles[i].file), locks, opt)
		}
		if !profiles[i].embedded {
			opt.event("profile", profiles[i].v5, profiles[i].file, results[i])
			return
		}
		opt.embeddedEvent(profiles[i].file, results[i])
		if results[i].profile != outNotSent {
			// Not a record of its file for the screen, but a record of the store: post.log
			// has a line for it too (phase 32d).
			opt.Trail.Record("profile", profiles[i].v5, profiles[i].file, outcomeName(results[i].profile), results[i].problems)
		}
	}, profilePanic)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for i, r := range results {
		res.Problems = append(res.Problems, r.problems...) // in the trail with its record
		res.Profiles.add(r.profile, profiles[i].embedded)
		if !profiles[i].embedded {
			res.notSent("profiles", r.profile)
		}
		res.ARAccounts.add(r.ar)
		if r.keywords != outNone {
			if res.Keywords == nil {
				res.Keywords = &ARCounts{}
			}
			res.Keywords.add(r.keywords)
		}
		if r.preferences != outNone {
			if res.Preferences == nil {
				res.Preferences = &ARCounts{}
			}
			res.Preferences.add(r.preferences)
		}
		if r.commission != outNone {
			if res.Commissions == nil {
				res.Commissions = &ARCounts{}
			}
			res.Commissions.add(r.commission)
		}
		if r.profileRouting != outNone {
			if res.ProfileRouting == nil {
				res.ProfileRouting = &ARCounts{}
			}
			res.ProfileRouting.add(r.profileRouting)
		}
		// A profile embedded in a reservation or block file is not that file's own record: its
		// create only makes the file wait, and its extra steps do not touch the file's outcome
		// (decisions.md 2026-11-06); their errors stay in the problems.
		f := profiles[i].file
		if profiles[i].embedded {
			if r.limitSkipped {
				// Not "not sent": the file itself may be taken; limitFailed sorts it at the end.
				limitSkipped[f] = true
				continue
			}
			outcomes.noteEmbedded(f, r.profile)
			continue
		}
		outcomes.note(f, r.profile)
		for _, o := range []outcome{r.commission, r.profileRouting, r.preferences, r.ar, r.keywords} {
			outcomes.note(f, o)
		}
	}

	// Packages, after the profiles, before the rates that reference them. A superseded version
	// goes to Ignore at the end (phase 59i).
	var pkgRun *packageRun
	if len(pkgs) > 0 {
		opt.stage("packages", len(pkgs))
		counts, presults, run := postPackages(ctx, pkgs, &hashes, opt)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		res.Packages, pkgRun = &counts, run
		for i, r := range presults {
			res.Problems = append(res.Problems, r.problems...)
			res.notSent("packages", r.profile)
			f := pkgs[i].file
			switch r.profile {
			case outNone: // every detail ended before the business date: set aside
				outcomes.set(f, FileIgnore)
			case outCreated, outMatched, outSkipped, outUpdated:
				outcomes.set(f, FileSuccess)
			default:
				outcomes.note(f, r.profile)
			}
		}
	}

	// Rates, after the profiles, before the blocks and reservations that use rate codes. A
	// superseded version goes to Ignore at the end (phase 59i; was: shares the newest one's
	// outcome, 2026-10-25).
	if len(rates) > 0 {
		opt.stage("rates", len(rates))
		counts, rresults := postRates(ctx, rates, pkgRun, &hashes, opt)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		res.Rates = &counts
		for i, r := range rresults {
			res.Problems = append(res.Problems, r.problems...)
			res.notSent("rates", r.profile)
			outcomes.note(rates[i].file, r.profile)
		}
	}

	// Negotiated rates (phase 17g), after the rates they name, before the reservations that
	// may be booked on them. After a stop they wait for the next run, as every post-phase.
	if opt.gate.stopped() {
		// nothing: the extra steps of the profiles already in the cloud are tried next run
	} else if counts, nresults := postNegotiatedRates(ctx, profiles, results, &hashes, opt); counts != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		res.Negotiated = counts
		for i, r := range nresults {
			res.Problems = opt.Trail.add(res.Problems, r.problems...)
			if !profiles[i].embedded {
				outcomes.note(profiles[i].file, r.negotiated)
			}
		}
	}

	// Profile relationships (phase 17t), once every profile of the run is done.
	if opt.gate.stopped() {
		// left for the next run
	} else if counts, rresults := postRelationships(ctx, profiles, &hashes, opt); counts != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		res.Relationships = counts
		for _, r := range rresults {
			res.Problems = opt.Trail.add(res.Problems, r.problems...)
			outcomes.note(r.file, r.out)
		}
	}

	// Blocks, after every profile (their profiles come from the store), before the
	// reservations that link to them.
	if len(blocks) > 0 {
		bresults := make([]jobResult, len(blocks))
		blockPanic := func(i int, p any) {
			bresults[i] = panicResult(store.EntityBlock, blocks[i].file, blocks[i].code, p)
			opt.event("block", blocks[i].code, blocks[i].file, bresults[i])
		}
		opt.stage("blocks", len(blocks))
		runPoolOnPanic(ctx, opt.Workers, len(blocks), func(ctx context.Context, i int) {
			if opt.closed(blocks[i].file) {
				bresults[i] = notSentResult()
			} else {
				bresults[i] = postBlock(ctx, blocks[i], hashes.of(blocks[i].file), opt)
			}
			opt.event("block", blocks[i].code, blocks[i].file, bresults[i])
		}, blockPanic)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		res.Blocks = &BlockCounts{}
		for i, r := range bresults {
			res.Problems = append(res.Problems, r.problems...)
			res.Blocks.add(r.profile)
			res.notSent("blocks", r.profile)
			outcomes.note(blocks[i].file, r.profile)
		}
	}

	// Restrictions, after the rates and blocks they name, before the reservations.
	if rs := collectRestrictions(ctx, files); len(rs) > 0 {
		counts, issues := postRestrictions(ctx, rs, &hashes, outcomes, opt)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		res.Restrictions = &counts
		res.Problems = opt.Trail.add(res.Problems, issues...)
	}

	// Reservations, after every profile and block: their cloud IDs come from the store.
	type resJob struct {
		src reservationSource
		rid string
	}
	var jobs []resJob
	seen := map[string]string{}    // V5 reservation ID -> first file
	dupOf := map[string][]string{} // first file -> the files of the same V5 reservation ID after it
	var cancelled []reservationSource
	var sc sharerScope
	runRes := reservations // before the cancel split: their older messages go to Ignore (59i)
	if opt.CancellationSync {
		// What V5 still holds, read before the split: a sharer it holds is not cancelled with its
		// main guest (phase 58b).
		if hasCancelled(reservations) {
			// An older export left out (59b) is still held: V5 has it, in a newer version.
			sc = newSharerScope(reservations, asideSources(ctx, changed, opt.Reservation), older.reservations)
		}
		var issues []Issue
		var ignored map[string]outcome
		reservations, cancelled, issues, ignored = splitCancelled(reservations, opt.Reservation)
		res.Problems = opt.Trail.add(res.Problems, issues...)
		for f, o := range ignored {
			outcomes.note(f, o)
			if o == outIgnored {
				res.Reservations.Superseded++ // a cancellation V5 reinstated after (phase 59f)
			}
		}
	}
	for _, r := range reservations {
		rid := strings.TrimSpace(r.res.ReservationID)
		if first, dup := seen[rid]; dup && rid != "" {
			// Another message of a reservation already in the run: not posted, and sorted with
			// the file that is, as a superseded version (phase 39b, user).
			res.Problems = opt.Trail.add(res.Problems, Issue{Entity: store.EntityReservation, File: r.file, SrcID: rid, Problem: "same V5 reservation ID as " + first + "; this file is not posted and goes where " + first + " goes", Severity: transform.SeverityWarning})
			dupOf[first] = append(dupOf[first], r.file)
			continue
		}
		seen[rid] = r.file
		jobs = append(jobs, resJob{src: r, rid: rid})
	}
	var all []reservationSource
	for _, j := range jobs {
		all = append(all, j.src)
	}
	rids := make([]string, len(jobs))
	for i, j := range jobs {
		rids[i] = j.rid
	}
	var units [][]int
	var pairOf map[int]sharePair
	if opt.CombineShares {
		// A joining leg that will not be combined keeps its room (phase 18b, 18c).
		set := pairShares(all, opt.Reservation, reservationInCloud(ctx, opt.Store))
		keep := set.keepRoom
		opt.Reservation.ShareKeepsRoom = func(rid string) bool { return keep[rid] }
		opt.waitMain = set.waitMain
		// A share with every leg in the run is one unit: main leg first (phase 38b).
		units, pairOf = shareUnits(rids, set.pairs)
	} else {
		for i := range jobs {
			units = append(units, []int{i})
		}
	}
	rresults := make([]jobResult, len(jobs))
	filled := make([]bool, len(jobs))
	combined := make([]*jobResult, len(jobs)) // shares joined in the pool, at the joining leg
	reservationPanic := func(u int, p any) {
		for _, i := range units[u] {
			if !filled[i] {
				rresults[i] = panicResult(store.EntityReservation, jobs[i].src.file, jobs[i].rid, p)
				opt.event("reservation", jobs[i].rid, jobs[i].src.file, rresults[i])
			}
		}
	}
	opt.stage("reservations", len(jobs))
	runPoolOnPanic(ctx, opt.Workers, len(units), func(ctx context.Context, u int) {
		postUnit(ctx, units[u], pairOf, all, rids, &hashes, locks, opt, rresults, filled, combined)
	}, reservationPanic)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Shares joined in the pool are counted here, so a stop that skips the post-phases keeps
	// them; the share post-phase leaves those pairs out.
	unitShared := map[string]bool{}
	var unitShares ShareCounts
	for i, r := range combined {
		if r != nil {
			unitShares.add(r.profile)
			res.Problems = opt.Trail.add(res.Problems, r.problems...)
			unitShared[sharePairKey(pairOf[i].mainID, pairOf[i].joinID)] = true
		}
	}
	if len(unitShared) > 0 {
		res.Shares = &unitShares
	}
	for i, r := range rresults {
		res.Problems = append(res.Problems, r.problems...)
		res.Reservations.add(r.profile)
		if r.reinstated {
			res.Reservations.Reinstated++
		}
		res.notSent("reservations", r.profile)
		res.Routing.add(r.routing)
		if r.fixed != outNone {
			if res.FixedCharges == nil {
				res.FixedCharges = &ARCounts{}
			}
			res.FixedCharges.add(r.fixed)
		}
		outcomes.note(jobs[i].src.file, r.profile)
		outcomes.note(jobs[i].src.file, r.routing)
		outcomes.note(jobs[i].src.file, r.fixed)
	}

	// Block links, after every block and reservation: reservations posted before their block
	// existed get it now (decisions.md 2026-10-22).
	// After a stop every post-phase (block links, room routing, shares, check-ins) waits for the
	// next run: the user asked for nothing new to start (phase 20d).
	stopped := opt.gate.stopped()
	if !stopped {
		opt.stage("steps", 0) // block links, room routing, shares, check-ins: counted at the end
		links, issues, err := linkBlocks(ctx, opt)
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		res.BlockLinks = links
		res.Problems = opt.Trail.add(res.Problems, issues...)
	}

	// Post-phases, after every reservation: a share needs both legs in the cloud, and a
	// check-in comes after the share (the share step puts the joining leg in the room). A
	// stay that is over was never posted, so it has no share or check-in either.
	var srcs []reservationSource
	for _, j := range jobs {
		if _, past := transform.ReservationPast(j.src.res, opt.Reservation); !past {
			srcs = append(srcs, j.src)
		}
	}
	// Room routing (phase 17l), before the shares: the target may be created later in the run.
	if stopped {
		// left for the next run
	} else if counts, issues := roomRoutings(ctx, srcs, &hashes, locks, opt); counts != (RoomRoutingCounts{}) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		res.RoomRouting = &counts
		res.Problems = opt.Trail.add(res.Problems, issues...)
	}
	if opt.CombineShares && !stopped {
		counts, issues := combineShares(ctx, all, &hashes, opt, unitShared) // a partner whose stay is over is reported
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		counts.plus(unitShares)
		res.Shares = &counts
		res.Problems = opt.Trail.add(res.Problems, issues...)
	}
	if opt.CheckIn && !stopped {
		counts, issues := checkIns(ctx, srcs, &hashes, opt)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		res.CheckIns = &counts
		res.Problems = opt.Trail.add(res.Problems, issues...)
	}
	if opt.CancellationSync {
		opt.stage("cancels", len(cancelled))
		counts, results := cancels(ctx, cancelled, sc, &hashes, opt)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		res.Cancels = &counts
		for _, r := range results {
			res.Problems = append(res.Problems, r.problems...)
			res.notSent("cancels", r.profile)
			outcomes.note(r.file, r.profile)
		}
	}
	// Stays, last: they need their profiles only and change nothing the others read.
	if len(stays) > 0 {
		opt.stage("stays", len(stays))
		counts, results := postStays(ctx, stays, &hashes, opt)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		res.Stays = &counts
		for i, r := range results {
			res.Problems = append(res.Problems, r.problems...)
			res.notSent("stays", r.profile)
			outcomes.note(stays[i].file, r.profile)
		}
	}
	// No file is Success while a step it needs is open (phase 21a). After a stop the steps
	// that did not start get their job here, so the store tells what the next run takes.
	needed := neededSteps(srcs, all, opt)
	if stopped {
		if err := parkNotStarted(ctx, needed, &hashes, opt); err != nil {
			return nil, err
		}
	}
	outcomes.notePostPhases(ctx, opt.Store, needed)
	outcomes.settleInCloud(ctx, opt.Store, own)
	outcomes.limitFailed(ctx, opt.Store, own, limitSkipped)
	// Older messages of a profile, block, reservation, rate or package go to Ignore (phases 59a,
	// 59i; user 2026-12-06): never posted, so never in Failed, Pending or UPDATE where they could
	// be posted alone later. The reservations are the run's before the cancel split, so the older
	// messages of one not created (its cancellation cannot be posted) go too.
	kept := keptFiles(profiles, runRes, blocks, stays, rates, pkgs)
	for _, p := range profiles {
		outcomes.ignoreOlder(kept, p.superseded)
	}
	for _, b := range blocks {
		outcomes.ignoreOlder(kept, b.superseded)
	}
	for _, r := range runRes {
		outcomes.ignoreOlder(kept, r.superseded)
	}
	for _, r := range rates {
		outcomes.ignoreOlder(kept, r.superseded)
	}
	for _, p := range pkgs {
		outcomes.ignoreOlder(kept, p.superseded)
	}
	// A file of the same V5 reservation ID that is not one of its versions follows the one posted
	// (phase 39b).
	for first, dups := range dupOf {
		outcomes.follow(first, dups)
	}
	older.count(res, profiles, blocks)
	res.Files = outcomes.result()
	res.FileKinds, res.FilesProcessed = fileKindCounts(res.Files, recs)
	opt.folders(res.Files)
	return res, nil
}

// splitCancelled picks, with cancellationSync on, the file each reservation cancelled in V5
// is cancelled from (the first by name; a later copy of the same cancellation is a warning,
// and its file is noted as done in ignored). The reservations returned are the ones to create:
// a cancelled one only when the run has no other file for its V5 reservation ID, so a reserved
// and a cancelled file are no duplicate. A reservation whose cancellation cannot be posted (no
// or an unmapped reason) is not created at all: it would stay active in the cloud. The cancel
// post-phase reports why. The live post and the dry run use the same rule.
func splitCancelled(all []reservationSource, opt transform.ReservationOptions) (create, cancel []reservationSource, issues []Issue, ignored map[string]outcome) {
	ignored = map[string]outcome{}
	others := map[string]bool{}  // V5 reservation IDs with a file that is not cancelled
	first := map[string]string{} // V5 reservation ID -> its cancelled file
	blocked := map[string]bool{} // V5 reservation IDs whose cancellation has errors
	past := func(r reservationSource) bool {
		_, p := transform.ReservationPast(r.res, opt)
		return p
	}
	// Phase 59f: a cancellation older than an active message of the run is not sent (V5
	// reinstated the reservation); its file goes to Ignore.
	reinstated := reinstatedCancels(all, opt)
	for _, r := range all {
		if i, ok := reinstated[r.file]; ok {
			issues = append(issues, i)
			ignored[r.file] = outIgnored
		}
	}
	for _, r := range all {
		rid := strings.TrimSpace(r.res.ReservationID)
		if past(r) {
			continue // the stay is over: neither created nor cancelled (Ignore)
		}
		if !transform.Cancelled(r.res) {
			others[rid] = true
			continue
		}
		if _, ok := reinstated[r.file]; ok {
			continue
		}
		if f, dup := first[rid]; dup && rid != "" {
			issues = append(issues, Issue{Entity: store.EntityReservation, File: r.file, SrcID: rid, Field: cancelStatusField,
				Problem: "same cancelled V5 reservation as " + f + "; this file is ignored", Severity: transform.SeverityWarning})
			ignored[r.file] = outSkipped
			continue
		}
		first[rid] = r.file
		cancel = append(cancel, r)
		if _, ps, _ := transform.Cancel(r.res, opt); transform.HasErrors(ps) {
			blocked[rid] = true
		}
	}
	for _, r := range all {
		rid := strings.TrimSpace(r.res.ReservationID)
		cancelled := transform.Cancelled(r.res)
		switch {
		case past(r):
			create = append(create, r) // reported and counted as past by the create
		case reinstated[r.file].File != "":
			// active again in V5: the newer message is created or updated, nothing is cancelled
		case cancelled && (first[rid] != r.file || others[rid]):
			// a later copy, or the run has the reservation's own file to create it from
		case blocked[rid]:
			if !cancelled {
				issues = append(issues, Issue{Entity: store.EntityReservation, File: r.file, SrcID: rid, Field: cancelStatusField,
					Problem: "not created: its cancellation in " + first[rid] + " cannot be posted", Severity: transform.SeverityError})
				ignored[r.file] = outInvalid
			}
		default:
			create = append(create, r)
		}
	}
	return create, cancel, issues, ignored
}

// reinstatedCancels are the cancelled messages of a run older than an active message of the same
// reservation, by file, with their warning (phase 59f, decisions.md 2026-12-08, Q2): V5 sends a
// reinstatement as an active message with a higher OXI label than the cancellation, nothing else
// tells them apart, so the cancel is sent only when it is the newer. A label 0 on either side
// keeps the rule before 59f (the pair is created, then cancelled). Stays that are over are left
// out, as splitCancelled leaves them.
func reinstatedCancels(all []reservationSource, opt transform.ReservationOptions) map[string]Issue {
	active := map[string]int64{} // V5 reservation ID -> the highest label of its active messages
	past := func(r reservationSource) bool {
		_, p := transform.ReservationPast(r.res, opt)
		return p
	}
	for _, r := range all {
		if !past(r) && !transform.Cancelled(r.res) {
			rid := strings.TrimSpace(r.res.ReservationID)
			active[rid] = max(active[rid], r.res.Label)
		}
	}
	out := map[string]Issue{}
	for _, r := range all {
		rid := strings.TrimSpace(r.res.ReservationID)
		if past(r) || !transform.Cancelled(r.res) || r.res.Label <= 0 || active[rid] <= r.res.Label {
			continue
		}
		out[r.file] = Issue{Entity: store.EntityReservation, File: r.file, SrcID: rid, Field: cancelStatusField, Severity: transform.SeverityWarning,
			Problem: reinstatedProblem(r.res.Label, active[rid])}
	}
	return out
}

// ReinstatedCancels is reinstatedCancels for validate (Step 2 Check, phase 59f): the warnings of
// the cancelled messages the post leaves out because the reservation is active again in a newer
// message, one per file, in file order.
func ReinstatedCancels(in []ReservationFile, opt transform.ReservationOptions) []Issue {
	srcs := make([]reservationSource, len(in))
	for i, f := range in {
		srcs[i] = reservationSource{file: f.Path, res: f.Reservation}
	}
	m := reinstatedCancels(srcs, opt)
	out := make([]Issue, 0, len(m))
	for _, f := range in {
		if i, ok := m[f.Path]; ok {
			out = append(out, i)
		}
	}
	return out
}

// reinstatedProblem is the warning on a cancelled message older than an active message of the
// same reservation (phase 59f): V5 cancelled it, then reinstated it.
func reinstatedProblem(cancelLabel, activeLabel int64) string {
	return "cancelled in V5 (OXI label " + strconv.FormatInt(cancelLabel, 10) + ") and active again (OXI label " +
		strconv.FormatInt(activeLabel, 10) + "): not cancelled (Ignore)"
}

// recordFiles adds every file of the run to the store's RawFile table (name, size, time and
// SHA-256; never the content). A file is recorded once, under its own kind (a reservation file
// that also holds embedded profiles is a Reservation file).
// It returns the names recorded, for the file-status update at the end of the run.
func recordFiles(ctx context.Context, opt PostOptions, profiles []profileSource, reservations []reservationSource, blocks []blockSource, stays []staySource, rates []rateSource, pkgs []packageSource, hashes *fileHashes) []string {
	kinds := map[string]string{}
	var order []string
	add := func(file, kind string) {
		if _, ok := kinds[file]; !ok {
			order = append(order, file)
		}
		if kinds[file] == "" || kind != "Profile" {
			kinds[file] = kind
		}
	}
	for _, p := range profiles {
		add(p.file, "Profile")
		for _, f := range p.superseded {
			add(f, "Profile")
		}
	}
	for _, r := range reservations {
		add(r.file, "Reservation")
		for _, f := range r.superseded {
			add(f, "Reservation")
		}
	}
	for _, b := range blocks {
		add(b.file, "Allotment")
		for _, f := range b.superseded {
			add(f, "Allotment")
		}
	}
	for _, s := range stays {
		add(s.file, "Stay")
	}
	for _, r := range rates {
		add(r.file, "Rate")
		for _, f := range r.superseded {
			add(f, "Rate")
		}
	}
	for _, p := range pkgs {
		add(p.file, "Package")
		for _, f := range p.superseded {
			add(f, "Package")
		}
	}
	versions := map[string]string{"Profile": "profile.fidelio.5.0", "Reservation": "reservation.fidelio.5.0", "Allotment": "allotment.fidelio.6.0", "Stay": "stay.fidelio.3.0", "Rate": "rate.fidelio.6.0", "Package": "packages.fidelio.3.0"}
	infos := make([]store.FileInfo, 0, len(order))
	for _, f := range order {
		info := store.FileInfo{Filename: f, Hash: hashes.of(f), Type: kinds[f], Version: versions[kinds[f]]}
		if st, err := os.Stat(f); err == nil {
			info.Size, info.LastWriteTime = st.Size(), st.ModTime()
		}
		infos = append(infos, info)
	}
	// One transaction for the folder (phase 32g): one commit instead of one per file.
	if err := opt.Store.RecordFiles(ctx, infos); err != nil {
		opt.Log("warning: %d files not recorded in RawFile: %v", len(infos), err)
	}
	return order
}

// notSent counts a record of kind kept back by the limit or a stop.
func (r *PostResult) notSent(kind string, o outcome) {
	if o != outNotSent {
		return
	}
	if r.NotSent == nil {
		r.NotSent = map[string]int{}
	}
	r.NotSent[kind]++
}

func (c *PostCounts) add(o outcome, embedded bool) {
	switch o {
	case outCreated:
		c.Created++
	case outMatched:
		c.Matched++
	case outChanged: // set aside into UPDATE
		c.Skipped++
	case outUpdated:
		c.Updated++
	case outSkipped:
		c.Skipped++
	case outFailed, outUpdateFailed:
		c.Failed++
		if o == outUpdateFailed {
			c.UpdateFailed++
		}
	case outInvalid:
		c.Invalid++
	case outUnfinished:
		c.Unfinished++
	}
	if embedded && (o == outCreated || o == outMatched) {
		c.FromReservations++
	}
}

func (c *ARCounts) add(o outcome) {
	switch o {
	case outCreated:
		c.Created++
	case outUpdated:
		c.Updated++
	case outMatched, outSkipped:
		c.Existing++
	case outFailed, outInvalid:
		c.Failed++
	case outUnfinished:
		c.Unfinished++
	case outWaiting:
		c.Waiting++
	}
}

// poster carries one job's context for issue reporting.
type poster struct {
	opt PostOptions
	src profileSource
	out jobResult
	// clean: the profile was created clean in this run (phase 32o), see readFirst.
	clean bool
	// prune: the steps delete what the export no longer has (phase 59d, mayPrune).
	prune bool
}

// readFirst tells an extra step whether to read the record before its write. A record created
// clean in this run (its one create answered 2xx; not matched, recovered or verified after an
// unknown outcome) holds none of the steps' data, which is never in the create body, so the
// first try of each step skips that read (phase 32o). A step begun before (Attempt > 0) may
// have sent its write, so it reads first. The read-back after the write always stays (UAT
// answered 2xx to keywords, folio routing, commission and profile routing it did not store).
func readFirst(clean bool, j store.Job) bool { return !clean || j.Attempt > 0 }

// skippedRead notes in post.log why a step made no read before its write.
func skippedRead(opt PostOptions, entity, id, step string) {
	opt.Log("%s %s: %s: read before skipped (created clean in this run)", entity, id, step)
}

func (p *poster) issue(severity, field, code, problem string) {
	p.out.problems = append(p.out.problems, Issue{
		Code: code, Entity: store.EntityProfile, Field: field, File: p.src.file,
		Problem: problem, Severity: severity, SrcID: p.src.v5,
	})
}

// EmbeddedNotCreated is the warning of a profile inside a reservation or block file that is
// not created because the setting createProfileFromReservationXML is off (phase 40b).
const EmbeddedNotCreated = "profile inside the file not created (setting createProfileFromReservationXML is off): reservations and blocks use profiles posted from profile files"

func postProfile(ctx context.Context, src profileSource, hash string, locks *keyedLocks, opt PostOptions) jobResult {
	ctx = store.WithJob(ctx, store.EntityProfile, src.v5, store.StepCreate)
	p := &poster{opt: opt, src: src, out: jobResult{ar: outNone, keywords: outNone, negotiated: outNone, preferences: outNone, commission: outNone, profileRouting: outNone}}
	if src.embedded && !opt.CreateEmbedded {
		// Setting createProfileFromReservationXML off (phase 40b; with a limit since phase 20d):
		// a reservation or block uses only profiles posted from profile files; its own copy of
		// the profile sends nothing.
		if j, ok, err := opt.Store.Get(ctx, store.EntityProfile, src.v5, store.StepCreate); err == nil && ok && j.Status == store.Done {
			p.out.profile = outSkipped
		} else {
			p.out.profile = outNotSent
			p.out.limitSkipped = true
			p.issue(transform.SeverityWarning, "", "", EmbeddedNotCreated)
		}
		return p.out
	}
	body, ps := transform.Profile(src.profile, opt.Profile)
	for _, pr := range ps {
		p.issue(pr.Severity, pr.Field, pr.Code, pr.Problem)
	}

	details := profileDetails(body)
	if details == nil || transform.HasErrors(ps) {
		// Nothing is sent and no job is made; a profile done earlier stays done. Its file is
		// skipped only while it is unchanged: a changed export whose new version is invalid is
		// not in OPERA Cloud (phase 21a). A copy inside a reservation file is never updated
		// (decisions.md 2026-10-10), so it stays skipped.
		if j, ok, err := opt.Store.Get(ctx, store.EntityProfile, src.v5, store.StepCreate); err == nil && ok && j.Status == store.Done && (src.embedded || j.FileHash == hash) {
			p.out.profile = outSkipped
		} else {
			p.out.profile = outInvalid
		}
		return p.out
	}
	j, err := opt.Store.Enqueue(ctx, store.EntityProfile, src.v5, store.StepCreate, src.file, hash)
	if err != nil {
		p.issue(transform.SeverityError, "", "", err.Error())
		p.out.profile = outFailed
		return p.out
	}
	switch j.Status {
	case store.Done:
		raw, err := json.Marshal(body)
		if err != nil {
			p.issue(transform.SeverityError, "", "", err.Error())
			p.out.profile = outFailed
			return p.out
		}
		c := change{
			entity: store.EntityProfile, srcID: src.v5, file: src.file, fileHash: hash, label: "profile",
			created: j, raw: raw, version: profileVersion(body), embedded: src.embedded, update: profileUpdater(opt, p.issue, false), issue: p.issue,
			oxiLabel: src.profile.Label,
		}
		if !src.embedded {
			if err := p.profileChange(ctx, &c); err != nil {
				p.issue(transform.SeverityError, "", "", err.Error())
				p.out.profile = outFailed
				return p.out
			}
		}
		p.out.profile = updateChanged(ctx, opt, c)
		if p.resyncs(p.out.profile) {
			p.resyncSteps(ctx, hash) // phase 59d: its own steps follow the export
		}
	default:
		// Two V5 profiles with one identity must not search and create at the same time, or
		// the second could take the profile the first has just created: it is known as the
		// first's only once the first's cloud ID is in the job store, before the unlock. The
		// second then creates its own (one V5 ID, one cloud profile; phase 61b, R-01).
		unlock := locks.lock(matchKey(details))
		var id string
		p.out.profile, id = p.createProfile(ctx, j, body, details)
		unlock()
		if id != "" {
			j.DstID, j.Status = id, store.Done
		}
		if p.out.profile == outMatched && opt.StampType != "" && !src.embedded {
			// Matched by its stamp or the identity match: a profile this store did not create
			// gets its add-only update at once (phase 48), within the create's slot. A copy
			// inside a reservation or block file is only matched (decisions.md 2026-10-10).
			if o := p.matchUpdate(ctx, j, body, hash); o == outUpdateFailed || o == outUnfinished || o == outFailed {
				p.out.profile = o
			}
		}
	}
	opt.Log("profile %s: %s %s", src.v5, outcomeName(p.out.profile), j.DstID)

	if p.out.profile == outChanged {
		return p.out // the file goes to UPDATE: its other steps wait for that batch
	}
	p.prune = mayPrune(ctx, opt, src)
	if opt.ARAccounts && j.Status == store.Done {
		if no := transform.ARNumber(src.profile); no != "" {
			p.out.ar = p.arAccount(ctx, no, j.DstID, details, hash)
			opt.Log("profile %s: AR account %s %s", src.v5, no, outcomeName(p.out.ar))
		} else if p.open(ctx, store.StepARAccount) {
			p.out.ar = p.noARNumber(ctx)
		}
	}
	// A step runs when the export has values for it, or when its job is open (phase 59d: a
	// changed export without any value left deletes what OPERA Cloud still holds).
	if j.Status == store.Done && (len(body.Keywords) > 0 || p.open(ctx, store.StepKeywords)) {
		p.out.keywords = p.keywords(ctx, j.DstID, body.Keywords, hash)
		opt.Log("profile %s: keywords %s", src.v5, outcomeName(p.out.keywords))
	}
	if j.Status == store.Done && (len(body.Preferences) > 0 || p.open(ctx, store.StepPreferences)) {
		p.out.preferences = p.preferences(ctx, j.DstID, body.Preferences, hash)
		opt.Log("profile %s: preferences %s", src.v5, outcomeName(p.out.preferences))
	}
	if j.Status == store.Done && (body.CommissionAccount != nil || p.open(ctx, store.StepCommissionAccount)) {
		p.out.commission = p.commissionAccount(ctx, j.DstID, body.CommissionAccount, hash)
		opt.Log("profile %s: commission account %s", src.v5, outcomeName(p.out.commission))
	}
	if j.Status == store.Done && (len(body.Routing) > 0 || p.open(ctx, store.StepProfileRouting)) {
		p.out.profileRouting = p.profileRouting(ctx, j.DstID, body.Routing, hash)
		opt.Log("profile %s: routing %s %s", src.v5, strings.Join(body.Routing, ","), outcomeName(p.out.profileRouting))
	}
	return p.out
}

// profileChange sets the parts of a done profile's change that depend on who created it (not
// embedded): add-only when this store did not create the profile (phase 48), kept as the mark
// matched before any update, since an update leaves a StepUpdate job behind that would make it
// look created here (phase 47: also without the stamp, so a profile matched before phase 48
// stays add-only once a hotel sets v5IdKeywordType). The shared-profile guard is set for every
// profile and holds a re-send only (phase 47). With the stamp (phase 48): updated also with
// updateChangedRecords off, and an unfinished update sent again.
func (p *poster) profileChange(ctx context.Context, c *change) error {
	here, err := createdHere(ctx, p.opt.Store, c.created)
	if err != nil {
		return err
	}
	if !here && c.created.Mark != store.MarkMatched {
		if err := p.opt.Store.SetMark(ctx, store.EntityProfile, c.srcID, store.StepCreate, store.MarkMatched); err != nil {
			return err
		}
	}
	c.update = profileUpdater(p.opt, p.issue, !here)
	c.guard = sharedProfileGuard(p.opt, c.srcID)
	c.stamped = p.opt.StampType != ""
	return nil
}

// matchUpdate is the add-only update of a profile just matched (phase 48): the update with
// read-back, not guarded (phase 47: only a re-send is, and add-only never overwrites); its
// version is recorded, so an unchanged re-run sends nothing.
func (p *poster) matchUpdate(ctx context.Context, j store.Job, body *transform.ProfileBody, hash string) outcome {
	raw, err := json.Marshal(body)
	if err != nil {
		p.issue(transform.SeverityError, "", "", err.Error())
		return outFailed
	}
	o := sendUpdate(ctx, p.opt, change{
		entity: store.EntityProfile, srcID: p.src.v5, file: p.src.file, fileHash: hash, label: "profile",
		created: j, raw: raw, version: profileVersion(body), issue: p.issue,
		update: profileUpdater(p.opt, p.issue, true), stamped: true, oxiLabel: p.src.profile.Label,
	}, false) // not guarded: only a re-send is (phase 47)
	p.opt.Log("profile %s: add-only update of matched %s %s", p.src.v5, j.DstID, outcomeName(o))
	return o
}

func profileDetails(b *transform.ProfileBody) *transform.ProfileDetails {
	switch {
	case b == nil:
		return nil
	case b.CompanyDetails != nil:
		return b.CompanyDetails
	default:
		return b.ProfileDetails
	}
}

// createProfile runs search-then-create until the outcome is known or the verify budget is
// spent. It returns the outcome and, when done, the cloud ID.
func (p *poster) createProfile(ctx context.Context, j store.Job, body *transform.ProfileBody, d *transform.ProfileDetails) (outcome, string) {
	if !p.opt.take(ctx, p.src.file) {
		return outNotSent, "" // post --limit used up, or stopped: the next run sends it
	}
	st := p.opt.Store
	raw, err := json.Marshal(body)
	if err != nil {
		p.issue(transform.SeverityError, "", "", err.Error())
		return outFailed, ""
	}
	id := identityOf(d, p.opt.MatchFields)
	// unsure: a create of this run got no answer (timeout, 5xx). OPERA may store it late, so
	// the remaining tries only search; a second create could leave an orphan (phase 32k, H1).
	unsure := false
	for try := 0; ; try++ {
		if j, err = st.Begin(ctx, j); err != nil {
			p.issue(transform.SeverityError, "", "", err.Error())
			return outFailed, ""
		}
		var matches, others []candidate
		var taken []string // identity matches that belong to another V5 profile (phases 48, 61b)
		stamped, err := p.findStamped(ctx, d.ProfileType)
		if err == nil && len(stamped) > 0 {
			if len(stamped) > 1 {
				p.issue(transform.SeverityWarning, "", stamped[0].id, fmt.Sprintf("%d cloud profiles carry the V5 ID stamp %s=%s; the lowest ID is used, the others: %s", len(stamped), p.opt.StampType, p.src.v5, idList(stamped[1:])))
			}
			matches = stamped[:1]
		} else if err == nil {
			matches, others, err = p.findMatches(ctx, id)
			if err == nil {
				// Stamp first, then the strict identity match among the profiles that belong to no
				// other V5 profile (user, 2026-11-29; without the stamp too, user 2026-12-22).
				matches, taken, err = p.unclaimed(ctx, matches)
			}
		}
		if err == nil && len(matches) > 1 {
			matches, err = p.pickMatch(ctx, id, matches)
		}
		if err != nil {
			// Nothing was sent in this attempt; the job stays inflight and is verified next run.
			return p.unknown(ctx, j, "duplicate search: "+err.Error()), ""
		}
		if len(matches) > 0 {
			chosen := matches[0].id
			// Our own create whose answer was lost: its version is the body sent.
			ours := try > 0 && len(matches) == 1
			// A match is marked as such (phase 48): this store did not create it, so it gets
			// add-only updates.
			done := func() (store.Job, error) { return st.DoneMatch(ctx, j, chosen) }
			if ours {
				done = func() (store.Job, error) {
					return st.DoneSeed(ctx, j, chosen, profileSeed(p.src.file, body, p.src.profile.Label))
				}
			}
			if _, err := done(); err != nil {
				p.issue(transform.SeverityError, "", "", err.Error())
				return outFailed, ""
			}
			if ours {
				return outCreated, chosen
			}
			if len(matches) > 1 {
				// Equal in every identity field: one person entered more than once in OPERA
				// Cloud. Never blocked (decisions.md 2026-11-13); the hotel gets the list to merge.
				p.issue(transform.SeverityWarning, "", chosen, fmt.Sprintf("matched 1 of %d cloud profiles equal in every identity field; the others: %s", len(matches), idList(matches[1:])))
			}
			return outMatched, chosen
		}
		if !unsure {
			// Issued with the one create of the run (M1: before 32k only at try 0).
			if len(others) > 0 {
				p.issue(transform.SeverityWarning, "", "", fmt.Sprintf("created beside %d cloud profile(s) found by the same search that differ in an identity field: %s", len(others), idList(others)))
			}
			if len(taken) > 0 {
				p.issue(transform.SeverityWarning, "", "", fmt.Sprintf("created beside %d cloud profile(s) with the same details that belong to another V5 profile: %s", len(taken), strings.Join(taken, ", ")))
			}
			cloudID, err := p.opt.Cloud.CreateProfile(ctx, body.Operation(), raw)
			switch {
			case err == nil:
				// The cloud ID and the version in one transaction (phase 32c).
				if _, err := st.DoneSeed(ctx, j, cloudID, profileSeed(p.src.file, body, p.src.profile.Label)); err != nil {
					p.issue(transform.SeverityError, "", "", err.Error())
					return outFailed, ""
				}
				// The one create of the run (32k: after an unknown outcome only searches follow).
				p.clean, p.out.clean = true, true
				return outCreated, cloudID
			case ohip.Definite(err):
				return p.fail(ctx, j, err.Error()), ""
			}
			// Timeout, 5xx or unreadable answer: the profile may exist. Verify after a pause.
			if j, err = st.Unknown(ctx, j, store.Scrub(err.Error())); err != nil {
				p.issue(transform.SeverityError, "", "", err.Error())
				return outFailed, ""
			}
			unsure = true
		}
		if try >= len(p.opt.VerifyDelays) || !sleep(ctx, p.opt.VerifyDelays[try]) {
			p.issue(transform.SeverityError, "", "", "create outcome unknown ("+j.LastError+"); verified on the next run")
			return outUnfinished, ""
		}
	}
}

// candidate is one cloud profile of the duplicate search with the details read for it.
type candidate struct {
	id  string
	raw json.RawMessage
}

// findMatches searches with the identity and returns the candidates that match exactly, and
// the other hits of the search (same name, another identity value).
func (p *poster) findMatches(ctx context.Context, id identity) (matches, others []candidate, err error) {
	ids, err := p.opt.Cloud.SearchProfileIDs(ctx, id.query())
	if err != nil {
		return nil, nil, err
	}
	for _, cid := range ids {
		raw, err := p.opt.Cloud.GetProfileDetails(ctx, cid)
		if err != nil {
			return nil, nil, err
		}
		same, err := sameProfile(id, raw)
		if err != nil {
			return nil, nil, fmt.Errorf("profile %s: %w", cid, err)
		}
		if same {
			matches = append(matches, candidate{cid, raw})
		} else {
			others = append(others, candidate{cid, raw})
		}
	}
	return matches, others, nil
}

// unclaimed keeps the identity matches that belong to no other V5 profile; the others go to
// taken, named with their V5 profile. A match is taken when another V5 profile's create in this
// job store holds its cloud ID (phase 61b: its stamp comes in a later step, which can fail, so
// the stamp alone does not tell), or, with the stamp on, when it carries another V5 ID's stamp
// (phase 48: also covers another job store). One that carries this V5 ID's stamp (the stamp
// search missed it) stays a match.
func (p *poster) unclaimed(ctx context.Context, matches []candidate) (keep []candidate, taken []string, err error) {
	for _, m := range matches {
		v5, err := sharedInStore(ctx, p.opt.Store, p.src.v5, m.id)
		if err != nil {
			return nil, nil, fmt.Errorf("job store: V5 profiles of cloud profile %s: %w", m.id, err)
		}
		if len(v5) > 0 {
			taken = append(taken, m.id+" (V5 profile "+strings.Join(v5, ", ")+" in the job store)")
			continue
		}
		if p.opt.StampType == "" {
			keep = append(keep, m)
			continue
		}
		ks, err := p.opt.Cloud.ProfileKeywords(ctx, m.id)
		if err != nil {
			return nil, nil, fmt.Errorf("keywords of profile %s: %w", m.id, err)
		}
		own := slices.ContainsFunc(ks, func(k ohip.KeywordKey) bool {
			return strings.EqualFold(k.Type, p.opt.StampType) && strings.TrimSpace(k.Keyword) == p.src.v5
		})
		if v, ok := hasStampType(ks, p.opt.StampType); ok && !own {
			taken = append(taken, m.id+" ("+p.opt.StampType+"="+v+")")
			continue
		}
		keep = append(keep, m)
	}
	return keep, taken, nil
}

// findStamped returns the cloud profiles that carry this profile's V5 ID stamp (phase 22b),
// lowest ID first: searched by the keyword value, then each hit's keywords read, since the
// search does not filter on the keyword type. Nothing when the stamp is off.
func (p *poster) findStamped(ctx context.Context, profileType string) ([]candidate, error) {
	if p.opt.StampType == "" || p.src.v5 == "" {
		return nil, nil
	}
	ids, err := p.opt.Cloud.SearchProfileIDs(ctx, ohip.ProfileQuery{ProfileType: profileType, Keyword: p.src.v5})
	if err != nil {
		return nil, err
	}
	want := ohip.KeywordKey{Type: p.opt.StampType, Keyword: p.src.v5}
	var out []candidate
	for _, cid := range ids {
		have, err := p.opt.Cloud.ProfileKeywords(ctx, cid)
		if err != nil {
			return nil, fmt.Errorf("keywords of profile %s: %w", cid, err)
		}
		if slices.ContainsFunc(have, func(k ohip.KeywordKey) bool {
			return strings.EqualFold(k.Type, want.Type) && strings.TrimSpace(k.Keyword) == want.Keyword
		}) {
			out = append(out, candidate{id: cid})
		}
	}
	slices.SortFunc(out, func(a, b candidate) int { return compareProfileIDs(a.id, b.id) })
	return out, nil
}

// pickMatch orders cloud profiles that all match, the one to use first (decisions.md
// 2026-11-13): closest to V5 on title, language and nationality (rank); then the most stay
// history at this hotel; then the lowest profile ID, so every run picks the same one. The
// stay history is read only for the profiles still tied after rank.
func (p *poster) pickMatch(ctx context.Context, id identity, matches []candidate) ([]candidate, error) {
	ranks, best := map[string]int{}, -1
	for _, m := range matches {
		ranks[m.id] = rank(id, m.raw)
		best = max(best, ranks[m.id])
	}
	stays, tied := map[string]int{}, 0
	for _, m := range matches {
		if ranks[m.id] == best {
			tied++
		}
	}
	if tied > 1 {
		for _, m := range matches {
			if ranks[m.id] != best {
				continue
			}
			n, err := p.opt.Cloud.ProfileStayCount(ctx, m.id)
			if err != nil {
				return nil, fmt.Errorf("stay history of profile %s: %w", m.id, err)
			}
			stays[m.id] = n
		}
	}
	out := slices.Clone(matches)
	slices.SortStableFunc(out, func(a, b candidate) int {
		if c := cmp.Compare(ranks[b.id], ranks[a.id]); c != 0 {
			return c
		}
		if c := cmp.Compare(stays[b.id], stays[a.id]); c != 0 {
			return c
		}
		return compareProfileIDs(a.id, b.id)
	})
	return out, nil
}

// compareProfileIDs orders OPERA Cloud profile IDs as numbers (the lower one is the older
// profile); IDs that are not numbers are ordered as text.
func compareProfileIDs(a, b string) int {
	x, errA := strconv.ParseInt(a, 10, 64)
	y, errB := strconv.ParseInt(b, 10, 64)
	if errA == nil && errB == nil {
		return cmp.Compare(x, y)
	}
	return cmp.Compare(a, b)
}

// idList names up to ten cloud profile IDs for a message.
func idList(cs []candidate) string {
	var ids []string
	for i, c := range cs {
		if i == 10 {
			ids = append(ids, fmt.Sprintf("and %d more", len(cs)-10))
			break
		}
		ids = append(ids, c.id)
	}
	return strings.Join(ids, ", ")
}

// arAccount makes sure the profile's AR account exists: found on this profile = existing;
// found on another profile = failed; else created from the profile's data.
func (p *poster) arAccount(ctx context.Context, accountNo, profileID string, d *transform.ProfileDetails, hash string) outcome {
	ctx = store.WithJob(ctx, store.EntityProfile, p.src.v5, store.StepARAccount)
	st := p.opt.Store
	field := "mfARNumber"
	j, err := st.Enqueue(ctx, store.EntityProfile, p.src.v5, store.StepARAccount, p.src.file, hash)
	if err != nil {
		p.issue(transform.SeverityError, field, accountNo, err.Error())
		return outFailed
	}
	switch j.Status {
	case store.Done:
		return outSkipped
	}
	if cloudNo, _, ok, err := st.ResolvedAR(ctx, accountNo); err != nil {
		p.issue(transform.SeverityError, field, accountNo, err.Error())
		return outFailed
	} else if ok {
		return p.resolvedAR(ctx, j, accountNo, cloudNo, profileID)
	}
	addrID, err := p.cloudAddressID(ctx, profileID)
	if err != nil {
		p.issue(transform.SeverityError, field, accountNo, "AR account: read profile "+profileID+": "+store.Scrub(err.Error())+"; tried again next run")
		return outUnfinished
	}
	if addrID == "" && p.opt.AddARAddress {
		var o outcome
		if addrID, o = p.addARAddress(ctx, accountNo, profileID, d); addrID == "" {
			return o
		}
	}
	if addrID == "" {
		// OPERA refuses an account without one (FOF00291); nothing is sent.
		p.issue(transform.SeverityError, field, accountNo, "cloud profile "+profileID+" has no "+p.opt.Profile.ARAddressType+" address; AR account not created")
		return outFailed
	}
	body, ps := transform.ARAccountFromProfile(accountNo, d, transform.ARAccountOptions{
		HotelID: p.opt.Profile.HotelID, Type: p.opt.ARType, ProfileID: profileID, AddressID: addrID,
	})
	for _, pr := range ps {
		p.issue(pr.Severity, pr.Field, pr.Code, pr.Problem)
	}
	if body == nil {
		return outInvalid
	}
	raw, err := json.Marshal(body)
	if err != nil {
		p.issue(transform.SeverityError, field, accountNo, err.Error())
		return outFailed
	}
	// unsure: a create of this run got no answer (timeout, 5xx). OPERA may store it late, so
	// the remaining tries only search; a second create could leave an orphan (phase 32k, H1).
	unsure := false
	for try := 0; ; try++ {
		if j, err = st.Begin(ctx, j); err != nil {
			p.issue(transform.SeverityError, field, accountNo, err.Error())
			return outFailed
		}
		found, err := p.opt.Cloud.FindARAccounts(ctx, accountNo)
		if err != nil {
			return p.unknownAR(ctx, j, accountNo, "AR account search: "+err.Error())
		}
		for _, a := range found {
			if a.ProfileID != profileID {
				owner := "another cloud profile"
				if a.ProfileID != "" {
					owner = "cloud profile " + a.ProfileID
				}
				return p.failAR(ctx, j, accountNo, "AR account number already belongs to "+owner)
			}
		}
		if len(found) > 0 {
			if _, err := st.Done(ctx, j, found[0].ID); err != nil {
				p.issue(transform.SeverityError, field, accountNo, err.Error())
				return outFailed
			}
			if try > 0 {
				return outCreated
			}
			return outMatched
		}
		if try == 0 && !unsure {
			// Phase 59d (decision Q4): the account this job made before holds another number.
			if o, stop := p.dropOldAR(ctx, j, accountNo); stop {
				return o
			}
		}
		if !unsure {
			accID, err := p.opt.Cloud.CreateARAccount(ctx, raw)
			switch {
			case err == nil:
				if _, err := st.Done(ctx, j, accID); err != nil {
					p.issue(transform.SeverityError, field, accountNo, err.Error())
					return outFailed
				}
				return outCreated
			case ohip.Definite(err):
				return p.failAR(ctx, j, accountNo, err.Error())
			}
			if j, err = st.Unknown(ctx, j, store.Scrub(err.Error())); err != nil {
				p.issue(transform.SeverityError, field, accountNo, err.Error())
				return outFailed
			}
			unsure = true
		}
		if try >= len(p.opt.VerifyDelays) || !sleep(ctx, p.opt.VerifyDelays[try]) {
			p.issue(transform.SeverityError, field, accountNo, "AR account create outcome unknown ("+j.LastError+"); verified on the next run")
			return outUnfinished
		}
	}
}

// dropOldAR (phase 59d, decision Q4, decisions.md 2026-12-07 (5)): the AR job made an account
// before (its cloud ID is still the job's DstID) and the export's AR number is not found in
// OPERA Cloud, so V5 changed the number: the old account is deleted (deleteAccount, verified on
// UAT HRSSG 2026-12-07), then the new one is created. A refused delete (an open balance: FOF00316)
// keeps the old account and still creates the new one, with a warning naming it. Never on a
// profile the store matched, nor for an account resolved by hand (23c). stop: return o now.
func (p *poster) dropOldAR(ctx context.Context, j store.Job, accountNo string) (o outcome, stop bool) {
	const field = "mfARNumber"
	old := j.DstID
	if !p.prune || old == "" {
		return outNone, false
	}
	if known, err := p.opt.Store.ARAccountResolved(ctx, old); err != nil {
		p.issue(transform.SeverityError, field, accountNo, err.Error())
		return outFailed, true
	} else if known {
		p.issue(transform.SeverityWarning, field, accountNo, "AR number changed in V5 to "+accountNo+": the old AR account "+old+" was resolved by hand and is kept")
		return outNone, false
	}
	switch err := p.opt.Cloud.DeleteARAccount(ctx, old); {
	case err == nil:
		p.issue(transform.SeverityWarning, field, accountNo, "AR number changed in V5 to "+accountNo+": the old AR account "+old+" is deleted, the new one created")
	case ohip.Definite(err) && !isLocked(err):
		p.issue(transform.SeverityWarning, field, accountNo, "AR number changed in V5 to "+accountNo+": the old AR account "+old+" could not be deleted ("+store.Scrub(err.Error())+"); it stays in OPERA Cloud, the new account is created")
	default:
		return p.unknownAR(ctx, j, accountNo, "AR number changed in V5: delete of the old AR account "+old+": "+err.Error()), true
	}
	return outNone, false
}

// resolvedAR: the profile's AR account was made by hand in OPERA Cloud and told to the job store
// (`resolve apply`, phase 23c), maybe under another number than V5. That account is the one: it
// is read by its cloud number and must belong to this profile; nothing is created.
func (p *poster) resolvedAR(ctx context.Context, j store.Job, accountNo, cloudNo, profileID string) outcome {
	st := p.opt.Store
	var err error
	if j, err = st.Begin(ctx, j); err != nil {
		p.issue(transform.SeverityError, "mfARNumber", accountNo, err.Error())
		return outFailed
	}
	found, err := p.opt.Cloud.FindARAccounts(ctx, cloudNo)
	if err != nil {
		return p.unknownAR(ctx, j, accountNo, "AR account search: "+err.Error())
	}
	switch {
	case len(found) != 1:
		return p.failAR(ctx, j, accountNo, fmt.Sprintf("AR account resolved by hand as OPERA Cloud number %s: %d accounts found with it", cloudNo, len(found)))
	case found[0].ProfileID != profileID:
		return p.failAR(ctx, j, accountNo, "AR account resolved by hand as OPERA Cloud number "+cloudNo+" belongs to cloud profile "+found[0].ProfileID+", not "+profileID)
	}
	if _, err := st.Done(ctx, j, found[0].ID); err != nil {
		p.issue(transform.SeverityError, "mfARNumber", accountNo, err.Error())
		return outFailed
	}
	return outMatched
}

// addARAddress (setting addMissingARAddress, phase 53) adds the AR address to a cloud profile
// that has none (a profile the tool matched rather than created, or one made before the AR
// address was sent): the copy of the V5 primary address with the AR type that the transform
// put in the create body, sent with one additive putProfile (Update missing data's "Add AR
// Address" body), then read back for its cloud ID. A V5 profile without an address gets a
// one-line placeholder (setting missingARAddressText, phase 53b); with none set it fails. A
// put without an answer is not repeated (a second try would add the address
// twice); the read decides, and a later run reads before it adds again.
func (p *poster) addARAddress(ctx context.Context, accountNo, profileID string, d *transform.ProfileDetails) (string, outcome) {
	const field = "mfARNumber"
	arType := p.opt.Profile.ARAddressType
	var ar *transform.Address
	if d != nil && d.Addresses != nil {
		for i := range d.Addresses.AddressInfo {
			if a := &d.Addresses.AddressInfo[i].Address; a.Type == arType {
				ar = a
				break
			}
		}
	}
	placeholder := p.opt.ARPlaceholderText
	if ar == nil && placeholder == "" {
		p.issue(transform.SeverityError, field, accountNo, "cloud profile "+profileID+" has no "+arType+" address and the V5 profile has no address to add as one; AR account not created")
		return "", outFailed
	}
	var add transform.AddressAdd
	if ar != nil {
		add = transform.AddressAdd{
			AddressLine: ar.AddressLine, CityName: ar.CityName, Language: ar.Language,
			PostalCode: ar.PostalCode, State: ar.State, Type: arType,
		}
		if ar.Country != nil && ar.Country.Code != "" {
			add.Country = &transform.CountryAdd{Value: ar.Country.Code}
		}
	} else {
		// Phase 53b: V5 has no address at all; a one-line placeholder lets the account be made,
		// and the warning tells the hotel to complete it.
		add = transform.AddressAdd{AddressLine: []string{placeholder}, Type: arType}
	}
	raw, err := json.Marshal(transform.NewAddressAddBody(profileID, p.opt.Profile.HotelID, add))
	if err != nil {
		p.issue(transform.SeverityError, field, accountNo, err.Error())
		return "", outFailed
	}
	putErr := p.opt.Cloud.UpdateProfile(ohip.NoRepeat(ctx), profileID, raw)
	if putErr != nil && ohip.Definite(putErr) {
		p.issue(transform.SeverityError, field, accountNo, "adding the "+arType+" address to cloud profile "+profileID+": "+store.Scrub(putErr.Error())+"; AR account not created")
		return "", outFailed
	}
	addrID, err := p.cloudAddressID(ctx, profileID)
	switch {
	case err != nil:
		p.issue(transform.SeverityError, field, accountNo, "AR account: read profile "+profileID+" after adding the "+arType+" address: "+store.Scrub(err.Error())+"; tried again next run")
		return "", outUnfinished
	case addrID == "" && putErr != nil:
		p.issue(transform.SeverityError, field, accountNo, "adding the "+arType+" address to cloud profile "+profileID+": no answer ("+store.Scrub(putErr.Error())+") and not there yet; tried again next run")
		return "", outUnfinished
	case addrID == "":
		p.issue(transform.SeverityError, field, accountNo, "cloud profile "+profileID+": the "+arType+" address was accepted but is not on the profile; AR account not created")
		return "", outFailed
	}
	if ar == nil {
		p.issue(transform.SeverityWarning, field, accountNo, "cloud profile "+profileID+" had no "+arType+" address and V5 has none: placeholder \""+placeholder+"\" added; complete it in OPERA Cloud (setting missingARAddressText)")
	} else {
		p.issue(transform.SeverityWarning, field, accountNo, "cloud profile "+profileID+" had no "+arType+" address: added from the V5 primary address (setting addMissingARAddress)")
	}
	p.opt.Log("profile %s: %s address added to cloud profile %s", p.src.v5, arType, profileID)
	return addrID, outCreated
}

// cloudAddressID reads the cloud ID of the profile's address of the AR address type
// (added to the create body by the transformer), which the AR account references.
// "" when the profile has none.
func (p *poster) cloudAddressID(ctx context.Context, profileID string) (string, error) {
	raw, err := p.opt.Cloud.GetProfileDetails(ctx, profileID)
	if err != nil {
		return "", err
	}
	return ohip.AddressIDOfType(raw, p.opt.Profile.ARAddressType)
}

func (p *poster) fail(ctx context.Context, j store.Job, cause string) outcome {
	cause = store.Scrub(cause)
	p.issue(transform.SeverityError, "", "", cause)
	if _, err := p.opt.Store.Fail(ctx, j, cause); err != nil {
		p.issue(transform.SeverityError, "", "", err.Error())
	}
	return outFailed
}

func (p *poster) unknown(ctx context.Context, j store.Job, cause string) outcome {
	cause = store.Scrub(cause)
	p.issue(transform.SeverityError, "", "", cause+"; verified on the next run")
	if _, err := p.opt.Store.Unknown(ctx, j, cause); err != nil {
		p.issue(transform.SeverityError, "", "", err.Error())
	}
	return outUnfinished
}

func (p *poster) failAR(ctx context.Context, j store.Job, accountNo, cause string) outcome {
	cause = store.Scrub(cause)
	p.issue(transform.SeverityError, "mfARNumber", accountNo, cause)
	if _, err := p.opt.Store.Fail(ctx, j, cause); err != nil {
		p.issue(transform.SeverityError, "mfARNumber", accountNo, err.Error())
	}
	return outFailed
}

func (p *poster) unknownAR(ctx context.Context, j store.Job, accountNo, cause string) outcome {
	cause = store.Scrub(cause)
	p.issue(transform.SeverityError, "mfARNumber", accountNo, cause+"; verified on the next run")
	if _, err := p.opt.Store.Unknown(ctx, j, cause); err != nil {
		p.issue(transform.SeverityError, "mfARNumber", accountNo, err.Error())
	}
	return outUnfinished
}

func outcomeName(o outcome) string {
	return [...]string{"created", "matched", "skipped", "failed", "invalid", "unfinished", "none", "waiting", "past", "updated", "changed", "notSent", "ignored", "updateFailed"}[o]
}

// sleep waits d or until ctx ends; false when ctx ended.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// keyedLocks is a set of mutexes by key, for the duration of one run.
type keyedLocks struct {
	mu sync.Mutex
	m  map[string]*sync.Mutex
}

func (k *keyedLocks) lock(key string) (unlock func()) {
	k.mu.Lock()
	if k.m == nil {
		k.m = map[string]*sync.Mutex{}
	}
	l := k.m[key]
	if l == nil {
		l = &sync.Mutex{}
		k.m[key] = l
	}
	k.mu.Unlock()
	l.Lock()
	return l.Unlock
}

// matchKey groups profiles that could match each other: same type and name.
func matchKey(d *transform.ProfileDetails) string {
	id := identityOf(d, []string{config.MatchProfileType, config.MatchName})
	return strings.ToLower(id.profileType + "|" + norm(id.name))
}

// fileHashes caches the SHA-256 of each source file; an embedded profile shares its
// reservation file's hash. Safe for the worker pool.
type fileHashes struct {
	mu sync.Mutex
	m  map[string]string
}

func (h *fileHashes) of(path string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.m == nil {
		h.m = map[string]string{}
	}
	if v, ok := h.m[path]; ok {
		return v
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "" // the file was parsed a moment ago; an empty hash only weakens change detection
	}
	sum := sha256.Sum256(data)
	h.m[path] = hex.EncodeToString(sum[:])
	return h.m[path]
}

// ownRecords lists each file's own records for settleInCloud: its profiles (not one embedded in
// a reservation or block file), its reservations (embedded sharers included: they are records of
// the file) and its blocks.
func ownRecords(profiles []profileSource, reservations []reservationSource, blocks []blockSource) map[string][]ownKey {
	own := map[string][]ownKey{}
	for _, p := range profiles {
		if !p.embedded {
			own[p.file] = append(own[p.file], ownKey{store.EntityProfile, p.v5})
		}
	}
	for _, r := range reservations {
		if rid := strings.TrimSpace(r.res.ReservationID); rid != "" {
			own[r.file] = append(own[r.file], ownKey{store.EntityReservation, rid})
		}
	}
	for _, b := range blocks {
		own[b.file] = append(own[b.file], ownKey{store.EntityBlock, b.code})
	}
	return own
}
