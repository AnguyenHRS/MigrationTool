package ui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"oxi2ohip/internal/agent"
	"oxi2ohip/internal/agent/claudeapi"
	"oxi2ohip/internal/agent/cloudread"
	"oxi2ohip/internal/agent/localcli"
	"oxi2ohip/internal/agent/mask"
	"oxi2ohip/internal/agent/tools"
	"oxi2ohip/internal/cli"
	"oxi2ohip/internal/config"
	"oxi2ohip/internal/store"
)

// The AI assistant screen (phase 10a): a connection through the Claude API (AI_API_KEY in .env)
// or a Claude Code / Codex on this PC, and a chat whose tools only read (agent/tools).

// Providers of the AI assistant.
const (
	ProviderClaudeAPI  = "claude-api"
	ProviderClaudeCode = localcli.ClaudeCode
	ProviderCodex      = localcli.Codex
)

// AISettings is the chosen connection; saved with the app state (no secret in it).
type AISettings struct {
	Model     string `json:"model"` // "" = the provider's default
	Provider  string `json:"provider"`
	XMLAccess bool   `json:"xmlAccess"` // read_xml and propose_xml_change unlocked with the access code
	// XMLFullAccess (phase 37g): with XML access, the assistant sees and may change personal
	// fields (sent to the AI provider); cards never. Turned on by the user, off with XML access.
	XMLFullAccess bool `json:"xmlFullAccess"`
}

// AIStatus is what the screen shows about the connection. Fields are in sorted key order.
type AIStatus struct {
	Away bool             `json:"away"` // the conversation is in the other window (aihandoff.go)
	CLIs []localcli.Found `json:"clis"` // Claude Code / Codex found on this PC
	// CloudReads is what cloud_get may read (phase 10d): "uat", "production" (read only, Claude API
	// connection), "production-off" (production through Claude Code / Codex: refused), "" (no host).
	CloudReads    string `json:"cloudReads"`
	DefaultModel  string `json:"defaultModel"` // of the Claude API
	KeySet        bool   `json:"keySet"`       // AI_API_KEY has a value (never the value)
	Model         string `json:"model"`
	Provider      string `json:"provider"`
	Session       string `json:"session"` // the current conversation's folder name, "" before the first question
	XMLAccess     bool   `json:"xmlAccess"`
	XMLFullAccess bool   `json:"xmlFullAccess"`
}

type aiState struct {
	settings AISettings

	mu       sync.Mutex
	busy     bool
	cancel   context.CancelFunc
	provider agent.Provider
	session  string // runs/ai/<session>
	clis     []localcli.Found
	exe      string // the exe that serves MCP to a local CLI; "" = this exe (tests set the built app)

	// Handover between the panel and the assistant's own window (aihandoff.go).
	restore   json.RawMessage // a handed-over conversation, restored into the provider on the next question
	away      bool            // the conversation is in the other window
	startOpen bool            // open the panel at start (main.go)
	start     func(args ...string) error
	running   func(lockID string) bool
}

// ModeAssistant is the app started as the AI assistant's own window (`oxi2ohip-ui assistant`).
const ModeAssistant = "assistant"

// SetMode sets what the window shows: "" for the migration screens, ModeAssistant for the
// assistant only (main.go; a package function so Wails does not bind it, phase 20i).
func SetMode(a *App, m string) { a.mode = m }

// Mode tells the front end what to show.
func (a *App) Mode() string { return a.mode }

