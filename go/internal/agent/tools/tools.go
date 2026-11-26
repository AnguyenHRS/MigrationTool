// Package tools is the one set of tools an AI agent may call in oxi2ohip (phase 10), whether
// it runs through the Claude API (agent/claudeapi) or a local Claude Code / Codex through the
// MCP server (agent/mcp). The tools read the tool's state through the same commands as the CLI
// and the app; every result is masked (agent/mask) and capped. Phase 10a has read-only tools
// only: nothing here posts, changes a mapping file, or reads .env or the token file.
package tools

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"oxi2ohip/internal/agent/cloudread"
	"oxi2ohip/internal/agent/mask"
	"oxi2ohip/internal/catalogue"
	"oxi2ohip/internal/config"
	"oxi2ohip/internal/mapping"
)

// Env is where the tools find the tool's state.
type Env struct {
	Root         string // working folder (the repository or the install folder)
	MappingDir   string // absolute
	CatalogueDir string // absolute; "" when no snapshot is set
	RunsDir      string // the folder of the job store (run folders)
	EnvFile      string // the .env file: app_status shows its plain values and which keys are set, never a secret
	StorePath    string // the job store
	ExportFolder string // the export folder chosen in the app ("" outside the app)
	OutDir       string // the conversation's folder: save_file writes here only ("" = saving is off)
	XMLAccess    bool   // read_xml and propose_xml_change: off unless unlocked with the code in the AI panel
	// XMLFullAccess (phase 37g, with XMLAccess): the XML tools show and may change personal
	// fields; card data stays masked and unchangeable. Their results are masked for cards only.
	XMLFullAccess bool
	// Cloud runs cloud_get (phase 10d): GET calls to OPERA Cloud, masked; nil = not offered.
	// One Reader per conversation (it counts the calls).
	Cloud *cloudread.Reader
	// Run runs one oxi2ohip command in-process with the global flags already applied and returns
	// its standard output, its standard error and the exit code.
	Run func(ctx context.Context, args []string) (stdout []byte, stderr string, code int)
}

// Tool is one agent tool. Schema is a JSON Schema object (properties of type string or boolean).
type Tool struct {
	Name        string
	Description string
	Schema      map[string]any
	ReadOnly    bool
	handle      func(ctx context.Context, env Env, in map[string]any) (string, error)
}

// maxResult caps one tool result (characters): enough for a mapping file or a sample XML.
const maxResult = 60000

func object(required []string, props map[string]any) map[string]any {
	if required == nil {
		required = []string{}
	}
	return map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}
}

func str(desc string) map[string]any  { return map[string]any{"type": "string", "description": desc} }
func flag(desc string) map[string]any { return map[string]any{"type": "boolean", "description": desc} }

