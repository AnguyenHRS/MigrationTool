// Package report summarises the job store: counts per entity, step and status, and the
// errors of failed and unfinished jobs grouped into classes (phase 8c, `oxi2ohip report`).
// It only reads the store.
package report

import (
	"encoding/csv"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"oxi2ohip/internal/store"
	"oxi2ohip/internal/transform"
)

// ErrorClass is one kind of error with the jobs that have it. Fields are in sorted key order.
type ErrorClass struct {
	Class    string   `json:"class"`
	Count    int      `json:"count"`
	Examples []string `json:"examples"` // "<entity> <V5 ID> <step>", at most maxExamples
}

const maxExamples = 5

// Counts are jobs per entity, step and status.
type Counts map[string]map[string]map[string]int

// Build counts the jobs and classes the errors of the failed and inflight (unfinished) ones,
// most frequent class first.
func Build(jobs []store.Job) (Counts, []ErrorClass) {
	counts := Counts{}
	byClass := map[string]*ErrorClass{}
	for _, j := range jobs {
		if counts[j.Entity] == nil {
			counts[j.Entity] = map[string]map[string]int{}
		}
		if counts[j.Entity][j.Step] == nil {
			counts[j.Entity][j.Step] = map[string]int{}
		}
		counts[j.Entity][j.Step][string(j.Status)]++
		if (j.Status != store.Failed && j.Status != store.Inflight) || j.LastError == "" {
			continue
		}
		c := Class(j.LastError)
		ec := byClass[c]
		if ec == nil {
			ec = &ErrorClass{Class: c, Examples: []string{}}
			byClass[c] = ec
		}
		ec.Count++
		if len(ec.Examples) < maxExamples {
			ec.Examples = append(ec.Examples, j.Entity+" "+j.SrcID+" "+j.Step)
		}
	}
	classes := make([]ErrorClass, 0, len(byClass))
	for _, ec := range byClass {
		classes = append(classes, *ec)
	}
	sort.Slice(classes, func(a, b int) bool {
		if classes[a].Count != classes[b].Count {
			return classes[a].Count > classes[b].Count
		}
		return classes[a].Class < classes[b].Class
	})
	return counts, classes
}

var (
	opPrefix   = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9 -]{0,40}?):\s`)
	httpStatus = regexp.MustCompile(`HTTP (\d{3})`)
	// OPERA codes as UAT sends them: OPERAWS-FOF00031, or a bare module code (BLK00093).
	operaCode = regexp.MustCompile(`\b(OPERAWS-[A-Z]+\d+|[A-Z]{3}\d{5})\b`)
	httpText  = regexp.MustCompile(`HTTP \d{3} \(([^;)]*)`)
	digits    = regexp.MustCompile(`\d+`)
)

const maxClassText = 80

// Class names the kind of an error text: the OHIP operation, the HTTP status and the OPERA
// code when there is one, else the first message with its numbers blanked, so errors that
// differ only in IDs or dates fall into one class.
func Class(e string) string {
	op := "other"
	if m := opPrefix.FindStringSubmatch(e); m != nil {
		op = m[1]
	}
	if m := httpStatus.FindStringSubmatch(e); m != nil {
		if c := operaCode.FindStringSubmatch(e); c != nil {
			return op + " HTTP " + m[1] + " " + c[1]
		}
		text := ""
		if t := httpText.FindStringSubmatch(e); t != nil {
			text = " " + blank(t[1])
		}
		return op + " HTTP " + m[1] + text
	}
	low := strings.ToLower(e)
	if strings.Contains(low, "deadline exceeded") || strings.Contains(low, "timeout") {
		return op + " timeout"
	}
	return blank(e)
}

// blank replaces numbers with # and cuts the text to maxClassText.
func blank(s string) string {
	s = strings.TrimSpace(digits.ReplaceAllString(s, "#"))
	if r := []rune(s); len(r) > maxClassText {
		s = string(r[:maxClassText]) + "…"
	}
	return s
}

// CSVHeader is the column order of report.csv. New columns go last, so the columns before them
// keep their place: severity (phase 23a), mark ("manual" for a record resolved by hand, 23c).
var CSVHeader = []string{"entity", "srcId", "step", "status", "dstId", "attempt", "errorClass", "lastError", "waitingOn", "file", "updatedAt", "severity", "mark"}

// JobSeverity is the severity of a job as the problems name it (phase 23a): a step that waits,
// or was not started yet, is pending (a later run takes it); a failed or unfinished one is an
// error (it needs a fix or a check); a done job has none.
func JobSeverity(s store.Status) string {
	switch s {
	case store.Waiting, store.Pending:
		return transform.SeverityPending
	case store.Failed, store.Inflight:
		return transform.SeverityError
	}
	return ""
}

// WriteCSV writes one row per job. Error texts are scrubbed again (hard rule 2), although the
// store only holds scrubbed ones.
func WriteCSV(w io.Writer, jobs []store.Job) error {
	cw := csv.NewWriter(w)
	if err := cw.Write(CSVHeader); err != nil {
		return err
	}
	for _, j := range jobs {
		class := ""
		if j.LastError != "" && (j.Status == store.Failed || j.Status == store.Inflight) {
			class = Class(j.LastError)
		}
		updated := ""
		if !j.UpdatedAt.IsZero() {
			updated = j.UpdatedAt.UTC().Format(time.RFC3339)
		}
		row := []string{j.Entity, j.SrcID, j.Step, string(j.Status), j.DstID, strconv.Itoa(j.Attempt),
			class, store.Scrub(j.LastError), j.WaitingOn, j.File, updated, JobSeverity(j.Status), j.Mark}
		if err := cw.Write(row); err != nil {
			return fmt.Errorf("report.csv: %w", err)
		}
	}
	cw.Flush()
	return cw.Error()
}
