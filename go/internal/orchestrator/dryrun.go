package orchestrator

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	"oxi2ohip/internal/crashpoint"
	"oxi2ohip/internal/fsutil"
	"oxi2ohip/internal/jsonout"
	"oxi2ohip/internal/transform"
)

// RunFolderLayout is the run folder name: local time, second precision.
const RunFolderLayout = "20060102-150405"

// Summary is what `post --dry-run` prints and saves. Fields are in sorted key order.
type Summary struct {
	Blocks       *Counts            `json:"blocks,omitempty"`       // only when the run has block files
	BusinessDate string             `json:"businessDate,omitempty"` // the cloud date planned for (phase 62d); absent offline
	Cancels      int                `json:"cancels,omitempty"`      // reservations to cancel (cancellationSync on)
	Changed      int                `json:"changed,omitempty"`      // files set aside into UPDATE (Update changed records = No)
	Mode         string             `json:"mode"`
	Operations   Operations         `json:"operations"` // what the optional operations would touch, whatever their switches (phase 20x)
	Out          string             `json:"out"`
	Packages     *PackagePlanCounts `json:"packages,omitempty"` // only when the run has package files
	Problems     ProblemCounts      `json:"problems"`
	Profiles     Counts             `json:"profiles"`
	Rates        *RatePlanCounts    `json:"rates,omitempty"` // only when the run has rate files
	Requests     int                `json:"requests"`
	RequestFiles int                `json:"requestFiles,omitempty"` // only when sampled: the request files written (fewer than requests)
	Reservations Counts             `json:"reservations"`
	Restrictions *RestrictionCounts `json:"restrictions,omitempty"` // only when the run has restriction files
	Run          string             `json:"run"`
	Skipped      []SkippedItem      `json:"skipped"`         // records not sent, with the reason (phase 20t)
	Stays        *Counts            `json:"stays,omitempty"` // only when the run has stay files
	Waiting      []WaitingItem      `json:"waiting"`
}

type ProblemCounts struct {
	Errors   int `json:"errors"`
	Warnings int `json:"warnings"`
}

// requestFile is the content of one requests/<seq>-<entity>-<id>.json. Bodies carry
// placeholders only ({{profile:...}}, {{reservation:...}}, {{token:...}}), never a token or
// a card number.
type requestFile struct {
	Body      any    `json:"body"`
	Method    string `json:"method"`
	Operation string `json:"operation"`
	Path      string `json:"path"`
}

// WriteDryRun writes the plan to a new folder <runsDir>/<yyyyMMdd-HHmmss> (with -2, -3, ...
// when it exists): requests/, problems.json and summary.json.
func WriteDryRun(p *Plan, runsDir string, now time.Time) (Summary, error) {
	return WriteDryRunSample(p, runsDir, now, 0)
}

// WriteDryRunSample is WriteDryRun with at most sample request files (0 = every request; the
// app's Review step asks for 100). Nothing reads the request files back (the live post plans
// again), so a large folder needs only a few bodies to look at; the counts and problems stay
// those of the whole plan.
func WriteDryRunSample(p *Plan, runsDir string, now time.Time, sample int) (Summary, error) {
	dir, run, err := newRunFolder(runsDir, now)
	if err != nil {
		return Summary{}, err
	}
	reqDir := filepath.Join(dir, "requests")
	if err := os.MkdirAll(reqDir, 0o755); err != nil {
		return Summary{}, err
	}
	reqs := sampleRequests(p.Requests, sample)
	width := max(4, len(strconv.Itoa(len(p.Requests))))
	for _, r := range reqs {
		name := fmt.Sprintf("%0*d-%s-%s.json", width, r.Seq, r.Entity, safeName(r.SrcID))
		f := requestFile{Body: r.Body, Method: r.Method, Operation: r.Operation, Path: r.Path}
		// A plain write, not fsutil.WriteAtomic: its fsync per file made a 72,000-request dry run
		// spend ~10 minutes writing on Windows. A cut-off run has no summary.json (written last,
		// atomically) and is made again.
		b, err := jsonout.Marshal(f)
		if err != nil {
			return Summary{}, err
		}
		if err := os.WriteFile(filepath.Join(reqDir, name), b, 0o644); err != nil {
			return Summary{}, err
		}
	}
	problems := p.Problems
	if problems == nil {
		problems = []Issue{}
	}
	if err := writeJSONFile(filepath.Join(dir, "problems.json"), problems); err != nil {
		return Summary{}, err
	}
	s := Summary{
		Mode: "dry-run", Out: dir, Run: run, Requests: len(p.Requests), Changed: p.Changed, RequestFiles: sampledCount(len(reqs), len(p.Requests)),
		Profiles: p.Profiles, Reservations: p.Reservations, Waiting: p.Waiting, Blocks: p.Blocks, BusinessDate: p.BusinessDate,
		Cancels: cancelRequests(p.Requests), Stays: p.Stays, Rates: p.Rates, Restrictions: p.Restrictions, Packages: p.Packages,
		Operations: p.Operations,
	}
	if s.Waiting == nil {
		s.Waiting = []WaitingItem{}
	}
	s.Skipped = p.Skipped
	if s.Skipped == nil {
		s.Skipped = []SkippedItem{}
	}
	for _, i := range p.Problems {
		if i.Severity == transform.SeverityError {
			s.Problems.Errors++
		} else {
			s.Problems.Warnings++
		}
	}
	if err := writeJSONFile(filepath.Join(dir, "summary.json"), s); err != nil {
		return Summary{}, err
	}
	return s, nil
}

