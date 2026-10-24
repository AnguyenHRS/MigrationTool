// Command oxi2ohip-ui is the desktop app (phase 9): the five screens of the migration
// (Connection, Validate XML, Mapping, Validate with mapping, Post) over the same commands as the
// oxi2ohip CLI. Build it with `wails build` (see build.ps1); the CLI is cmd/oxi2ohip.
package main

import (
	"context"
	"embed"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/logger"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"oxi2ohip/internal/cli"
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
		os.Exit(cli.Run(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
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

	// `oxi2ohip-ui assistant`: the AI assistant in a window of its own (phase 10), started by the
	// main window's expand button. Wails v2 has one window per process, so it is a second process
	// with its own single-instance lock and WebView2 data folder (sharing one stops a window from
	// opening); it shares the saved settings with the main window.
	assistant := len(os.Args) > 1 && os.Args[1] == "assistant"
	title, width, height, minWidth, minHeight, lockID := "oxi2ohip", 1320, 860, 960, 640, "hrs-oxi2ohip-ui"
	var winOpts *windows.Options
	if assistant {
		app.SetMode(ui.ModeAssistant)
		title, width, height, minWidth, minHeight, lockID = "oxi2ohip - AI assistant", 560, 820, 380, 420, "hrs-oxi2ohip-ui-assistant"
		if dir, err := os.UserCacheDir(); err == nil {
			winOpts = &windows.Options{WebviewUserDataPath: filepath.Join(dir, "oxi2ohip-ui-assistant")}
		}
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
			OnSecondInstanceLaunch: func(options.SecondInstanceData) {
				if appCtx != nil {
					runtime.WindowUnminimise(appCtx)
					runtime.WindowShow(appCtx)
				}
			},
		},
		OnStartup: func(ctx context.Context) {
			appCtx = ctx
			app.Emit = func(event string, data any) { runtime.EventsEmit(ctx, event, data) }
			app.PickFolder = func(title, start string) (string, error) {
				return runtime.OpenDirectoryDialog(ctx, runtime.OpenDialogOptions{Title: title, DefaultDirectory: start})
			}
			excel := []runtime.FileFilter{{DisplayName: "Excel workbook (*.xlsm, *.xlsx)", Pattern: "*.xlsm;*.xlsx"}}
			app.PickSaveFile = func(title, dir, name string) (string, error) {
				return runtime.SaveFileDialog(ctx, runtime.SaveDialogOptions{Title: title, DefaultDirectory: dir, DefaultFilename: name, Filters: excel})
			}
			oldDB := []runtime.FileFilter{{DisplayName: "Old tool database (*.db)", Pattern: "*.db"}}
			app.PickOpenFile = func(title, dir, kind string) (string, error) {
				filters := excel
				if kind == "db" {
					filters = oldDB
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

// startLog sends the standard logger to runs/oxi2ohip-ui.log under the working folder (the
// temp folder when there is no runs folder) and returns the path.
func startLog(root string) string {
	dir := filepath.Join(root, "runs")
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		dir = os.TempDir()
	}
	path := filepath.Join(dir, "oxi2ohip-ui.log")
	if f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
		log.SetOutput(f)
		os.Stderr = f
		// A crash on any goroutine (which recover in main cannot catch) still reaches the log.
		debug.SetCrashOutput(f, debug.CrashOptions{})
		log.Printf("start %s, working folder %s", time.Now().Format(time.RFC3339), root)
	}
	return path
}
