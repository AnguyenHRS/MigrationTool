package report

import (
	"encoding/csv"
	"fmt"
	"io"
	"oxi2ohip/internal/exportfile"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"oxi2ohip/internal/store"
)

// OpenStep is one job that is not done (phase 21c, `report --open`). Fields are in sorted key
// order.
type OpenStep struct {
	Attempt   int    `json:"attempt"`
	CloudID   string `json:"cloudId"`   // the job's cloud ID, else the one of the record's create
	File      string `json:"file"`      // base name of the job's file
	Folder    string `json:"folder"`    // where that file is now (a sort folder, FolderTop, FolderGone)
	Kind      string `json:"kind"`      // Block link, Share join, ... Create
	LastTried string `json:"lastTried"` // RFC 3339, UTC
	Reason    string `json:"reason"`    // the last error, scrubbed
	Record    string `json:"record"`    // Profile, Reservation, Block, ...
	Status    string `json:"status"`    // Waiting, Failed, Unfinished, Not started
	V5ID      string `json:"v5Id"`
	WaitingOn string `json:"waitingOn"`
}

// Folder values of a file that is in no sort folder.
const (
	FolderTop  = exportfile.Top // still directly in its export folder
	FolderGone = exportfile.Gone
)

// kindOrder is the order of the open steps list (docs/build-plan.md 21c), then the steps of
// the other entities.
var kindOrder = []string{"Block link", "Share join", "Room routing", "Check-in", "Cancel", "Reinstate", "Block cancel", "Routing",
	"Fixed charges", "AR account", "Keywords", "Preferences", "Negotiated rates", "Commission",
	"Relationship", "Block grid", "Block rates", "Block status", "Update", "Create",
	"Rate schedules", "Deposit", "Ledger posting", "Remove keyword", "Room status", "Out of order"}

var stepKind = map[string]string{
	store.StepBlockLink:         "Block link",
	store.StepCombineShare:      "Share join",
	store.StepRoomRouting:       "Room routing",
	store.StepCheckIn:           "Check-in",
	store.StepCancel:            "Cancel",
	store.StepReinstate:         "Reinstate",
	store.StepRouting:           "Routing",
	store.StepFixedCharges:      "Fixed charges",
	store.StepARAccount:         "AR account",
	store.StepKeywords:          "Keywords",
	store.StepPreferences:       "Preferences",
	store.StepNegotiatedRates:   "Negotiated rates",
	store.StepCommissionAccount: "Commission",
	store.StepProfileRouting:    "Profile routing",
	store.StepRelationships:     "Relationship",
	store.StepBlockGrid:         "Block grid",
	store.StepBlockRates:        "Block rates",
	store.StepBlockStatus:       "Block status",
	store.StepBlockCancel:       "Block cancel",
	store.StepUpdate:            "Update",
	store.StepCreate:            "Create",
	store.StepRateSchedules:     "Rate schedules",
	store.StepDeposit:           "Deposit",
	store.StepPosting:           "Ledger posting",
	store.StepRemove:            "Remove keyword",
}

var entityRecord = map[string]string{
	store.EntityProfile:      "Profile",
	store.EntityReservation:  "Reservation",
	store.EntityBlock:        "Block",
	store.EntityStay:         "Stay",
	store.EntityRate:         "Rate",
	store.EntityPackage:      "Package",
	store.EntityRestriction:  "Restriction",
	store.EntityRoomStatus:   "Room",
	store.EntityOutOfOrder:   "Room",
	store.EntityDeposit:      "Deposit",
	store.EntityGuestLedger:  "Guest ledger",
	store.EntityARLedger:     "AR ledger",
	store.EntityStampRemoval: "Profile",
}

// openKind names a job's step. The room utilities keep the status they set in the step, so
// their kind comes from the entity. A step this list does not know shows as it is stored.
func openKind(j store.Job) string {
	switch j.Entity {
	case store.EntityRoomStatus:
		return "Room status"
	case store.EntityOutOfOrder:
		return "Out of order"
	}
	if k, ok := stepKind[j.Step]; ok {
		return k
	}
	return j.Step
}

var openStatus = map[store.Status]string{
	store.Waiting:  "Waiting",
	store.Failed:   "Failed",
	store.Inflight: "Unfinished",
	store.Pending:  "Not started",
}

