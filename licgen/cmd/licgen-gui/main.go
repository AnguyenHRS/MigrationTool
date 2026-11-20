// Command licgen-gui is the window of the licence generator (phase 30b): the same issuer as
// the licgen CLI, so both make the same code for the same input. Build it with build.ps1
// (plain Go build with the Wails tags; the page is plain HTML, no npm step).
package main

import (
	"context"
	"embed"
	"encoding/hex"
	"io/fs"
	"log"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"

	"oxi2ohip/internal/license"
	"oxi2ohip/licgen/issuer"
)

//go:embed page
var page embed.FS

// App is bound to the page as window.go.main.App.
type App struct {
	ctx context.Context
	dir string
}

// Info describes the key folder for the page header.
type Info struct {
	Dir       string `json:"dir"`
	HasKey    bool   `json:"hasKey"`
	PublicKey string `json:"publicKey"`
	AppKey    string `json:"appKey"` // match, none, other (issuer.AppKey)
	Today     string `json:"today"`
}

func (a *App) Info() Info {
	in := Info{Dir: a.dir, AppKey: issuer.AppKey(a.dir), Today: time.Now().Format(license.DateFormat)}
	if pub, err := issuer.PublicKey(a.dir); err == nil {
		in.HasKey = true
		in.PublicKey = hex.EncodeToString(pub)
	}
	return in
}

// Issue signs a licence and logs it.
func (a *App) Issue(r issuer.Request) (issuer.Issued, error) {
	return issuer.Issue(a.dir, r, time.Now())
}

// List is the log, newest first.
func (a *App) List() ([]issuer.Issued, error) {
	rows, err := issuer.List(a.dir)
	for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
		rows[i], rows[j] = rows[j], rows[i]
	}
	return rows, err
}

// Verify shows what a code grants.
func (a *App) Verify(code string) (license.Licence, error) {
	return issuer.Verify(a.dir, code)
}

func main() {
	dir, err := issuer.DefaultDir()
	if err != nil {
		log.Fatal(err)
	}
	assets, err := fs.Sub(page, "page")
	if err != nil {
		log.Fatal(err)
	}
	app := &App{dir: dir}
	err = wails.Run(&options.App{
		Title:            "V5OC Licence Generator",
		Width:            980,
		Height:           760,
		MinWidth:         720,
		MinHeight:        560,
		AssetServer:      &assetserver.Options{Assets: assets},
		BackgroundColour: &options.RGBA{R: 248, G: 248, B: 246, A: 255},
		OnStartup:        func(ctx context.Context) { app.ctx = ctx },
		Bind:             []interface{}{app},
	})
	if err != nil {
		log.Fatal(err)
	}
}
