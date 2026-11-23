package ui

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"oxi2ohip/internal/cli"
)

// maxShownBody is the most of one body the app shows; the file in the export keeps it all.
const maxShownBody = 256 << 10

// ExportSentBodies exports the bodies OPERA Cloud accepted in a run (phase 33c): `audit --run`
// ("" = the latest run that posted). The output names the folder to open.
func (a *App) ExportSentBodies(run string) (Result, error) {
	if err := a.licensed(); err != nil {
		return Result{}, err
	}
	defer timed("ExportSentBodies")()
	args := []string{"audit"}
	if run != "" {
		args = append(args, "--run", run)
	}
	return a.command(context.Background(), nil, args...)
}

// SentBody is one write of a record, with its body when it was kept.
type SentBody struct {
	Body       string `json:"body"`     // "" when not kept
	BodyFile   string `json:"bodyFile"` // the file's name, cli.NotKept or cli.AnswerLost
	CloudID    string `json:"cloudId"`
	Entity     string `json:"entity"`
	HTTPStatus string `json:"httpStatus"`
	Kept       bool   `json:"kept"`
	Method     string `json:"method"`
	Operation  string `json:"operation"`
	Path       string `json:"path"`
	Record     string `json:"record"`
	Run        string `json:"run"`
	SentAt     string `json:"sentAt"`
	Step       string `json:"step"`
	Truncated  bool   `json:"truncated"` // the body is longer than the app shows
}

// SentBodiesResult is a record's history of accepted writes, every run.
type SentBodiesResult struct {
	Dir            string     `json:"dir"`
	IncompleteRuns []string   `json:"incompleteRuns"`
	Rows           []SentBody `json:"rows"`
}

// SentBodies shows what was sent for one record in every run (`audit --all --id`): its V5 ID
// and its update-post jobs ("<ID>|..."). entity "" = every kind.
func (a *App) SentBodies(entity, id string) (SentBodiesResult, error) {
	if err := a.licensed(); err != nil {
		return SentBodiesResult{}, err
	}
	defer timed("SentBodies")()
	if id == "" {
		return SentBodiesResult{}, errors.New("enter the record's V5 ID")
	}
	args := []string{"audit", "--all", "--id", id}
	if entity != "" {
		args = append(args, "--entity", entity)
	}
	r, err := a.command(context.Background(), nil, args...)
	if err != nil {
		return SentBodiesResult{}, err
	}
	var s struct {
		CSV            string   `json:"csv"`
		Dir            string   `json:"dir"`
		IncompleteRuns []string `json:"incompleteRuns"`
	}
	if r.ExitCode != 0 || json.Unmarshal(r.Output, &s) != nil || s.CSV == "" {
		return SentBodiesResult{}, fmt.Errorf("audit: %s", lastLine(r.Log))
	}
	rows, err := readSentBodies(s.CSV, s.Dir)
	if err != nil {
		return SentBodiesResult{}, err
	}
	return SentBodiesResult{Dir: s.Dir, IncompleteRuns: s.IncompleteRuns, Rows: rows}, nil
}

// readSentBodies reads an export's audit.csv and the bodies it names.
func readSentBodies(csvPath, dir string) ([]SentBody, error) {
	f, err := os.Open(csvPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	recs, err := csv.NewReader(f).ReadAll()
	if err != nil {
		return nil, fmt.Errorf("audit.csv: %w", err)
	}
	out := []SentBody{}
	if len(recs) == 0 {
		return out, nil
	}
	col := map[string]int{}
	for i, h := range recs[0] {
		col[h] = i
	}
	for _, h := range cli.AuditCSVHeader {
		if _, ok := col[h]; !ok {
			return nil, fmt.Errorf("audit.csv: no column %s", h)
		}
	}
	for _, rec := range recs[1:] {
		get := func(h string) string { return rec[col[h]] }
		b := SentBody{BodyFile: get("body"), CloudID: get("cloudId"), Entity: get("entity"), HTTPStatus: get("httpStatus"),
			Method: get("method"), Operation: get("operation"), Path: get("path"), Record: get("record"), Run: get("run"),
			SentAt: get("sentAt"), Step: get("step")}
		if b.BodyFile != cli.NotKept && b.BodyFile != cli.AnswerLost {
			b.Kept = true
			b.Body, b.Truncated, err = readShown(filepath.Join(dir, "bodies", filepath.Base(b.BodyFile)))
			if err != nil {
				return nil, err
			}
		}
		out = append(out, b)
	}
	return out, nil
}

// readShown reads at most maxShownBody bytes of a body file.
func readShown(path string) (string, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", false, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxShownBody+1))
	if err != nil {
		return "", false, err
	}
	if len(data) > maxShownBody {
		return string(data[:maxShownBody]), true, nil
	}
	return string(data), false, nil
}