// AIStatus describes the connection; the CLIs are looked for once per app start.
func (a *App) AIStatus() (AIStatus, error) {
	if err := a.licensed(); err != nil {
		return AIStatus{}, err
	}
	a.ai.mu.Lock()
	if a.ai.clis == nil {
		a.ai.clis = localcli.Detect(context.Background())
		if a.ai.clis == nil {
			a.ai.clis = []localcli.Found{}
		}
	}
	st := AIStatus{Away: a.ai.away, CLIs: a.ai.clis, DefaultModel: claudeapi.DefaultModel, Model: a.ai.settings.Model, Provider: a.ai.settings.Provider, Session: a.ai.session, XMLAccess: a.ai.settings.XMLAccess,
		XMLFullAccess: a.ai.settings.XMLAccess && a.ai.settings.XMLFullAccess}
	a.ai.mu.Unlock()
	if st.Provider == "" {
		st.Provider = ProviderClaudeAPI
	}
	env, err := config.ReadEnvStatus(a.abs(a.paths.Env))
	if err != nil {
		return st, err
	}
	st.KeySet = env.Set["AI_API_KEY"]
	st.CloudReads = cloudReads(env.Host, st.Provider)
	return st, nil
}

// cloudReads says what the assistant may read in OPERA Cloud for a host and a connection: a
// production host only through the Claude API (decisions.md 2026-11-20, CLAUDE.md rule 10).
func cloudReads(host, provider string) string {
	switch {
	case host == "":
		return ""
	case config.IsUATHost(host):
		return "uat"
	case provider == ProviderClaudeAPI:
		return "production"
	}
	return "production-off"
}

// SetAI saves the connection and starts a new conversation.
func (a *App) SetAI(s AISettings) (AIStatus, error) {
	if err := a.licensed(); err != nil {
		return AIStatus{}, err
	}
	if !validProvider(s.Provider) {
		return AIStatus{}, fmt.Errorf("unknown AI provider %q", s.Provider)
	}
	s.Model = strings.TrimSpace(s.Model)
	a.mu.Lock()
	a.ai.mu.Lock()
	s.XMLAccess = a.ai.settings.XMLAccess         // changed only by AIUnlockXML
	s.XMLFullAccess = a.ai.settings.XMLFullAccess // changed only by AISetXMLFullAccess
	a.ai.settings = s
	a.ai.provider, a.ai.session, a.ai.restore = nil, "", nil
	a.ai.mu.Unlock()
	err := a.saveState()
	a.mu.Unlock()
	if err != nil {
		return AIStatus{}, err
	}
	return a.AIStatus()
}

// xmlAccessHash is the SHA-256 of the access code that unlocks XML access: the code itself is
// not in the source (tests set their own).
var xmlAccessHash = "384d74b4698c8fd15ffd6a4e25802d07b6957258ca550182388d0d8f03bf0a9a"

// AIUnlockXML sets XML access from a code: the right code turns on reading and changing the
// export XML files for the assistant; a wrong or empty one takes XML access away (it is never
// left on after a wrong code). Saved with the app state; a change starts a new conversation.
func (a *App) AIUnlockXML(code string) (AIStatus, error) {
	if err := a.licensed(); err != nil {
		return AIStatus{}, err
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(code)))
	right := subtle.ConstantTimeCompare([]byte(hex.EncodeToString(sum[:])), []byte(xmlAccessHash)) == 1
	st, err := a.setXMLAccess(right)
	if err == nil && !right {
		err = errors.New("wrong access code")
	}
	return st, err
}

// setXMLAccess turns the assistant's XML access on or off.
func (a *App) setXMLAccess(on bool) (AIStatus, error) {
	a.mu.Lock()
	a.ai.mu.Lock()
	a.ai.settings.XMLAccess = on
	if !on {
		a.ai.settings.XMLFullAccess = false // full access never outlives XML access
	}
	a.ai.provider, a.ai.session, a.ai.restore = nil, "", nil // the tool list changes: a new conversation
	a.ai.mu.Unlock()
	err := a.saveState()
	a.mu.Unlock()
	if err != nil {
		return AIStatus{}, err
	}
	return a.AIStatus()
}

