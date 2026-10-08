package gen

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"oxi2ohip/internal/ohip/opsdoc"
)

// oapi-codegen writes NewXxxRequest for every operation, plus NewXxxRequestWithBody when it
// has a body; both name the same operation, so each name is counted once.
var builder = regexp.MustCompile(`(?m)^func New(\w+?)Request(WithBody)?\(`)

// TestGeneratedOperationsMatchDoc proves the generated code holds exactly the operations
// listed in docs/ohip-operations.md: none missing, none extra, none in the wrong spec.
func TestGeneratedOperationsMatchDoc(t *testing.T) {
	f, err := os.Open("../../../../docs/ohip-operations.md")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	ops, err := opsdoc.Parse(f)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{}
	for _, op := range ops {
		want[op.Spec] = append(want[op.Spec], op.ID)
	}

	got := map[string][]string{}
	files, err := filepath.Glob("*/*.gen.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		spec := filepath.Base(filepath.Dir(file))
		seen := map[string]bool{}
		for _, m := range builder.FindAllStringSubmatch(string(src), -1) {
			id := strings.ToLower(m[1][:1]) + m[1][1:]
			if !seen[id] {
				seen[id] = true
				got[spec] = append(got[spec], id)
			}
		}
	}

	for spec := range union(want, got) {
		w, g := sorted(want[spec]), sorted(got[spec])
		if strings.Join(w, ",") != strings.Join(g, ",") {
			t.Errorf("%s: generated %v, doc lists %v", spec, g, w)
		}
	}
}

func union(a, b map[string][]string) map[string]bool {
	out := map[string]bool{}
	for k := range a {
		out[k] = true
	}
	for k := range b {
		out[k] = true
	}
	return out
}

func sorted(s []string) []string {
	s = append([]string(nil), s...)
	sort.Strings(s)
	return s
}