// sampleRequests keeps at most n requests (n <= 0 or enough room: all), taken in turn from
// each operation so every operation has examples, in plan order.
func sampleRequests(all []Request, n int) []Request {
	if n <= 0 || len(all) <= n {
		return all
	}
	var ops []string
	byOp := map[string][]int{}
	for i, r := range all {
		if _, ok := byOp[r.Operation]; !ok {
			ops = append(ops, r.Operation)
		}
		byOp[r.Operation] = append(byOp[r.Operation], i)
	}
	keep := make([]bool, len(all))
	for k, left := 0, n; left > 0; k++ {
		for _, op := range ops {
			if left > 0 && k < len(byOp[op]) {
				keep[byOp[op][k]] = true
				left--
			}
		}
	}
	out := make([]Request, 0, n)
	for i, r := range all {
		if keep[i] {
			out = append(out, r)
		}
	}
	return out
}

// sampledCount is the summary's requestFiles: 0 (left out) when every request was written.
func sampledCount(written, planned int) int {
	if written == planned {
		return 0
	}
	return written
}

// newRunFolder creates the run folder; os.Mkdir fails on an existing one, so two runs in
// the same second never share a folder.
func newRunFolder(runsDir string, now time.Time) (dir, run string, err error) {
	if err := os.MkdirAll(runsDir, 0o755); err != nil {
		return "", "", err
	}
	base := now.Format(RunFolderLayout)
	for n := 1; n < 1000; n++ {
		run = base
		if n > 1 {
			run = fmt.Sprintf("%s-%d", base, n)
		}
		dir = filepath.Join(runsDir, run)
		err = os.Mkdir(dir, 0o755)
		if err == nil {
			return dir, run, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", "", err
		}
	}
	return "", "", fmt.Errorf("no free run folder for %s in %s", base, runsDir)
}

var unsafeChars = regexp.MustCompile(`[^A-Za-z0-9_-]`)

func safeName(s string) string {
	if s == "" {
		return "noid"
	}
	return unsafeChars.ReplaceAllString(s, "_")
}

func writeJSONFile(path string, v any) error {
	b, err := jsonout.Marshal(v)
	if err != nil {
		return err
	}
	return fsutil.WriteAtomic(path, b, 0o644)
}

