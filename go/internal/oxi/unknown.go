package oxi

import (
	"bytes"
	"encoding/xml"
	"reflect"
	"sort"
	"strings"
	"sync"
)

// encoding/xml drops elements and attributes that no struct field names, so data the
// structs do not know would vanish silently. unknownElements lists them so validation can
// report them as warnings (decisions.md, 2026-10-08). Only paths are returned, never values.

// schemaNode is what the structs accept below one element.
type schemaNode struct {
	children map[string]*schemaNode
	attrs    map[string]bool
}

func newSchemaNode() *schemaNode {
	return &schemaNode{children: map[string]*schemaNode{}, attrs: map[string]bool{}}
}

var (
	schemaOnce sync.Once
	schemas    map[string]*schemaNode // root element name -> accepted tree
)

func rootSchemas() map[string]*schemaNode {
	schemaOnce.Do(func() {
		schemas = map[string]*schemaNode{
			"Profile":                    schemaOf(reflect.TypeOf(Profile{}), map[reflect.Type]*schemaNode{}),
			"Reservation":                schemaOf(reflect.TypeOf(Reservation{}), map[reflect.Type]*schemaNode{}),
			"InventoryBlockNotification": schemaOf(reflect.TypeOf(Block{}), map[reflect.Type]*schemaNode{}),
			"Stay":                       schemaOf(reflect.TypeOf(Stay{}), map[reflect.Type]*schemaNode{}),
			"RateHeader":                 schemaOf(reflect.TypeOf(RateHeader{}), map[reflect.Type]*schemaNode{}),
			"Ravr":                       schemaOf(reflect.TypeOf(Ravr{}), map[reflect.Type]*schemaNode{}),
			"Package":                    schemaOf(reflect.TypeOf(Package{}), map[reflect.Type]*schemaNode{}),
		}
	})
	return schemas
}

// schemaOf builds the accepted tree of a struct type from its xml tags. seen shares the
// node of a type that appears in several places (Profile inside ResProfile).
func schemaOf(t reflect.Type, seen map[reflect.Type]*schemaNode) *schemaNode {
	if n, ok := seen[t]; ok {
		return n
	}
	n := newSchemaNode()
	seen[t] = n
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() || f.Name == "XMLName" {
			continue
		}
		if f.Anonymous && f.Tag.Get("xml") == "" && f.Type.Kind() == reflect.Struct {
			// encoding/xml promotes an embedded struct's fields (RouteToReservation embeds
			// RouteToProfile): they belong to this element, not to a child.
			emb := schemaOf(f.Type, seen)
			for a := range emb.attrs {
				n.attrs[a] = true
			}
			for c, node := range emb.children {
				n.children[c] = node
			}
			continue
		}
		name, opts, _ := strings.Cut(f.Tag.Get("xml"), ",")
		if name == "-" {
			continue
		}
		if name == "" {
			name = f.Name
		}
		if strings.Contains(","+opts+",", ",attr,") {
			n.attrs[name] = true
			continue
		}
		parent := n
		parts := strings.Split(name, ">")
		for _, p := range parts[:len(parts)-1] {
			parent = parent.child(p)
		}
		leaf := parts[len(parts)-1]
		ft := f.Type
		for ft.Kind() == reflect.Pointer || ft.Kind() == reflect.Slice {
			ft = ft.Elem()
		}
		if ft.Kind() == reflect.Struct {
			parent.children[leaf] = schemaOf(ft, seen)
		} else {
			parent.child(leaf)
		}
	}
	return n
}

func (n *schemaNode) child(name string) *schemaNode {
	c, ok := n.children[name]
	if !ok {
		c = newSchemaNode()
		n.children[name] = c
	}
	return c
}

// unknownElements walks the document and returns the sorted, de-duplicated paths (below the
// root, without indexes) of elements and attributes the structs do not read. Attributes are
// written "@name". Namespace declarations are not data and are never reported.
func unknownElements(data []byte, root string) ([]string, error) {
	schema, ok := rootSchemas()[root]
	if !ok {
		return nil, nil
	}
	found := map[string]bool{}
	d := newDecoder(data)
	type frame struct {
		node *schemaNode
		path string
	}
	var stack []frame
	for {
		tok, err := d.Token()
		if err != nil {
			return nil, cleanXMLError(err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			var node *schemaNode
			var path string
			if len(stack) == 0 {
				node, path = schema, ""
			} else {
				top := stack[len(stack)-1]
				path = joinPath(top.path, t.Name.Local)
				node = top.node.children[t.Name.Local]
				if node == nil {
					// An empty element (<SalesExtention/> is in every export) loses nothing.
					hasData, err := subtreeHasData(d, t)
					if err != nil {
						return nil, cleanXMLError(err)
					}
					if hasData {
						found[path] = true
					}
					continue
				}
			}
			for _, a := range t.Attr {
				if isNamespaceDecl(a) || node.attrs[a.Name.Local] {
					continue
				}
				found[joinPath(path, "@"+a.Name.Local)] = true
			}
			stack = append(stack, frame{node, path})
		case xml.EndElement:
			stack = stack[:len(stack)-1]
			if len(stack) == 0 {
				return sortedKeys(found), nil
			}
		}
	}
}

// subtreeHasData consumes the element start began and reports whether it, or anything
// below it, has an attribute (namespace declarations aside) or non-blank text.
func subtreeHasData(d *xml.Decoder, start xml.StartElement) (bool, error) {
	has := hasDataAttr(start)
	for depth := 1; depth > 0; {
		tok, err := d.Token()
		if err != nil {
			return false, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			has = has || hasDataAttr(t)
		case xml.EndElement:
			depth--
		case xml.CharData:
			has = has || len(bytes.TrimSpace(t)) > 0
		}
	}
	return has, nil
}

func hasDataAttr(se xml.StartElement) bool {
	for _, a := range se.Attr {
		if !isNamespaceDecl(a) {
			return true
		}
	}
	return false
}

func isNamespaceDecl(a xml.Attr) bool { return a.Name.Space == "xmlns" || a.Name.Local == "xmlns" }

func joinPath(parent, name string) string {
	if parent == "" {
		return name
	}
	return parent + "/" + name
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