// AISetXMLFullAccess turns full XML access on or off (phase 37g, decisions.md 2026-11-24): the
// assistant then sees and may propose changes to personal fields of the export (names, e-mails,
// addresses), which go to the AI provider; card data stays hidden and unchangeable. It needs XML
// access; a change starts a new conversation (the tools' view changes).
func (a *App) AISetXMLFullAccess(on bool) (AIStatus, error) {
	if err := a.licensed(); err != nil {
		return AIStatus{}, err
	}
	a.mu.Lock()
	a.ai.mu.Lock()
	if on && !a.ai.settings.XMLAccess {
		a.ai.mu.Unlock()
		a.mu.Unlock()
		return AIStatus{}, errors.New("full XML access needs XML access first")
	}
	a.ai.settings.XMLFullAccess = on
	a.ai.provider, a.ai.session, a.ai.restore = nil, "", nil
	a.ai.mu.Unlock()
	err := a.saveState()
	a.mu.Unlock()
	if err != nil {
		return AIStatus{}, err
	}
	return a.AIStatus()
}

// AINew forgets the conversation: the next question starts a new one (its folder stays).
func (a *App) AINew() {
	a.ai.mu.Lock()
	defer a.ai.mu.Unlock()
	a.ai.provider, a.ai.session, a.ai.restore = nil, "", nil
}

// AIStop cancels the question being answered.
func (a *App) AIStop() {
	a.ai.mu.Lock()
	defer a.ai.mu.Unlock()
	if a.ai.cancel != nil {
		a.ai.cancel()
	}
}

// toolEnv is the agent tools' view of the current paths.
func (a *App) toolEnv() tools.Env {
	a.mu.Lock()
	p, export := a.paths, a.exportFolder
	a.mu.Unlock()
	a.ai.mu.Lock()
	xmlAccess := a.ai.settings.XMLAccess
	xmlFull := xmlAccess && a.ai.settings.XMLFullAccess
	a.ai.mu.Unlock()
	global := a.globalArgs(p)
	run := a.run
	return tools.Env{
		Root: a.root, MappingDir: a.abs(p.Mapping), CatalogueDir: a.abs(p.Catalogue), RunsDir: store.RunsDir(a.abs(p.Store)),
		EnvFile: a.abs(p.Env), StorePath: a.abs(p.Store), ExportFolder: a.abs(export), XMLAccess: xmlAccess, XMLFullAccess: xmlFull,
		Run: func(ctx context.Context, args []string) ([]byte, string, int) {
			if err := a.hotelGuard(); err != nil {
				return nil, err.Error(), cli.ExitError
			}
			var out, errb bytes.Buffer
			code := run(ctx, append(append([]string{}, global...), args...), &out, &errb)
			return out.Bytes(), errb.String(), code
		},
	}
}

// newProvider builds the chosen connection for a new conversation in dir.
func (a *App) newProvider(s AISettings, clis []localcli.Found, dir string) (agent.Provider, error) {
	// The assistant's tools run commands of this hotel: a .env that does not fit it stops them.
	if err := a.hotelGuard(); err != nil {
		return nil, err
	}
	env := a.toolEnv()
	env.OutDir = dir // save_file writes into the conversation's folder only
	a.mu.Lock()
	paths := a.paths
	a.mu.Unlock()
	switch s.Provider {
	case ProviderClaudeAPI, "":
		key, err := config.AIAPIKey(a.abs(paths.Env))
		if err != nil {
			return nil, err
		}
		if key.IsEmpty() {
			return nil, errors.New("no AI_API_KEY in .env: enter it on the AI assistant screen, or connect through Claude Code on this PC")
		}
		// Phase 10d: OPERA Cloud reads, production included, through this connection only.
		env.Cloud = cloudread.New(cloudread.Options{EnvFile: env.EnvFile, AllowProduction: true, Guard: a.hotelGuard, LogDir: dir})
		return claudeapi.New(key.Reveal(), s.Model, env), nil
	}
	var found *localcli.Found
	for _, f := range clis {
		if f.Kind == s.Provider {
			found = &f
		}
	}
	if found == nil {
		return nil, fmt.Errorf("%s was not found on this PC", s.Provider)
	}
	exe := a.ai.exe
	if exe == "" {
		var err error
		if exe, err = os.Executable(); err != nil {
			return nil, err
		}
	}
	server := append([]string{exe, "mcp"}, a.globalArgs(paths)...)
	if env.ExportFolder != "" {
		server = append(server, "--export", env.ExportFolder)
	}
	server = append(server, "--out", dir)
	if env.XMLAccess {
		server = append(server, "--xml-access")
	}
	if env.XMLFullAccess {
		server = append(server, "--xml-full")
	}
	// The CLI works in a folder outside the tool's folder: started inside it, Claude Code would
	// also load the repository's developer instructions (CLAUDE.md) and answer as a developer.
	// Its transcripts stay in runs/ai.
	cliDir := filepath.Join(os.TempDir(), "oxi2ohip-ai", filepath.Base(dir))
	if cache, err := os.UserCacheDir(); err == nil {
		cliDir = filepath.Join(cache, "oxi2ohip-ai", filepath.Base(dir))
	}
	return &localcli.Client{Kind: found.Kind, Exe: found.Path, Server: server, Dir: cliDir, Model: s.Model,
		ServerErr: filepath.Join(dir, "mcp-error.txt")}, nil
}