// PostSummary is what a live `post` prints and saves. Fields are in sorted key order.
type PostSummary struct {
	ARAccounts     ARCounts         `json:"arAccounts"`
	BlockLinks     *BlockLinkCounts `json:"blockLinks,omitempty"`         // only when the store has block links
	Cancels        *CancelCounts    `json:"cancels,omitempty"`            // only when cancellationSync is on
	Commissions    *ARCounts        `json:"commissionAccounts,omitempty"` // only when a commission account is sent (phase 17m)
	ProfileRouting *ARCounts        `json:"profileRouting,omitempty"`     // only when a profile has routing codes (phase 31a)
	Changed        int              `json:"changed,omitempty"`            // files set aside into UPDATE (Update changed records = No, phase 19)
	// FileKinds and FilesProcessed (phase 39c): the processed files per kind of their own record, by
	// folder group (phase 41b: fileFolders, so a summary from before 41b is told apart).
	FileKinds      map[string]*FileKindCounts `json:"fileFolders,omitempty"`
	FilesProcessed int                        `json:"filesProcessed,omitempty"`
	// Interrupted: the run was killed midway and summed up at the next start (phase 32d,
	// recover.go): its counts are in Recovered, the per-kind counts above stay 0.
	Interrupted   bool                       `json:"interrupted,omitempty"`
	Recovered     map[string]RecoveredCounts `json:"recovered,omitempty"`
	CheckIns      *CheckInCounts             `json:"checkIns,omitempty"`        // only when checkIn is on
	FixedCharges  *ARCounts                  `json:"fixedCharges,omitempty"`    // only when a reservation has fixed charges
	Keywords      *ARCounts                  `json:"keywords,omitempty"`        // only when a profile has keywords
	Limit         int                        `json:"limit,omitempty"`           // post --limit (phase 20d)
	Preferences   *ARCounts                  `json:"preferences,omitempty"`     // only when a profile has preferences
	Negotiated    *ARCounts                  `json:"negotiatedRates,omitempty"` // only when a profile has negotiated rates
	NotSent       map[string]int             `json:"notSent,omitempty"`         // records kept back by --limit or a stop, per kind
	Relationships *ARCounts                  `json:"relationships,omitempty"`   // only when a profile has relationships (phase 17t)
	Blocks        *BlockCounts               `json:"blocks,omitempty"`          // only when the run has block files
	Mode          string                     `json:"mode"`
	Out           string                     `json:"out"`
	Packages      *PackageCounts             `json:"packages,omitempty"` // only when the run has package files
	Problems      ProblemCounts              `json:"problems"`
	Profiles      PostCounts                 `json:"profiles"`
	Rates         *RateCounts                `json:"rates,omitempty"` // only when the run has rate files
	Reservations  ResCounts                  `json:"reservations"`
	Restrictions  *RestrictionPostCounts     `json:"restrictions,omitempty"` // only when the run has restriction files
	RoomRouting   *RoomRoutingCounts         `json:"roomRouting,omitempty"`  // only when a reservation routes to another
	Routing       ARCounts                   `json:"routing"`
	Run           string                     `json:"run"`
	Shares        *ShareCounts               `json:"shares,omitempty"`  // only when combineShares is on
	Stays         *ResCounts                 `json:"stays,omitempty"`   // only when the run has stay files
	Stopped       bool                       `json:"stopped,omitempty"` // the user stopped the run; post-phases left for the next run
}

// NewRunFolder creates <runsDir>/<yyyyMMdd-HHmmss> (with -2, -3, ... when it exists).
func NewRunFolder(runsDir string, now time.Time) (dir, run string, err error) {
	return newRunFolder(runsDir, now)
}

// WritePost writes problems.json and summary.json of a live post into its run folder.
func WritePost(r *PostResult, dir, run string) (PostSummary, error) {
	problems := r.Problems
	if problems == nil {
		problems = []Issue{}
	}
	if err := writeJSONFile(filepath.Join(dir, "problems.json"), problems); err != nil {
		return PostSummary{}, err
	}
	crashpoint.Hit("write-post")
	if r.Files != nil {
		if err := writeJSONFile(filepath.Join(dir, "files.json"), r.Files); err != nil {
			return PostSummary{}, err
		}
	}
	s := PostSummary{
		ARAccounts: r.ARAccounts, Mode: "post", Out: dir, Profiles: r.Profiles,
		Reservations: r.Reservations, Routing: r.Routing, Run: run, Shares: r.Shares, Blocks: r.Blocks,
		CheckIns: r.CheckIns, BlockLinks: r.BlockLinks, Cancels: r.Cancels, Stays: r.Stays, Rates: r.Rates, Packages: r.Packages,
		Restrictions: r.Restrictions, FixedCharges: r.FixedCharges, Keywords: r.Keywords, Negotiated: r.Negotiated, Preferences: r.Preferences,
		RoomRouting: r.RoomRouting, Changed: r.Changed, Relationships: r.Relationships, Commissions: r.Commissions, ProfileRouting: r.ProfileRouting,
		Limit: r.Limit, NotSent: r.NotSent, Stopped: r.Stopped, FileKinds: r.FileKinds, FilesProcessed: r.FilesProcessed,
	}
	for _, i := range r.Problems {
		if i.Severity == transform.SeverityError {
			s.Problems.Errors++
		} else {
			s.Problems.Warnings++
		}
	}
	if err := writeJSONFile(filepath.Join(dir, "summary.json"), s); err != nil {
		return PostSummary{}, err
	}
	return s, nil
}

// cancelRequests counts the planned postCancelReservation calls.
func cancelRequests(rs []Request) int {
	n := 0
	for _, r := range rs {
		if r.Operation == "postCancelReservation" {
			n++
		}
	}
	return n
}