// All returns the tools, in a fixed order (the order is part of the cached prompt prefix).
func All() []Tool {
	return []Tool{
		{Name: "app_status", ReadOnly: true, handle: appStatus, Schema: object(nil, map[string]any{}),
			Description: "What the app is set up with now: the hotel's OHIP connection (host, hotel, enterprise, scope, whether it is UAT, which credentials are set - never their values - and the .env problems), whether the AI key is set, the folders in use (mapping folder, catalogue snapshot and when it was saved, job store, the export folder chosen in the app) and the latest run folders. Call it first when the question is about the setup or the screens."},
		{Name: "list_mapping_files", ReadOnly: true, handle: listMappingFiles, Schema: object(nil, map[string]any{}),
			Description: "List the mapping files of the current mapping folder with their number of V5 codes and OPERA Cloud codes and whether the file is disabled (migrateAsIs)."},
		{Name: "read_mapping", ReadOnly: true, handle: readMapping, Schema: object([]string{"file"}, map[string]any{"file": str("mapping file name, e.g. MarketCodesMapping.json")}),
			Description: "Read one mapping file: defaultValue, migrateAsIs and the collection (each OPERA Cloud code with the V5 codes mapped to it)."},
		{Name: "cloud_list", ReadOnly: true, handle: cloudList, Schema: object([]string{"file"}, map[string]any{"file": str("mapping file name")}),
			Description: "The OPERA Cloud codes (with descriptions, and the group for preferences) that a mapping file may map to, from the catalogue snapshot."},
		{Name: "export_codes", ReadOnly: true, handle: exportCodes,
			Schema:      object([]string{"folder"}, map[string]any{"folder": str("folder of OXI XML files"), "subfolders": flag("also the XML files of subfolders")}),
			Description: "Read every XML file of an export folder offline and list, per mapping file, the V5 codes it uses, how often, what each resolves to now (cloud) and by which rule (explicit, sameCode, asIs, default, or empty when it goes nowhere)."},
		{Name: "validate", ReadOnly: true, handle: validate,
			Schema:      object([]string{"folder"}, map[string]any{"folder": str("folder of OXI XML files"), "online": flag("also check against OPERA Cloud (read-only calls); default false")}),
			Description: "Validate the XML files of a folder with the current mapping and list the problems (severity, file, record, field, code, problem). Nothing is posted."},
		{Name: "dry_run", ReadOnly: false, handle: dryRun, Schema: object([]string{"folder"}, map[string]any{"folder": str("folder of OXI XML files (the files directly in it)")}),
			Description: "Plan every request of a post of the folder without any call to OPERA Cloud (a dry run): the summary per entity and the problems, in a new run folder under runs/. Use it to check whether a fix works. A live post is not possible from here."},
		{Name: "mapping_check", ReadOnly: true, handle: mappingCheck, Schema: object(nil, map[string]any{"online": flag("check against the live OPERA Cloud lists; default false (catalogue snapshot)")}),
			Description: "Check every mapping file for problems: conflicts (a V5 code under two OPERA Cloud codes) and OPERA Cloud codes that are not in the cloud list."},
		{Name: "report", ReadOnly: true, handle: report, Schema: object(nil, map[string]any{"run": str("run ID; empty for the latest post")}),
			Description: "Summary of a post run from the job store: counts per entity, step and status, and the error classes of failed jobs."},
		{Name: "run_problems", ReadOnly: true, handle: runProblems, Schema: object([]string{"run"}, map[string]any{"run": str("run ID (a folder under runs/)")}),
			Description: "The problems a dry run or live post recorded (problems.json of the run)."},
		{Name: "read_xml", ReadOnly: true, handle: readXML, Schema: object([]string{"file"}, map[string]any{"file": str("path of an OXI .xml file")}),
			Description: "Read one OXI XML file, masked: names, contacts, addresses, birth dates, document and membership numbers and free text are replaced, card numbers keep their last 4 digits. Codes, dates of stay, statuses and IDs are readable. With full XML access only card data is hidden: each card block shows as a placeholder comment <!--oxi2ohip-card-N--> (keep it where the card goes when you replace an element)."},
		{Name: "propose_mapping", ReadOnly: false, handle: proposeMapping,
			Schema: object([]string{"file", "v5", "cloud", "reason"}, map[string]any{
				"file":   str("mapping file name, e.g. MarketCodesMapping.json"),
				"v5":     str("the V5 code"),
				"cloud":  str("the OPERA Cloud code it should map to (from cloud_list)"),
				"reason": str("one short sentence: why this code"),
			}),
			Description: "Suggest a mapping (V5 code -> OPERA Cloud code) for the user to accept or reject in Step 3 Map. Use it for every mapping you recommend, one call per V5 code. It does not change the mapping file. The OPERA Cloud code must be in the file's cloud list."},
		{Name: "propose_xml_change", ReadOnly: false, handle: proposeXMLChange,
			Schema: object([]string{"file", "path", "from", "to", "reason"}, map[string]any{
				"file":   str("path of the export .xml file"),
				"path":   str("the field: elements from below the root with 1-based indexes, then the element or @attribute, e.g. RoomStays/RoomStay[1]/TimeSpan/startTime or RoomStays/RoomStay[1]/@reservationStatusType"),
				"from":   str("the value the field holds now (as read_xml shows it)"),
				"to":     str("the new value"),
				"reason": str("one short sentence: why (e.g. arrival before the business date, BLK00093)"),
			}),
			Description: "Propose a change to one field of an export XML file for the user to accept or reject in the assistant panel; the app then changes only that value, after a backup. Personal fields (names, contacts, addresses, birth dates, documents, membership numbers, comments) are refused unless full XML access is on; card fields are always refused. One call per field. It does not change the file."},
		{Name: "propose_xml_changes", ReadOnly: false, handle: proposeXMLChanges,
			Schema: object([]string{"file", "changes", "reason"}, map[string]any{
				"file": str("path of the export .xml file"),
				"changes": map[string]any{"type": "array", "description": "the changes (up to 5000), each {op, path, from, to, xml}", "items": object([]string{"path"}, map[string]any{
					"op":   str("set (default): one field from -> to; replace_all: every field the path matches (steps without an index match any sibling) that holds from, set to to; remove: delete the element at path; add: insert xml as the last content of the element at path; replace: the whole element at path (\"/\" = the whole document) becomes xml"),
					"path": str("field path (set, replace_all) or element path (remove, add, replace; \"/\" for the root with replace)"),
					"from": str("value now (set, replace_all)"),
					"to":   str("new value (set, replace_all)"),
					"xml":  str("add: the XML to insert, e.g. <RoomRate ... />; replace: the new element (card placeholders <!--oxi2ohip-card-N--> of the old element kept, each once)"),
				})},
				"reason": str("one short sentence: why"),
			}),
			Description: "Propose many changes to ONE export XML file at once: set fields, replace a value in every matching field (op replace_all), remove elements (op remove), add an element (op add) or rewrite a whole element or the whole document (op replace). E.g. shift every stay date, fix a code in all reservations of the file, drop a block. Elements that are or hold personal data can be added, removed or rewritten only with full XML access; card data never (keep the card placeholders). The result must be well-formed XML. The user accepts or rejects them together; the app backs the file up and changes only those values. All or none: one personal/card field, stale value or unknown path refuses the whole proposal. Paths of set, remove and add must name exactly one field or element. It does not change the file."},
		{Name: "check_emails", ReadOnly: true, handle: checkEmails, Schema: object(nil, map[string]any{"path": str("an export .xml file or folder (its files directly in it); empty = the export folder chosen in the app")}),
			Description: "Check every e-mail field of the export (ElectronicAddress/eAddress and e-mail-type phone entries such as ALT_EMAIL, in profiles and in profiles inside reservations) against RFC 5322 (address syntax) and RFC 5321 (64 characters before the @, 255 for the domain, 254 in all). Lists file, field path, problem, the safe fix (spaces, mailto:, Name <a@b>, several addresses in one field, stray dots, a comma or semicolon in the domain, upper case domain) or 'check by hand', and likely typos (gmial.com), which are never changed. Addresses are shown partly unless full XML access is on."},
		{Name: "fix_emails", ReadOnly: false, handle: fixEmails, Schema: object(nil, map[string]any{"path": str("an export .xml file or folder; empty = the export folder chosen in the app")}),
			Description: "Propose the safe e-mail fixes check_emails lists: one proposal per file (set the field from its value to the fix), which the user accepts or rejects in the assistant panel; the app backs the file up and changes only those values. Needs full XML access (an e-mail is a personal field). Addresses without a safe fix and typos are left for the user. It does not change the files."},
		{Name: "list_store_tables", ReadOnly: true, handle: listStoreTables, Schema: object(nil, map[string]any{}),
			Description: "The tables of the job store (SQLite) with their columns and the schema version. Read-only. Use it before query_store."},
		{Name: "query_store", ReadOnly: true, handle: queryStore,
			Schema:      object([]string{"sql"}, map[string]any{"sql": str("one SELECT statement"), "limit": str("max rows, 1-500; default 100")}),
			Description: "Run one read-only SELECT on the job store and return the rows as JSON (jobs, runs, requests, read-back, share legs...). It cannot change the store. Results are masked and capped at 500 rows."},
		{Name: "save_file", ReadOnly: false, handle: saveFile,
			Schema: object([]string{"name", "content"}, map[string]any{
				"name":    str("file name only, ending in .csv, .md, .txt, .json or .html, e.g. problems_20261023-143453.csv"),
				"content": str("the whole content of the file"),
			}),
			Description: "Save a file the user asked for (a report, a CSV of problems, notes) into this conversation's folder; returns its full path, which the user can open from the chat. An existing file is never overwritten (a -2, -3 is added). The content is masked like every tool output. It cannot change mapping files, settings or anything else."},
		{Name: "cloud_get", ReadOnly: true, handle: cloudGet,
			Schema: object(nil, map[string]any{
				"operation": str("a GET operation of docs/ohip-operations.md, e.g. getReservation, getHotelReservations, getProfile, getBlocks; spec/operation when the ID is in two specs. Empty with describe: the list of operations"),
				"params":    map[string]any{"type": "object", "description": "path and query parameters by name, values as text (arrays comma-separated), e.g. {\"reservationId\": \"123456\"} or {\"externalReferenceIds\": \"8812345\", \"externalSystemCodes\": \"PMSID\"}. hotelId is always the selected hotel", "additionalProperties": map[string]any{"type": "string"}},
				"describe":  flag("true: show the operation's path and parameters (or the list of operations) without calling OPERA Cloud"),
			}),
			Description: "Read OPERA Cloud for the selected hotel with one GET call (never a change): a reservation or profile as OPERA Cloud holds it, a block, postings, AR accounts, rooms, lists of values. Use it to compare V5 with OPERA Cloud when a record failed or is pending, or to explain an OPERA error from the cloud's actual state. Find a migrated record by its V5 ID with getHotelReservations (externalReferenceIds + externalSystemCodes=PMSID) or by the cloud ID from the job store (query_store). Searching by guest names, contacts, addresses or free text is not possible; the reply is masked (personal and card data). At most 50 calls per conversation; a production hotel is read only through the Claude API connection. Call with describe first when unsure of the parameters."},
		{Name: "search_specs", ReadOnly: true, handle: searchSpecs, Schema: object([]string{"query"}, map[string]any{"query": str("words to find, e.g. an operation ID or a field name")}),
			Description: "Search the OHIP OpenAPI specifications and the list of operations the tool uses (offline) for lines that contain all the words of the query."},
	}
}

