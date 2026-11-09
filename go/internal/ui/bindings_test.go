package ui

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// TestEveryBoundMethodIsCalled (phase 20i): Wails binds every exported method of *App, so each
// one must be called from the front end (frontend/src, not the generated wailsjs/). A method
// only Go calls belongs in a package function (not bound). The AI tools and the MCP server
// cannot call App methods: TestAgentDoesNotImportUI keeps it so.
func TestEveryBoundMethodIsCalled(t *testing.T) {
	src := filepath.Join("..", "..", "frontend", "src")
	var code strings.Builder
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "wailsjs" {
			return filepath.SkipDir
		}
		if ext := filepath.Ext(p); !d.IsDir() && (ext == ".ts" || ext == ".tsx") {
			raw, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			code.Write(raw)
			code.WriteByte('\n')
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if code.Len() == 0 {
		t.Fatal("no front-end source read from " + src)
	}
	all := code.String()
	typ := reflect.TypeOf(&App{})
	var unused []string
	for i := 0; i < typ.NumMethod(); i++ {
		name := typ.Method(i).Name
		if !regexp.MustCompile(`\bApp\.` + name + `\b`).MatchString(all) {
			unused = append(unused, name)
		}
	}
	sort.Strings(unused)
	if len(unused) > 0 {
		t.Errorf("%d bound App methods not called from frontend/src: %s", len(unused), strings.Join(unused, ", "))
	}
}

// TestAgentDoesNotImportUI: the AI tools (internal/agent) and the MCP server (internal/cli)
// do not import this package, so they call no App method.
func TestAgentDoesNotImportUI(t *testing.T) {
	for _, dir := range []string{filepath.Join("..", "agent"), filepath.Join("..", "cli")} {
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || filepath.Ext(p) != ".go" {
				return err
			}
			f, err := parser.ParseFile(token.NewFileSet(), p, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, imp := range f.Imports {
				if path, _ := strconv.Unquote(imp.Path.Value); path == "oxi2ohip/internal/ui" {
					t.Errorf("%s imports %s", p, path)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
