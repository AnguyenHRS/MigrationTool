package main

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/getkin/kin-openapi/openapi2"
	"github.com/getkin/kin-openapi/openapi2conv"

	"oxi2ohip/internal/ohip/opsdoc"
)

// commonHeaders are sent by ohip.Client on every call (request editor), so they are removed
// from each operation; otherwise every generated Params struct would carry them.
var commonHeaders = map[string]bool{
	"authorization":             true,
	"x-app-key":                 true,
	"x-hotelid":                 true,
	"x-request-id":              true,
	"x-originating-application": true,
	"x-externalsystem":          true,
	"x-hubid":                   true,
	"externaldata":              true,
	"accept-language":           true,
}

// convert keeps only the listed operations of one Swagger 2.0 spec and returns it as an
// OpenAPI 3 JSON document with sorted keys (stable output, reviewable diffs).
func convert(swagger []byte, ops []opsdoc.Op) ([]byte, error) {
	var doc openapi2.T
	if err := json.Unmarshal(swagger, &doc); err != nil {
		return nil, fmt.Errorf("parse swagger: %w", err)
	}
	if err := filterOperations(&doc, ops); err != nil {
		return nil, err
	}
	stripCommonHeaders(&doc)

	doc3, err := openapi2conv.ToV3(&doc)
	if err != nil {
		return nil, fmt.Errorf("convert to OpenAPI 3: %w", err)
	}
	raw, err := json.Marshal(doc3)
	if err != nil {
		return nil, fmt.Errorf("marshal OpenAPI 3: %w", err)
	}
	var generic map[string]any
	if err := json.Unmarshal(raw, &generic); err != nil {
		return nil, err
	}
	pruneComponents(generic)
	out, err := json.MarshalIndent(generic, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// filterOperations drops every operation not listed, checks the listed ones exist with the
// method and path written in the doc row, and folds basePath into the paths so the
// generated client's server URL is the bare OHIP host.
func filterOperations(doc *openapi2.T, ops []opsdoc.Op) error {
	type location struct{ path, method string }
	found := map[string]location{}
	for path, item := range doc.Paths {
		for method, op := range item.Operations() {
			if op.OperationID != "" {
				found[op.OperationID] = location{path, method}
			}
		}
	}

	keep := map[string]bool{}
	for _, op := range ops {
		loc, ok := found[op.ID]
		if !ok {
			return fmt.Errorf("line %d: operation %s not found in %s.json", op.Line, op.ID, op.Spec)
		}
		full := doc.BasePath + loc.path
		if !rowMentions(op.Row, loc.method, full) {
			return fmt.Errorf("line %d: %s is %s %s in the spec, but the doc row does not say so", op.Line, op.ID, loc.method, full)
		}
		keep[op.ID] = true
	}

	paths := map[string]*openapi2.PathItem{}
	for path, item := range doc.Paths {
		var kept *openapi2.PathItem
		for method, op := range item.Operations() {
			if !keep[op.OperationID] {
				continue
			}
			if kept == nil {
				kept = &openapi2.PathItem{Parameters: item.Parameters}
			}
			kept.SetOperation(method, op)
		}
		if kept != nil {
			paths[doc.BasePath+path] = kept
		}
	}
	doc.Paths = paths
	doc.BasePath, doc.Host, doc.Schemes, doc.Tags = "", "", nil, nil
	return nil
}

// rowMentions reports whether a doc row names the method and the path. A path parameter may
// be written as a concrete value (e.g. includeInactive/N, departments/Reservation).
func rowMentions(row, method, path string) bool {
	if !regexp.MustCompile(`\b` + method + `\b`).MatchString(row) {
		return false
	}
	var pat strings.Builder
	pat.WriteString(`(^|[\s,|])`)
	for _, seg := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		pat.WriteString("/")
		if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") {
			pat.WriteString(`(` + regexp.QuoteMeta(seg) + `|[^/\s?,|{}]+)`)
		} else {
			pat.WriteString(regexp.QuoteMeta(seg))
		}
	}
	pat.WriteString(`($|[\s?,|])`)
	return regexp.MustCompile(pat.String()).MatchString(row)
}

func stripCommonHeaders(doc *openapi2.T) {
	isCommon := func(p *openapi2.Parameter) bool {
		if p.Ref != "" {
			p = doc.Parameters[strings.TrimPrefix(p.Ref, "#/parameters/")]
			if p == nil {
				return false
			}
		}
		return p.In == "header" && commonHeaders[strings.ToLower(p.Name)]
	}
	filter := func(params openapi2.Parameters) openapi2.Parameters {
		var out openapi2.Parameters
		for _, p := range params {
			if !isCommon(p) {
				out = append(out, p)
			}
		}
		return out
	}
	for _, item := range doc.Paths {
		item.Parameters = filter(item.Parameters)
		for _, op := range item.Operations() {
			op.Parameters = filter(op.Parameters)
		}
	}
	for name, p := range doc.Parameters {
		if isCommon(p) {
			delete(doc.Parameters, name)
		}
	}
}

// pruneComponents deletes every component not reachable from the paths, so the committed
// spec holds only what the listed operations use.
func pruneComponents(doc map[string]any) {
	components, _ := doc["components"].(map[string]any)
	if components == nil {
		return
	}
	reached := map[string]bool{}
	var queue []string
	visit := func(node any) {
		walkRefs(node, func(ref string) {
			if strings.HasPrefix(ref, "#/components/") && !reached[ref] {
				reached[ref] = true
				queue = append(queue, ref)
			}
		})
	}
	for key, node := range doc {
		if key != "components" {
			visit(node)
		}
	}
	for len(queue) > 0 {
		ref := queue[0]
		queue = queue[1:]
		parts := strings.SplitN(strings.TrimPrefix(ref, "#/components/"), "/", 2)
		if len(parts) != 2 {
			continue
		}
		if kind, ok := components[parts[0]].(map[string]any); ok {
			visit(kind[parts[1]])
		}
	}

	for kind, node := range components {
		entries, ok := node.(map[string]any)
		if !ok {
			continue
		}
		for name := range entries {
			if !reached["#/components/"+kind+"/"+name] {
				delete(entries, name)
			}
		}
		if len(entries) == 0 {
			delete(components, kind)
		}
	}
	if len(components) == 0 {
		delete(doc, "components")
	}
}

func walkRefs(node any, fn func(string)) {
	switch v := node.(type) {
	case map[string]any:
		for k, child := range v {
			if s, ok := child.(string); ok && k == "$ref" {
				fn(s)
				continue
			}
			walkRefs(child, fn)
		}
	case []any:
		for _, child := range v {
			walkRefs(child, fn)
		}
	}
}