// cloudGet is the cloud_get tool (phase 10d): describe offline, or one masked GET call.
func cloudGet(ctx context.Context, env Env, in map[string]any) (string, error) {
	op := s(in, "operation")
	if b(in, "describe") || op == "" {
		return cloudread.Describe(op)
	}
	if env.Cloud == nil {
		return "", errors.New("OPERA Cloud reads are not available in this connection")
	}
	params := map[string]string{}
	if m, ok := in["params"].(map[string]any); ok {
		for k, v := range m {
			params[k], _ = v.(string)
		}
	}
	return env.Cloud.Get(ctx, op, params)
}

// xmlTools work on the export XML files: offered only when XML access is unlocked.
var xmlTools = map[string]bool{"read_xml": true, "propose_xml_change": true, "propose_xml_changes": true, "check_emails": true, "fix_emails": true}

// AllFor returns the tools this environment offers: All without the XML tools unless XML access
// is unlocked.
func AllFor(env Env) []Tool {
	var out []Tool
	for _, t := range All() {
		if !xmlTools[t.Name] || env.XMLAccess {
			out = append(out, t)
		}
	}
	return out
}

// Find returns the tool with this name.
func Find(name string) (Tool, bool) {
	for _, t := range All() {
		if t.Name == name {
			return t, true
		}
	}
	return Tool{}, false
}

