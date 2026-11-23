package cli

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"oxi2ohip/internal/audit"
	"oxi2ohip/internal/store"
)

// NotKept is the body column of a write posted before phase 33: HttpRequest has its row, no
// body was kept.
const NotKept = "body not kept"

// AnswerLost is the body column of a write sent without an answer recorded (timeout, transport
// error, or the process stopped): OPERA Cloud may have saved it; no body is kept for it
// (phase 33b keeps 2xx only). The job store reads OPERA Cloud first on the next post.
const AnswerLost = "answer lost (may have reached OPERA Cloud)"

// AuditCSVHeader is audit.csv's header (the app reads the file by these names).
var AuditCSVHeader = []string{"entity", "record", "step", "operation", "method", "path", "cloudId",
	"httpStatus", "sentAt", "run", "mappingHash", "body"}

// auditSummary is the JSON printed by `audit`. Fields are in sorted key order.
type auditSummary struct {
	AnswerLost     int      `json:"answerLost"` // writes sent without an answer recorded
	Bodies         int      `json:"bodies"`
	CSV            string   `json:"csv"`
	Dir            string   `json:"dir"`
	IncompleteRuns []string `json:"incompleteRuns"` // runs whose bodies are not all kept
	NotKept        int      `json:"notKept"`        // accepted writes without a kept body
	Rows           int      `json:"rows"`
	Run            string   `json:"run"` // "all" with --all
}

// runAudit exports the request bodies OPERA Cloud accepted (phase 33c), read-only and without
// the hotel lock: audit.db and the job store are only read, so it runs beside a post. Each
// kept body becomes a file; an accepted write HttpRequest knows without a body (posted before
// phase 33, or an audit write that failed) is listed as "body not kept", and a write sent
// without an answer recorded as "answer lost": an audit shows all that may have changed OPERA
// Cloud (user, 2026-11-23).
func runAudit(ctx context.Context, args []string, g *globals, stdout, stderr io.Writer) int {
	fs := newFlagSet("audit", g, stderr)
	runID := fs.String("run", "", "run ID (default: the latest run that posted)")
	all := fs.Bool("all", false, "every run, not one")
	entity := fs.String("entity", "", "one kind of record (profile, reservation, block, ...)")
	id := fs.String("id", "", "one record: its V5 ID (also its update-post jobs, \"<ID>|...\")")
	if err := fs.Parse(args); err != nil {
		return exitError
	}
	fail := func(err error) int {
		fmt.Fprintln(stderr, "audit:", err)
		return exitProblems
	}
	if fs.NArg() > 0 {
		return fail(fmt.Errorf("unexpected argument %q", fs.Arg(0)))
	}
	if *all && *runID != "" {
		return fail(errors.New("--run and --all exclude each other"))
	}
	st, err := store.OpenReadOnly(g.store)
	if errors.Is(err, os.ErrNotExist) {
		return fail(fmt.Errorf("no job store at %s", g.store))
	}
	if err != nil {
		return fail(err)
	}
	defer st.Close()

	s := auditSummary{Run: "all", IncompleteRuns: []string{}}
	if !*all {
		if *runID != "" {
			if _, err := st.GetRun(ctx, *runID); errors.Is(err, store.ErrNoRun) {
				return fail(fmt.Errorf("no run %s in %s", *runID, g.store))
			} else if err != nil {
				return fail(err)
			}
			s.Run = *runID
		} else {
			if s.Run, err = st.LastPostRun(ctx); err != nil {
				return fail(err)
			}
			if s.Run == "" {
				return fail(fmt.Errorf("no run that posted in %s", g.store))
			}
		}
	}

	runsDir := g.runsDir()
	var db *audit.DB // nil: nothing kept yet
	// audit.db sits beside the store (it moves with it); the export goes with the run folders.
	if db, err = audit.OpenReadOnly(filepath.Join(filepath.Dir(g.store), audit.FileName)); errors.Is(err, os.ErrNotExist) {
		db = nil
	} else if err != nil {
		return fail(err)
	} else {
		defer db.Close()
	}

	s.Dir = filepath.Join(runsDir, "audit-"+time.Now().Format("20060102-150405"))
	if err := os.MkdirAll(filepath.Join(s.Dir, "bodies"), 0o755); err != nil {
		return fail(err)
	}
	s.CSV = filepath.Join(s.Dir, "audit.csv")
	f, err := os.Create(s.CSV)
	if err != nil {
		return fail(err)
	}
	if err := exportAudit(ctx, st, db, auditScope(s.Run), *entity, *id, s.Dir, f, &s); err != nil {
		f.Close()
		return fail(err)
	}
	if err := f.Close(); err != nil {
		return fail(err)
	}
	if err := writeJSON(stdout, s); err != nil {
		return fail(err)
	}
	return exitOK
}

