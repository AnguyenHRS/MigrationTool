// Command oxi2ohip-ui is the desktop app, shown as V5OC (phase 9; menu of phase 16a): Connection,
// the migration screens (Validate XML, Mapping, Validate with mapping, Post) and the Utilities
// tab (CSV tools), over the same commands as the oxi2ohip CLI. Build it with `wails build` (see
// build.ps1); the CLI is cmd/oxi2ohip.
package main

import (
	"bytes"
	"context"
	"embed"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/logger"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"oxi2ohip/internal/agent/mask"
	"oxi2ohip/internal/cli"
	"oxi2ohip/internal/fsutil"
	"oxi2ohip/internal/ui"
)

// The built front end (frontend/dist, made by `npm run build`); the folder holds a .gitkeep so
// `go build ./...` works before the first front-end build.
//
//go:embed all:frontend/dist
var assets embed.FS

func main() {
	// `oxi2ohip-ui mcp`: the exe also serves the AI agent tools over MCP on stdio, so a Claude Code
	// or Codex on this PC can use them without a separate CLI (phase 10). No window is opened.
	if len(os.Args) > 1 && os.Args[1] == "mcp" {
		// The CLI starts it from its own work folder (outside the tool's folder): the tool's folder
		// is found from there, else from this exe's place (go/build/bin or the install folder).
		if wd, err := os.Getwd(); err == nil {
			root := ui.FindRoot(wd)
			if exe, err := os.Executable(); err == nil && root == wd {
				root = ui.FindRoot(filepath.Dir(exe))
			}
			os.Chdir(root)
		}
		os.Exit(serveMCP(os.Args[1:]))
	}
	// Paths in the app are relative to the working folder: the start folder, or the repository
	// when the exe is started from go/build/bin. The process itself stays where it started
	// (`wails build` runs it to make the bindings and reads wails.json from there); every path
	// the app hands to a command is absolute.
	start, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if exe, err := os.Executable(); err == nil && ui.FindRoot(start) == start {
		start = filepath.Dir(exe)
	}
	root := ui.FindRoot(start)
	app := ui.New(root)
	// Hotel workspaces (phase 20b): the first start copies the current setup into
	// hotels/HRSSG-UAT; every start then works on the selected hotel's folder. Done before the
	// AI handover below, which reads the selected hotel's runs/ai.
	if !bindingsBuild {
		if err := ui.SetupHotels(app); err != nil {
			log.Printf("hotel workspaces: %v", err)
		}
	}

	// `oxi2ohip-ui assistant`: the AI assistant in a window of its own (phase 10), started by the
	// main window's expand button. Wails v2 has one window per process, so it is a second process
	// with its own single-instance lock and WebView2 data folder (sharing one stops a window from
	// opening); it shares the saved settings with the main window.
	// The conversation moves between the two windows (internal/ui/aihandoff.go): `assistant` with
	// a handoff file continues it there; `dock` hands it back to the main window.
	assistant := len(os.Args) > 1 && os.Args[1] == ui.ModeAssistant
	title, width, height, minWidth, minHeight, lockID := "V5OC", 1320, 860, 960, 640, ui.MainLockID
	var winOpts *windows.Options
	if assistant {
		ui.SetMode(app, ui.ModeAssistant)
		title, width, height, minWidth, minHeight, lockID = "V5OC - AI assistant", 560, 820, 380, 420, ui.AssistantLockID
		if dir, err := os.UserCacheDir(); err == nil {
			winOpts = &windows.Options{WebviewUserDataPath: filepath.Join(dir, "oxi2ohip-ui-assistant")}
		}
	}
	// A window that starts takes a conversation handed to it (the other window may have closed
	// before it could signal); `dock` without `quiet` opens the panel with it.
	if ok, err := ui.TakeOver(app); ok {
		ui.SetAIStartOpen(app, hasArg(os.Args[1:], ui.ArgDock) && !hasArg(os.Args[1:], ui.ArgDockQuiet))
	} else if err != nil {
		log.Printf("handed-over conversation: %v", err)
	}

	// A double-clicked app has no console: its errors (WebView2 included) go to a log file, so a
	// window that closes at once can be explained. The log holds no request data or secrets.
	logPath := startLog(root)
	defer func() {
		if r := recover(); r != nil {
			log.Printf("crash: %v\n%s", r, debug.Stack())
			os.Exit(2)
		}
	}()

	var appCtx context.Context
	err = wails.Run(&options.App{
		Title:       title,
		Width:       width,
		Height:      height,
		MinWidth:    minWidth,
		MinHeight:   minHeight,
		Windows:     winOpts,
		AssetServer: &assetserver.Options{Assets: assets},
		// Cut / Copy / Paste with the mouse in every field (off by default in a release build).
		EnableDefaultContextMenu: true,
		Logger:                   logger.NewFileLogger(logPath),
		// One app at a time: a second start brings the open window forward instead of competing
		// for the same WebView2 data folder (which stopped the window from opening).
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId: lockID,
			OnSecondInstanceLaunch: func(d options.SecondInstanceData) {
				if appCtx == nil {
					return
				}
				quiet := hasArg(d.Args, ui.ArgDockQuiet)
				if assistant && hasArg(d.Args, ui.ArgDock) {
					// The main window asks for the conversation back.
					if err := app.AIDock(false); err != nil {
						runtime.EventsEmit(appCtx, "ai-message", err.Error())
					} else {
						runtime.Quit(appCtx)
						return
					}
				} else if ok, err := ui.TakeOver(app); ok || err != nil {
					runtime.EventsEmit(appCtx, "ai-handoff", !quiet)
				}
				if !quiet {
					runtime.WindowUnminimise(appCtx)
					runtime.WindowShow(appCtx)
				}
			},
		},
		// Closing the assistant's own window hands its conversation back to the main window.
		// Closing during a post is held and asked about (phase 32b, ui.BeforeClose).
		OnBeforeClose: func(context.Context) bool {
			if ui.BeforeClose(app) {
				return true
			}
			if assistant {
				ui.DockOnClose(app)
			}
			return false
		},
		OnStartup: func(ctx context.Context) {
			appCtx = ctx
			ui.RecoverAtStart(app) // a post killed with the app is summed up first (phase 32d)
			app.Emit = func(event string, data any) { runtime.EventsEmit(ctx, event, data) }
			app.Quit = func() { runtime.Quit(ctx) }
			app.PickFolder = func(title, start string) (string, error) {
				return runtime.OpenDirectoryDialog(ctx, runtime.OpenDialogOptions{Title: title, DefaultDirectory: start})
			}
			excel := []runtime.FileFilter{{DisplayName: "Excel workbook (*.xlsm, *.xlsx)", Pattern: "*.xlsm;*.xlsx"}}
			csvSave := []runtime.FileFilter{{DisplayName: "CSV file (*.csv)", Pattern: "*.csv"}}
			app.PickSaveFile = func(title, dir, name, kind string) (string, error) {
				filters := excel
				if kind == "csv" {
					filters = csvSave
				}
				return runtime.SaveFileDialog(ctx, runtime.SaveDialogOptions{Title: title, DefaultDirectory: dir, DefaultFilename: name, Filters: filters})
			}
			oldDB := []runtime.FileFilter{{DisplayName: "Old tool database (*.db)", Pattern: "*.db"}}
			csv := []runtime.FileFilter{{DisplayName: "CSV export (*.csv)", Pattern: "*.csv"}}
			report := []runtime.FileFilter{{DisplayName: "V5 report (*.pdf)", Pattern: "*.pdf"}}
			// The Room Status report as delimited data, for room status and OO/OS (phase 20e).
			roomReport := []runtime.FileFilter{{DisplayName: "V5 Room Status report (*.txt)", Pattern: "*.txt"}}
			// The V5 future reservations extract of reservation tracking (phase 20f).
			extract := []runtime.FileFilter{{DisplayName: "V5 future reservations extract (*.xlsx, *.csv)", Pattern: "*.xlsx;*.csv"}}
			// The V5 availability report saved as delimited data (phase 20g1).
			avail := []runtime.FileFilter{{DisplayName: "V5 availability report (*.txt)", Pattern: "*.txt"}}
			app.PickOpenFile = func(title, dir, kind string) (string, error) {
				filters := excel
				switch kind {
				case "db":
					filters = oldDB
				case "csv":
					filters = csv
				case "pdf":
					filters = report
				case "txt":
					filters = roomReport
				case "extract":
					filters = extract
				case "avail":
					filters = avail
				}
				return runtime.OpenFileDialog(ctx, runtime.OpenDialogOptions{Title: title, DefaultDirectory: dir, Filters: filters})
			}
		},
		Bind: []any{app},
	})
	if err != nil {
		log.Printf("stopped: %v", err)
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
}