// Call checks the input against the tool's schema, runs the tool and returns its masked,
// capped result. A failure is an error the agent sees as its tool result.
func Call(ctx context.Context, env Env, name string, input json.RawMessage) (string, error) {
	t, ok := Find(name)
	if !ok {
		return "", fmt.Errorf("unknown tool %q", name)
	}
	if xmlTools[name] && !env.XMLAccess {
		return "", errors.New("XML access is off: the user enables it in the AI connection panel with the access code")
	}
	in := map[string]any{}
	if len(strings.TrimSpace(string(input))) > 0 {
		if err := json.Unmarshal(input, &in); err != nil {
			return "", fmt.Errorf("input is not a JSON object: %w", err)
		}
	}
	if err := check(t.Schema, in); err != nil {
		return "", err
	}
	// With full XML access the XML tools' results keep personal data; card numbers never.
	hide := mask.Text
	if xmlTools[name] && env.XMLFullAccess {
		hide = mask.Cards
	}
	out, err := t.handle(ctx, env, in)
	if err != nil {
		return "", errors.New(hide(err.Error()))
	}
	out = hide(out)
	if len(out) > maxResult {
		out = out[:maxResult] + fmt.Sprintf("\n... cut: %d more characters", len(out)-maxResult)
	}
	return out, nil
}