// OpenSteps lists every job that is not done, by kind (kindOrder), record and V5 ID. jobs must
// be all jobs of the store: the cloud ID of an open step is read from its record's create job.
// locate tells the folder a job's file is in now; nil leaves Folder empty.
func OpenSteps(jobs []store.Job, locate func(path string) string) []OpenStep {
	created := map[[2]string]string{}
	for _, j := range jobs {
		if j.Step == store.StepCreate && j.Status == store.Done {
			created[[2]string{j.Entity, j.SrcID}] = j.DstID
		}
	}
	out := []OpenStep{} // an empty list, never null, in the JSON
	for _, j := range jobs {
		if j.Status == store.Done {
			continue
		}
		o := OpenStep{Attempt: j.Attempt, CloudID: j.DstID, Kind: openKind(j), Reason: store.Scrub(j.LastError),
			Record: entityRecord[j.Entity], Status: openStatus[j.Status], V5ID: j.SrcID, WaitingOn: j.WaitingOn}
		if o.Record == "" {
			o.Record = j.Entity
		}
		if o.Status == "" {
			o.Status = string(j.Status)
		}
		if o.CloudID == "" {
			o.CloudID = created[[2]string{j.Entity, j.SrcID}]
		}
		if j.File != "" {
			// A store written on Windows keeps backslashes; ToSlash alone would not split
			// them on another system.
			o.File = filepath.Base(filepath.FromSlash(slashes(j.File)))
			if locate != nil {
				o.Folder = locate(j.File)
			}
		}
		if !j.UpdatedAt.IsZero() {
			o.LastTried = j.UpdatedAt.UTC().Format(time.RFC3339)
		}
		out = append(out, o)
	}
	rank := map[string]int{}
	for i, k := range kindOrder {
		rank[k] = i
	}
	pos := func(k string) int {
		if r, ok := rank[k]; ok {
			return r
		}
		return len(kindOrder)
	}
	sort.SliceStable(out, func(a, b int) bool {
		x, y := out[a], out[b]
		if pos(x.Kind) != pos(y.Kind) {
			return pos(x.Kind) < pos(y.Kind)
		}
		if x.Kind != y.Kind {
			return x.Kind < y.Kind
		}
		if x.Record != y.Record {
			return x.Record < y.Record
		}
		return x.V5ID < y.V5ID
	})
	return out
}

func slashes(p string) string {
	b := []byte(p)
	for i, c := range b {
		if c == '\\' {
			b[i] = '/'
		}
	}
	return string(b)
}

// OpenCounts counts the open steps per kind and status.
func OpenCounts(steps []OpenStep) map[string]map[string]int {
	out := map[string]map[string]int{}
	for _, s := range steps {
		if out[s.Kind] == nil {
			out[s.Kind] = map[string]int{}
		}
		out[s.Kind][s.Status]++
	}
	return out
}

// OpenCSVHeader is the column order of open-steps.csv.
var OpenCSVHeader = []string{"kind", "record", "v5Id", "cloudId", "status", "waitingOn", "reason", "file", "folder", "lastTried", "attempt"}

// WriteOpenCSV writes one row per open step.
func WriteOpenCSV(w io.Writer, steps []OpenStep) error {
	cw := csv.NewWriter(w)
	if err := cw.Write(OpenCSVHeader); err != nil {
		return err
	}
	for _, s := range steps {
		row := []string{s.Kind, s.Record, s.V5ID, s.CloudID, s.Status, s.WaitingOn, s.Reason, s.File, s.Folder,
			s.LastTried, strconv.Itoa(s.Attempt)}
		if err := cw.Write(row); err != nil {
			return fmt.Errorf("open-steps.csv: %w", err)
		}
	}
	cw.Flush()
	return cw.Error()
}

// NextStep names what clears an open step (phase 21d). It only says what to do: the open steps
// list never posts. The waits are the `waiting_on` forms the orchestrator writes (decisions.md
// 2026-11-13).
func NextStep(s OpenStep) string {
	if s.Status == "Waiting" && s.WaitingOn != "" {
		kind, value, _ := strings.Cut(s.WaitingOn, ":")
		switch kind {
		case "reservation":
			return "Post reservation " + value + " first"
		case "block":
			return "Post block " + value + " first"
		case "rate":
			return "Post rate " + value + " first"
		case "businessDate":
			return "Post again when the business date is " + value
		case "update":
			return "Post with Update changed records on"
		}
		return "Waits on " + s.WaitingOn + ": post again when it is done"
	}
	switch s.Status {
	case "Failed":
		if s.Reason != "" {
			return "Fix: " + short(s.Reason) + "; then post again"
		}
		return "Fix the cause, then post again"
	case "Waiting":
		return "Post again"
	}
	return "Post again" // Unfinished, Not started: the next post takes it
}

// short keeps the first line of a reason, at most 160 characters.
func short(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > 160 {
		return string(r[:157]) + "..."
	}
	return s
}
