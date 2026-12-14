// Package inspect prints what the Java Access Bridge sees in the OPERA V5 client (an Oracle
// Forms application running on Java): the Java windows, then the tree of fields and buttons of
// the chosen window with their roles, labels, states and positions.
//
// Look only: it never types, clicks, sets a value or runs an action. It is the first step
// before any automation of the OXI Resync form (design doc): if the Resync form's From and To
// fields and its button show with usable labels, a find-fill-sync flow is possible.
//
// Windows only. The probe must have the same bitness as the Java runtime of the OPERA client
// (often 32-bit: build with GOARCH=386), and the Access Bridge must be switched on once with
// `jabswitch -enable`. [Guess] not run against a V5 client yet: run it on a V5 test property.
package inspect

import (
	"fmt"
	"io"
	"strings"
)

// Options of an inspection.
type Options struct {
	Title    string // part of the window title to inspect (case ignored); empty lists the Java windows only
	MaxDepth int
	MaxNodes int
}

// Window is a Java window found on the desktop.
type Window struct {
	Handle uintptr
	Title  string
	Class  string
}

// Node is one accessible element of a Java window.
type Node struct {
	Depth               int
	Role, Name          string
	Description, States string
	X, Y, Width, Height int32
	Children            int32
	Actionable, HasText bool
}

// Print writes one line per node, indented by depth.
func Print(w io.Writer, n Node) {
	line := fmt.Sprintf("%s%s", strings.Repeat("  ", n.Depth), n.Role)
	if n.Name != "" {
		line += fmt.Sprintf(" name=%q", n.Name)
	}
	if n.Description != "" && n.Description != n.Name {
		line += fmt.Sprintf(" description=%q", n.Description)
	}
	if n.States != "" {
		line += " states=" + n.States
	}
	line += fmt.Sprintf(" at=%d,%d size=%dx%d children=%d", n.X, n.Y, n.Width, n.Height, n.Children)
	if n.Actionable {
		line += " action"
	}
	if n.HasText {
		line += " text"
	}
	fmt.Fprintln(w, line)
}