// check validates an input against an object schema of string and boolean properties (inputs
// may arrive streamed and truncated, so they are never trusted).
func check(schema map[string]any, in map[string]any) error {
	props, _ := schema["properties"].(map[string]any)
	for k, v := range in {
		p, ok := props[k].(map[string]any)
		if !ok {
			return fmt.Errorf("unknown input %q", k)
		}
		switch p["type"] {
		case "string":
			if _, ok := v.(string); !ok {
				return fmt.Errorf("input %q must be a string", k)
			}
		case "boolean":
			if _, ok := v.(bool); !ok {
				return fmt.Errorf("input %q must be true or false", k)
			}
		case "object":
			m, ok := v.(map[string]any)
			if !ok {
				return fmt.Errorf("input %q must be an object", k)
			}
			for mk, mv := range m {
				if _, ok := mv.(string); !ok {
					return fmt.Errorf("input %q: value of %q must be text", k, mk)
				}
			}
		case "array":
			list, ok := v.([]any)
			if !ok {
				return fmt.Errorf("input %q must be a list", k)
			}
			item, _ := p["items"].(map[string]any)
			for i, e := range list {
				m, ok := e.(map[string]any)
				if !ok {
					return fmt.Errorf("input %q item %d must be an object", k, i+1)
				}
				if err := check(item, m); err != nil {
					return fmt.Errorf("input %q item %d: %w", k, i+1, err)
				}
			}
		}
	}
	req, _ := schema["required"].([]string)
	for _, k := range req {
		if l, ok := in[k].([]any); ok {
			if len(l) == 0 {
				return fmt.Errorf("input %q is required", k)
			}
			continue
		}
		if s, _ := in[k].(string); strings.TrimSpace(s) == "" {
			return fmt.Errorf("input %q is required", k)
		}
	}
	return nil
}

func s(in map[string]any, k string) string { v, _ := in[k].(string); return strings.TrimSpace(v) }
func b(in map[string]any, k string) bool   { v, _ := in[k].(bool); return v }

func jsonText(v any) (string, error) {
	out, err := json.MarshalIndent(v, "", "  ")
	return string(out), err
}

// mappingFile resolves a mapping file name inside the mapping folder (no paths).
func mappingFile(env Env, name string) (string, error) {
	if !strings.HasSuffix(name, ".json") {
		name += ".json"
	}
	if name != filepath.Base(name) {
		return "", fmt.Errorf("%q is not a mapping file name", name)
	}
	return filepath.Join(env.MappingDir, name), nil
}

func listMappingFiles(_ context.Context, env Env, _ map[string]any) (string, error) {
	paths, err := filepath.Glob(filepath.Join(env.MappingDir, "*.json"))
	if err != nil {
		return "", err
	}
	type row struct {
		File        string `json:"file"`
		V5Codes     int    `json:"v5Codes"`
		CloudCodes  int    `json:"cloudCodes"`
		MigrateAsIs bool   `json:"migrateAsIs"`
	}
	var out []row
	for _, p := range paths {
		d, err := mapping.ReadDoc(p)
		if err != nil {
			out = append(out, row{File: filepath.Base(p) + " (unreadable: " + err.Error() + ")"})
			continue
		}
		r := row{File: filepath.Base(p), CloudCodes: len(d.Collection), MigrateAsIs: d.MigrateAsIs}
		for _, e := range d.Collection {
			r.V5Codes += len(e.V5)
		}
		out = append(out, r)
	}
	return jsonText(out)
}

func readMapping(_ context.Context, env Env, in map[string]any) (string, error) {
	p, err := mappingFile(env, s(in, "file"))
	if err != nil {
		return "", err
	}
	d, err := mapping.ReadDoc(p)
	if err != nil {
		return "", err
	}
	return jsonText(d)
}

