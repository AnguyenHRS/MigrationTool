// Package progress carries a progress hook in a context, so a long command run inside the
// desktop app (validate, phase 20w) can say how far it is without printing anything: the CLI
// runs without a hook and its output stays the same.
package progress

import "context"

// The parts of a validate, in the order they run.
const (
	Lists  = "lists"  // the OPERA Cloud lists (live catalogue only)
	Cards  = "cards"  // the card numbers read from the export files (postCardNumbers on)
	Files  = "files"  // the export files read and checked
	Cloud  = "cloud"  // block codes, availability and item reads
	Shifts = "shifts" // the blocks the post will move (update changed records on)
)

// Func receives the part, the steps done and the steps of that part in all.
type Func func(part string, done, total int)

type key struct{}

// With carries f to the work started with ctx.
func With(ctx context.Context, f Func) context.Context {
	return context.WithValue(ctx, key{}, f)
}

// Report calls the hook With put in ctx; nothing without one.
func Report(ctx context.Context, part string, done, total int) {
	if f, _ := ctx.Value(key{}).(Func); f != nil {
		f(part, done, total)
	}
}