func hasArg(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}

const (
	logMaxBytes = 10 << 20
	logKeep     = 5
)

// startLog sends the standard logger to runs/oxi2ohip-ui.log under the working folder (the
// temp folder when there is no runs folder) and returns the path.
func startLog(root string) string {
	dir := filepath.Join(root, "runs")
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		dir = os.TempDir()
	}
	path := filepath.Join(dir, "oxi2ohip-ui.log")
	// Over 10 MB the log becomes oxi2ohip-ui.log.1 and so on; five files are kept (phase 32e).
	// It runs before the file is opened, so the rename works on Windows.
	fsutil.RotateLog(path, logMaxBytes, logKeep)
	if f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
		log.SetOutput(f)
		os.Stderr = f
		// A crash on any goroutine (which recover in main cannot catch) still reaches the log.
		debug.SetCrashOutput(f, debug.CrashOptions{})
		log.Printf("start %s, working folder %s", time.Now().Format(time.RFC3339), root)
	}
	return path
}

// serveMCP runs `mcp ...` and, when it stops with an error, also writes what it printed to
// mcp-error.txt in its --out folder (masked): Claude Code reports only "Connection closed", and
// the app shows this file's reason in the chat instead (localcli).
func serveMCP(args []string) int {
	var errb bytes.Buffer
	code := cli.Run(context.Background(), args, os.Stdout, io.MultiWriter(os.Stderr, &errb))
	if out := flagValue(args, "out"); code != cli.ExitOK && out != "" {
		os.WriteFile(filepath.Join(out, "mcp-error.txt"), []byte(mask.Text(errb.String())), 0o644)
	}
	return code
}

// flagValue is the value of -name/--name in args ("" if absent).
func flagValue(args []string, name string) string {
	for i, a := range args {
		n, v, has := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if !strings.HasPrefix(a, "-") || n != name {
			continue
		}
		if has {
			return v
		}
		if i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}