// AIAsk sends a question to the assistant. Its steps arrive as "ai" events (agent.Event) and
// are kept, masked, in runs/ai/<session>/transcript.jsonl; it returns when the answer is done.
func (a *App) AIAsk(prompt string) error {
	if err := a.licensed(); err != nil {
		return err
	}
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return errors.New("empty question")
	}
	if _, err := a.AIStatus(); err != nil { // finds the CLIs on first use
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.ai.mu.Lock()
	if a.ai.busy {
		a.ai.mu.Unlock()
		cancel()
		return errors.New("the assistant is still answering")
	}
	if a.ai.away {
		a.ai.mu.Unlock()
		cancel()
		return errors.New("the assistant is open in its own window: ask there, or bring it back here")
	}
	a.ai.busy, a.ai.cancel = true, cancel
	provider, session, settings, clis, restore := a.ai.provider, a.ai.session, a.ai.settings, a.ai.clis, a.ai.restore
	a.ai.mu.Unlock()
	defer func() {
		cancel()
		a.ai.mu.Lock()
		a.ai.busy, a.ai.cancel = false, nil
		a.ai.mu.Unlock()
	}()
	if provider == nil {
		// Built without a lock held: it reads the app's paths (the app lock). A conversation handed
		// over from the other window goes on in its own folder, from its saved state.
		if session == "" {
			session = time.Now().Format("20060102-150405")
		}
		p, err := a.newProvider(settings, clis, filepath.Join(a.aiDir(), session))
		if err != nil {
			return err
		}
		if hp, ok := p.(agent.Handoff); ok && restore != nil {
			if err := hp.Restore(restore); err != nil {
				return err
			}
		}
		provider = p
		a.ai.mu.Lock()
		a.ai.provider, a.ai.session, a.ai.restore = p, session, nil
		a.ai.mu.Unlock()
	}

	log := a.transcript(session)
	log(map[string]any{"kind": "question", "text": mask.Text(prompt)})
	emit := func(e agent.Event) {
		a.Emit("ai", e)
		log(e)
	}
	err := provider.Ask(ctx, prompt, emit)
	if err != nil {
		emit(agent.Event{Kind: agent.KindError, Text: mask.Text(err.Error())})
	}
	emit(agent.Event{Kind: agent.KindDone})
	return nil
}

// aiDir is runs/ai next to the job store.
func (a *App) aiDir() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return filepath.Join(a.runsDir(), "ai")
}

