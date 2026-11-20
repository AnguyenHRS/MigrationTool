package ui

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"oxi2ohip/internal/agent"
	"oxi2ohip/internal/agent/mask"
)

// The AI assistant moves between the main window's side panel and a window of its own. Wails v2
// has one window per process, so that window is a second process: the conversation goes over
// in runs/ai/handoff.json, which the other process reads and deletes at once. Only one window
// holds the conversation at a time; the other shows that it is away.

// Single-instance lock IDs of the two windows (main.go); a running window is found by its lock.
const (
	MainLockID      = "hrs-oxi2ohip-ui"
	AssistantLockID = "hrs-oxi2ohip-ui-assistant"
)

// Arguments the windows start each other with. A start while that window is open reaches it as
// a second-instance message (main.go) and the new process exits.
const (
	ArgDock      = "dock"  // the main window: take the conversation back
	ArgDockQuiet = "quiet" // after ArgDock: do not open the panel or bring the window forward
)

// aiHandoff is the conversation on its way to the other window. Fields are in sorted key order.
type aiHandoff struct {
	For      string          `json:"for"`             // "" (the main window) or ModeAssistant
	Session  string          `json:"session"`         // runs/ai/<session>; "" = no conversation yet
	Settings AISettings      `json:"settings"`        // the connection it was held with
	State    json.RawMessage `json:"state,omitempty"` // agent.Handoff state
}

// ChatEntry is one message of the chat as the assistant panel shows it, rebuilt from the
// conversation's transcript. Fields are in sorted key order.
type ChatEntry struct {
	Error string        `json:"error,omitempty"`
	Role  string        `json:"role"` // user, assistant
	Steps []agent.Event `json:"steps"`
	Text  string        `json:"text"`
}

func (a *App) handoffPath() string { return filepath.Join(a.aiDir(), "handoff.json") }

