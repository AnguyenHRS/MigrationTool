package ohip

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestEveryWriteHasAuditBody (phase 33b): every Client method that calls a generated operation
// other than a Get tags its context with tagged() before the call, so the audit copy of each
// accepted write has its body. A write wrapper added without the tag fails here.
func TestEveryWriteHasAuditBody(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	writes := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil || !onClient(fn) {
				continue
			}
			tag := token.NoPos // the first tagged() call of the method
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok {
					if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "tagged" && tag == token.NoPos {
						tag = call.Pos()
					}
				}
				return true
			})
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				op := generatedWrite(call)
				if op == "" {
					return true
				}
				writes++
				if tag == token.NoPos || tag > call.Pos() {
					t.Errorf("%s: %s calls %s without tagged() before it", fset.Position(call.Pos()), fn.Name.Name, op)
				}
				return true
			})
		}
	}
	// Guards the check itself: it must see the write wrappers (42 generated write calls today).
	if writes < 40 {
		t.Fatalf("found %d generated write calls; the check no longer sees the wrappers", writes)
	}
}

// onClient: a method of *Client.
func onClient(fn *ast.FuncDecl) bool {
	if fn.Recv == nil || len(fn.Recv.List) != 1 {
		return false
	}
	star, ok := fn.Recv.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	id, ok := star.X.(*ast.Ident)
	return ok && id.Name == "Client"
}

// generatedWrite names a call c.<client>.<Operation>(...) of a generated client that is not a
// Get, "" for anything else.
func generatedWrite(call *ast.CallExpr) string {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	inner, ok := sel.X.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	recv, ok := inner.X.(*ast.Ident)
	if !ok || recv.Name != "c" || inner.Sel.Name == "tokens" || inner.Sel.Name == "cfg" {
		return ""
	}
	if strings.HasPrefix(sel.Sel.Name, "Get") {
		return ""
	}
	return inner.Sel.Name + "." + sel.Sel.Name
}

// auditSink keeps the answered writes the recorder hands on.
type auditSink struct{ got []Recorded }

func (s *auditSink) Record(Recorded) {}
func (s *auditSink) Start(Recorded) (func(Recorded), error) {
	return func(c Recorded) { s.got = append(s.got, c) }, nil
}

// TestAuditTagRecorded: the recorder hands the tag of a write on with the Location's ID; the
// caller's body (WithAuditBody) wins over the wrapper's, and a read carries no tag.
func TestAuditTagRecorded(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.Header().Set("Location", "https://x/rsv/v1/hotels/H/reservations/777")
			w.WriteHeader(201)
		}
	}))
	defer srv.Close()
	sink := &auditSink{}
	hc := &http.Client{Transport: Record(http.DefaultTransport, sink)}

	send := func(ctx context.Context, method string) {
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+"/r", strings.NewReader("sent"))
		resp, err := hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	send(tagged(WithAuditBody(context.Background(), []byte("built")), "postReservation", []byte("sent"), ""), http.MethodPost)
	send(tagged(context.Background(), "putReservation", []byte("own"), "55"), http.MethodPut)
	if len(sink.got) != 2 {
		t.Fatalf("got %d writes", len(sink.got))
	}
	if a := sink.got[0].Audit; a == nil || a.Op != "postReservation" || string(a.Body) != "built" || a.CloudID != "777" {
		t.Errorf("create tag %+v, want the caller's body and the Location ID", a)
	}
	if a := sink.got[1].Audit; a == nil || string(a.Body) != "own" || a.CloudID != "55" {
		t.Errorf("update tag %+v, want the wrapper's body and the path's ID", a)
	}
}