func cloudList(_ context.Context, env Env, in map[string]any) (string, error) {
	if env.CatalogueDir == "" {
		return "", errors.New("no catalogue snapshot is set: load the cloud lists in the app first")
	}
	cat, err := catalogue.Read(env.CatalogueDir)
	if err != nil {
		return "", err
	}
	items := cat.Items(s(in, "file"))
	if items == nil {
		return "", fmt.Errorf("%s has no OPERA Cloud list (fixed values or explicit mappings only)", s(in, "file"))
	}
	return jsonText(items)
}

// command runs an oxi2ohip command and returns its output; the last stderr line explains a
// failure.
func command(ctx context.Context, env Env, args ...string) (string, error) {
	if env.Run == nil {
		return "", errors.New("commands are not available here")
	}
	out, stderr, code := env.Run(ctx, args)
	if code == 2 && len(strings.TrimSpace(string(out))) == 0 {
		lines := strings.Split(strings.TrimSpace(stderr), "\n")
		return "", fmt.Errorf("%s failed: %s", strings.Join(args[:min(2, len(args))], " "), lines[len(lines)-1])
	}
	return string(out), nil
}

func exportCodes(ctx context.Context, env Env, in map[string]any) (string, error) {
	args := []string{"mapping", "codes", s(in, "folder")}
	if b(in, "subfolders") {
		args = append(args, "--subfolders")
	}
	return command(ctx, env, args...)
}

func validate(ctx context.Context, env Env, in map[string]any) (string, error) {
	args := []string{"validate", s(in, "folder")}
	if !b(in, "online") {
		args = append(args, "--offline")
	}
	return command(ctx, env, args...)
}

func mappingCheck(ctx context.Context, env Env, in map[string]any) (string, error) {
	args := []string{"mapping", "check"}
	if !b(in, "online") {
		args = append(args, "--offline")
	}
	return command(ctx, env, args...)
}

func report(ctx context.Context, env Env, in map[string]any) (string, error) {
	args := []string{"report"}
	if run := s(in, "run"); run != "" {
		args = append(args, "--run", run)
	}
	return command(ctx, env, args...)
}