// startSelf starts this exe with args (tests replace it).
func (a *App) startSelf(args ...string) error {
	if a.ai.start != nil {
		return a.ai.start(args...)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = a.root
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait() // reap it when that window closes
	return nil
}

// windowOpen tells whether the window with that lock ID is open (tests replace it).
func (a *App) windowOpen(lockID string) bool {
	if a.ai.running != nil {
		return a.ai.running(lockID)
	}
	return InstanceRunning(lockID)
}

// handOff writes the conversation for the other window and lets go of it here. It is refused
// while an answer is being written.
func (a *App) handOff(to string) error {
	a.ai.mu.Lock()
	defer a.ai.mu.Unlock()
	if a.ai.busy {
		return errors.New("the assistant is still answering: wait for the answer or press Stop first")
	}
	h := aiHandoff{For: to, Session: a.ai.session, Settings: a.ai.settings, State: a.ai.restore}
	if hp, ok := a.ai.provider.(agent.Handoff); ok {
		st, err := hp.State()
		if err != nil {
			return err
		}
		h.State = st
	}
	// Tool results are masked already; a card number typed into a question is masked here, so
	// none reaches the disk (hard rule 2). Only the conversation's text values: the session's
	// folder name (a date and time) can pass the card-number check too.
	if len(h.State) > 0 {
		st, err := maskJSON(h.State)
		if err != nil {
			return err
		}
		h.State = st
	}
	b, err := json.Marshal(h)
	if err != nil {
		return err
	}
	dir := a.aiDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// The file lives only until the other window reads it.
	if err := os.WriteFile(filepath.Join(dir, "handoff.json"), b, 0o600); err != nil {
		return fmt.Errorf("handing the conversation over: %w", err)
	}
	a.ai.provider, a.ai.session, a.ai.restore = nil, "", nil
	a.ai.away = true
	return nil
}

// takeBack undoes handOff when the other window could not be started.
func (a *App) takeBack() { a.takeOver(true) }

// AIPopOut moves the conversation to the assistant's own window (the ⤢ button of the panel).
func (a *App) AIPopOut() error {
	if err := a.licensed(); err != nil {
		return err
	}
	if err := a.handOff(ModeAssistant); err != nil {
		return err
	}
	if err := a.startSelf(ModeAssistant); err != nil {
		a.takeBack()
		return fmt.Errorf("opening the assistant window: %w", err)
	}
	return nil
}

// AIDock moves the conversation from the assistant's own window back to the main window's
// panel (quiet: the window was closed, so the panel stays closed). When the main window is not
// open, the conversation waits in the handoff file for its next start; only the ⤓ button opens it.
func (a *App) AIDock(quiet bool) error {
	if err := a.licensed(); err != nil {
		return err
	}
	if err := a.handOff(""); err != nil {
		return err
	}
	if quiet && !a.windowOpen(MainLockID) {
		return nil
	}
	args := []string{ArgDock}
	if quiet {
		args = append(args, ArgDockQuiet)
	}
	if err := a.startSelf(args...); err != nil {
		a.takeBack()
		return fmt.Errorf("opening the main window: %w", err)
	}
	return nil
}

// DockOnClose hands the conversation back when the assistant's own window is closed (main.go,
// OnBeforeClose): an answer being written is stopped first. Nothing to do after the ⤓ button.
// A package function so Wails does not bind it (phase 20i).
func DockOnClose(a *App) {
	a.ai.mu.Lock()
	away := a.ai.away
	a.ai.mu.Unlock()
	if a.mode != ModeAssistant || away {
		return
	}
	a.AIStop()
	for i := 0; i < 50; i++ {
		a.ai.mu.Lock()
		busy := a.ai.busy
		a.ai.mu.Unlock()
		if !busy {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err := a.AIDock(true); err != nil {
		log.Printf("assistant window closed: %v", err)
	}
}

// SetAIStartOpen is set by main.go when the window starts to take a conversation back with the
// panel open (the ⤓ button while the main window was closed). A package function so Wails does
// not bind it (phase 20i).
func SetAIStartOpen(a *App, open bool) {
	a.ai.mu.Lock()
	defer a.ai.mu.Unlock()
	a.ai.startOpen = open
}

// AIStartOpen tells the front end to open the assistant panel at start.
func (a *App) AIStartOpen() bool {
	a.ai.mu.Lock()
	defer a.ai.mu.Unlock()
	return a.ai.startOpen
}

// AIReclaim brings the conversation back to the main window's panel while it is away: from the
// handoff file when the assistant window was closed, else by asking that window to dock (the
// conversation then arrives as an "ai-handoff" event). It returns "back", "asked" or, when the
// assistant window is gone without handing anything back, "new" (a new conversation).
func (a *App) AIReclaim() (string, error) {
	if err := a.licensed(); err != nil {
		return "", err
	}
	if ok, err := a.takeOver(false); err != nil || ok {
		return "back", err
	}
	if a.windowOpen(AssistantLockID) {
		return "asked", a.startSelf(ModeAssistant, ArgDock)
	}
	a.ai.mu.Lock()
	a.ai.away = false
	a.ai.mu.Unlock()
	return "new", nil
}

// TakeOver takes the conversation from the handoff file when it is meant for this window (main.go:
// at start, and when the other window says it handed it over). A package function so Wails
// does not bind it (phase 20i).
func TakeOver(a *App) (bool, error) { return a.takeOver(false) }

// takeOver takes the conversation from the handoff file when it is meant for this window; mine
// also takes one meant for the other window (a handover that did not get there). The provider is
// built on the next question, from the saved state.
func (a *App) takeOver(mine bool) (bool, error) {
	path := a.handoffPath()
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var h aiHandoff
	if err := json.Unmarshal(b, &h); err != nil {
		os.Remove(path)
		return false, fmt.Errorf("reading the handed-over conversation: %w", err)
	}
	if h.For != a.mode && !mine {
		return false, nil
	}
	os.Remove(path)
	if !validProvider(h.Settings.Provider) {
		h.Settings.Provider = ProviderClaudeAPI
	}
	a.ai.mu.Lock()
	defer a.ai.mu.Unlock()
	a.ai.settings = h.Settings // as saved by the other window; this one may have read older ones
	a.ai.provider, a.ai.session, a.ai.restore = nil, h.Session, h.State
	a.ai.away = false
	return true, nil
}

// AIChat is the current conversation's chat, from its transcript (masked as it was logged).
func (a *App) AIChat() ([]ChatEntry, error) {
	if err := a.licensed(); err != nil {
		return nil, err
	}
	a.ai.mu.Lock()
	session := a.ai.session
	a.ai.mu.Unlock()
	out := []ChatEntry{}
	if session == "" {
		return out, nil
	}
	f, err := os.Open(filepath.Join(a.aiDir(), session, "transcript.jsonl"))
	if err != nil {
		return out, nil
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		var line struct {
			Event agent.Event `json:"event"`
		}
		if json.Unmarshal(sc.Bytes(), &line) != nil {
			continue
		}
		e := line.Event
		if e.Kind == "question" {
			out = append(out, ChatEntry{Role: "user", Text: e.Text, Steps: []agent.Event{}}, ChatEntry{Role: "assistant", Steps: []agent.Event{}})
			continue
		}
		if len(out) == 0 {
			continue
		}
		last := &out[len(out)-1]
		switch e.Kind {
		case agent.KindText:
			last.Text += e.Text
		case agent.KindToolCall, agent.KindToolResult:
			last.Steps = append(last.Steps, e)
		case agent.KindError:
			last.Error = e.Text
		}
	}
	return out, nil
}

// maskJSON masks every string value of a JSON document (mask.Text) and keeps its structure:
// masking the raw text could turn a long JSON number into invalid JSON.
func maskJSON(raw json.RawMessage) (json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber() // numbers stay exactly as they were
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("reading the conversation: %w", err)
	}
	var walk func(any) any
	walk = func(v any) any {
		switch t := v.(type) {
		case string:
			return mask.Text(t)
		case []any:
			for i := range t {
				t[i] = walk(t[i])
			}
		case map[string]any:
			for k := range t {
				t[k] = walk(t[k])
			}
		}
		return v
	}
	return json.Marshal(walk(v))
}

func validProvider(p string) bool {
	switch p {
	case ProviderClaudeAPI, ProviderClaudeCode, ProviderCodex:
		return true
	}
	return false
}