// transcript appends to runs/ai/<session>/transcript.jsonl; a write failure loses only the log.
func (a *App) transcript(session string) func(v any) {
	dir := filepath.Join(a.aiDir(), session)
	os.MkdirAll(dir, 0o755)
	path := filepath.Join(dir, "transcript.jsonl")
	return func(v any) {
		b, err := json.Marshal(map[string]any{"at": time.Now().Format(time.RFC3339), "event": v})
		if err != nil {
			return
		}
		if f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
			f.Write(append(b, '\n'))
			f.Close()
		}
	}
}

// AIFiles lists the files the assistant saved in the current conversation (newest first).
func (a *App) AIFiles() ([]string, error) {
	if err := a.licensed(); err != nil {
		return nil, err
	}
	a.ai.mu.Lock()
	session := a.ai.session
	a.ai.mu.Unlock()
	out := []string{}
	if session == "" {
		return out, nil
	}
	entries, err := os.ReadDir(filepath.Join(a.aiDir(), session))
	if err != nil {
		return out, nil
	}
	for _, e := range entries {
		if n := e.Name(); !e.IsDir() && n != "transcript.jsonl" && n != "mcp.json" && n != "mcp-error.txt" {
			out = append(out, n)
		}
	}
	return out, nil
}

// AIOpenFile shows a saved file in Explorer (selected), from the current conversation's folder.
func (a *App) AIOpenFile(name string) error {
	if err := a.licensed(); err != nil {
		return err
	}
	a.ai.mu.Lock()
	session := a.ai.session
	a.ai.mu.Unlock()
	if session == "" || name != filepath.Base(name) {
		return errors.New("no such file")
	}
	path := filepath.Join(a.aiDir(), session, name)
	if !fileExists(path) {
		return errors.New("no such file: " + name)
	}
	return exec.Command("explorer", "/select,", path).Start()
}

// AIProposals lists the assistant's mapping suggestions for the current mapping folder.
func (a *App) AIProposals() ([]tools.Proposal, error) {
	if err := a.licensed(); err != nil {
		return nil, err
	}
	env := a.toolEnv()
	return tools.LoadProposals(env.RunsDir, env.MappingDir)
}

// AIRemoveProposals drops suggestions of a mapping file once they are accepted into the draft
// or rejected.
func (a *App) AIRemoveProposals(file string, v5 []string) ([]tools.Proposal, error) {
	if err := a.licensed(); err != nil {
		return nil, err
	}
	env := a.toolEnv()
	if err := tools.RemoveProposals(env.RunsDir, env.MappingDir, file, v5); err != nil {
		return nil, err
	}
	return tools.LoadProposals(env.RunsDir, env.MappingDir)
}

// AIXMLChanges lists the export-file changes the assistant proposed (phase 10c).
func (a *App) AIXMLChanges() ([]tools.XMLChange, error) {
	if err := a.licensed(); err != nil {
		return nil, err
	}
	return tools.LoadXMLChanges(a.toolEnv().RunsDir)
}

// AIApplyXMLChange applies a proposed change the user accepted: the app checks it again, copies
// the original to Backup\ and changes only that value. It returns the backup's path; the change
// is logged in the conversation's transcript.
func (a *App) AIApplyXMLChange(id string) (string, error) {
	if err := a.licensed(); err != nil {
		return "", err
	}
	c, backup, err := tools.ApplyXMLChange(a.toolEnv().RunsDir, id)
	if err != nil {
		return "", err
	}
	a.ai.mu.Lock()
	session := a.ai.session
	a.ai.mu.Unlock()
	if session != "" {
		a.transcript(session)(map[string]any{"kind": "xml_change_applied", "file": c.File, "path": c.Path, "from": c.From, "to": c.To, "reason": c.Reason, "backup": backup})
	}
	return backup, nil
}

// AIRejectXMLChange drops a proposed change.
func (a *App) AIRejectXMLChange(id string) error {
	if err := a.licensed(); err != nil {
		return err
	}
	return tools.RemoveXMLChange(a.toolEnv().RunsDir, id)
}