func runProblems(_ context.Context, env Env, in map[string]any) (string, error) {
	run := s(in, "run")
	if run != filepath.Base(run) || run == "." || run == ".." {
		return "", fmt.Errorf("%q is not a run ID", run)
	}
	b, err := os.ReadFile(filepath.Join(env.RunsDir, run, "problems.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("run %s has no problems.json", run)
	}
	return string(b), err
}

func readXML(_ context.Context, env Env, in map[string]any) (string, error) {
	p := s(in, "file")
	if !strings.EqualFold(filepath.Ext(p), ".xml") {
		return "", errors.New("only .xml files can be read")
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(env.Root, p)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	// Show ü, not broken bytes, so the values the agent quotes match what the edit tools read.
	if b, err = asUTF8(b); err != nil {
		return "", err
	}
	if env.XMLFullAccess {
		return mask.XMLCardsOnly(string(b)), nil
	}
	return mask.XML(string(b)), nil
}

// searchSpecs finds lines that contain every word of the query (case-insensitive) in the OHIP
// specifications and the operations list; at most 40 lines.
func searchSpecs(_ context.Context, env Env, in map[string]any) (string, error) {
	words := strings.Fields(strings.ToLower(s(in, "query")))
	if len(words) == 0 {
		return "", errors.New("empty query")
	}
	var files []string
	filepath.WalkDir(filepath.Join(env.Root, "docs", "ohip-specs"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && (strings.HasSuffix(p, ".json") || strings.HasSuffix(p, ".yaml") || strings.HasSuffix(p, ".md")) {
			files = append(files, p)
		}
		return nil
	})
	files = append(files, filepath.Join(env.Root, "docs", "ohip-operations.md"))
	sort.Strings(files)
	var hits []string
	for _, f := range files {
		fh, err := os.Open(f)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(fh)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for n := 1; sc.Scan(); n++ {
			line := sc.Text()
			low := strings.ToLower(line)
			all := true
			for _, w := range words {
				if !strings.Contains(low, w) {
					all = false
					break
				}
			}
			if all {
				rel, _ := filepath.Rel(env.Root, f)
				hits = append(hits, fmt.Sprintf("%s:%d: %s", filepath.ToSlash(rel), n, strings.TrimSpace(line)[:min(300, len(strings.TrimSpace(line)))]))
				if len(hits) == 40 {
					fh.Close()
					return strings.Join(hits, "\n") + "\n(first 40 matches)", nil
				}
			}
		}
		fh.Close()
	}
	if len(hits) == 0 {
		return "no match", nil
	}
	return strings.Join(hits, "\n"), nil
}

// appStatus is the setup as the screens show it. The .env part is config.ReadEnvStatus: plain
// values and set / not set only (hard rule 3).
func appStatus(_ context.Context, env Env, _ map[string]any) (string, error) {
	out := map[string]any{}
	if env.EnvFile != "" {
		st, err := config.ReadEnvStatus(env.EnvFile)
		if err != nil {
			return "", err
		}
		set := map[string]bool{}
		for k, v := range st.Set {
			if k != "AI_API_KEY" {
				set[k] = v
			}
		}
		out["connection"] = map[string]any{
			"envFile": st.Path, "exists": st.Exists, "host": st.Host, "uat": st.UAT, "allowProduction": st.AllowProduction,
			"hotelId": st.HotelID, "enterpriseId": st.EnterpriseID, "scope": st.Scope, "credentialsSet": set, "problems": st.Problems,
		}
		out["aiApiKeySet"] = st.Set["AI_API_KEY"]
	}
	cat := map[string]any{"folder": env.CatalogueDir}
	if env.CatalogueDir == "" {
		cat["note"] = "no catalogue snapshot set: Load OC Codes on the Map step makes one"
	} else if newest := newestFile(env.CatalogueDir); !newest.IsZero() {
		cat["savedAt"] = newest.Format("2006-01-02 15:04")
	}
	out["folders"] = map[string]any{"mapping": env.MappingDir, "catalogue": cat, "store": env.StorePath, "exportFolder": env.ExportFolder}
	var runs []string
	if entries, err := os.ReadDir(env.RunsDir); err == nil {
		for _, e := range entries {
			if e.IsDir() && len(e.Name()) >= 8 && e.Name()[0] >= '0' && e.Name()[0] <= '9' {
				runs = append(runs, e.Name())
			}
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(runs)))
	out["latestRuns"] = runs[:min(5, len(runs))]
	return jsonText(out)
}

func newestFile(dir string) time.Time {
	var newest time.Time
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if info, err := e.Info(); err == nil && info.ModTime().After(newest) {
			newest = info.ModTime()
		}
	}
	return newest
}

// saveExtensions are the file types save_file writes: reports and data, nothing executable.
var saveExtensions = map[string]bool{".csv": true, ".md": true, ".txt": true, ".json": true, ".html": true}

// maxSave caps one saved file.
const maxSave = 5 << 20

// saveFile writes a file into the conversation's folder only: a plain name, an allowed type,
// never over an existing file, the content masked.
func saveFile(_ context.Context, env Env, in map[string]any) (string, error) {
	if env.OutDir == "" {
		return "", errors.New("saving files is not available here")
	}
	name := s(in, "name")
	if name != filepath.Base(name) || strings.ContainsAny(name, `\/:*?"<>|`) || strings.HasPrefix(name, ".") {
		return "", fmt.Errorf("%q: give a plain file name, no folder", name)
	}
	ext := strings.ToLower(filepath.Ext(name))
	if !saveExtensions[ext] {
		return "", fmt.Errorf("%q: only .csv, .md, .txt, .json and .html files can be saved", name)
	}
	content, _ := in["content"].(string)
	if len(content) > maxSave {
		return "", fmt.Errorf("the content is %d bytes; at most %d", len(content), maxSave)
	}
	if err := os.MkdirAll(env.OutDir, 0o755); err != nil {
		return "", err
	}
	base := strings.TrimSuffix(name, filepath.Ext(name))
	path := filepath.Join(env.OutDir, name)
	for n := 2; ; n++ {
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, fs.ErrExist) {
			path = filepath.Join(env.OutDir, fmt.Sprintf("%s-%d%s", base, n, ext))
			continue
		}
		if err != nil {
			return "", err
		}
		_, werr := f.WriteString(mask.Text(content))
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			return "", werr
		}
		return "saved: " + path, nil
	}
}

func dryRun(ctx context.Context, env Env, in map[string]any) (string, error) {
	return command(ctx, env, "post", "--dry-run", s(in, "folder"))
}