func auditScope(run string) string {
	if run == "all" {
		return ""
	}
	return run
}

// exportAudit writes audit.csv and the body files: the kept bodies in the order sent, then the
// writes HttpRequest has without a kept body (accepted, or no answer recorded), in the order
// recorded.
func exportAudit(ctx context.Context, st *store.Store, db *audit.DB, run, entity, id, dir string, out io.Writer, s *auditSummary) error {
	w := csv.NewWriter(out)
	if err := w.Write(AuditCSVHeader); err != nil {
		return err
	}
	kept := map[string]bool{} // HttpRequest IDs with a kept body
	if db != nil {
		err := db.Rows(ctx, audit.Filter{Run: run, Entity: entity, Record: id}, func(r audit.Row) error {
			name := bodyFileName(r)
			if err := os.WriteFile(filepath.Join(dir, "bodies", name), prettyBody(r.Body), 0o644); err != nil {
				return err
			}
			if r.CallID != "" {
				kept[r.CallID] = true
			}
			s.Bodies++
			s.Rows++
			return w.Write([]string{r.Entity, r.SrcID, r.Step, r.Operation, r.Method, r.Path, r.DstID,
				strconv.Itoa(r.HTTPStatus), r.SentAt, r.Run, r.MappingHash, name})
		})
		if err != nil {
			return fmt.Errorf("audit.db: %w", err)
		}
		inc, err := db.IncompleteRuns(ctx)
		if err != nil {
			return fmt.Errorf("audit.db: %w", err)
		}
		for _, r := range inc {
			if run == "" || r == run {
				s.IncompleteRuns = append(s.IncompleteRuns, r)
			}
		}
	}
	err := st.WriteCalls(ctx, store.CallFilter{Run: run, Entity: entity, Record: id}, func(c store.WriteCall) error {
		if kept[c.ID] {
			return nil
		}
		body := NotKept
		if c.Status >= 200 && c.Status <= 299 {
			s.NotKept++
		} else {
			body = AnswerLost
			s.AnswerLost++
		}
		s.Rows++
		return w.Write([]string{c.Entity, c.SrcID, c.Step, "", c.Method, c.Path, "",
			strconv.Itoa(c.Status), c.Time, c.RunID, "", body})
	})
	if err != nil {
		return err
	}
	w.Flush()
	return w.Error()
}

// bodyFileName is <seq>-<entity>-<id>-<operation>.json; the seq is padded so the files sort in
// the order sent, and the parts keep only characters every file system takes (an update-post
// record is "49463|<hash>", a block code may hold spaces or a slash).
func bodyFileName(r audit.Row) string {
	return fmt.Sprintf("%09d-%s-%s-%s.json", r.Seq, safeName(r.Entity), safeName(r.SrcID), safeName(r.Operation))
}

func safeName(s string) string {
	if s == "" {
		return "_"
	}
	var b strings.Builder
	for _, c := range s {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '.', c == '_', c == '-':
			b.WriteRune(c)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

// prettyBody indents a JSON body for reading; anything else is written as stored.
func prettyBody(body []byte) []byte {
	var b bytes.Buffer
	if json.Indent(&b, body, "", "  ") != nil {
		return body
	}
	b.WriteByte('\n')
	return b.Bytes()
}
