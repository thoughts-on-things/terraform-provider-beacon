// Package document maps beacon.yaml onto OpenTofu.
//
// The beacon publishes a JSON Schema for beacon.yaml. This package reads it
// into a tree of fields and derives everything else from that tree: the
// attributes a resource has, their types, and the conversion of values both
// ways. A setting added to the beacon needs a newer beacon.v1.json and a
// description, and no other code.
package document

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

//go:embed beacon.v1.json
var schemaJSON []byte

type kind int

const (
	kindString kind = iota
	kindBool
	kindInt
	kindFloat
	// kindIntOrNone is an integer that null switches off. OpenTofu reads null
	// as "not set", so the attribute is a string that also takes "none".
	kindIntOrNone
	// kindList is a list of elem.
	kindList
	// kindMap is a map of strings to elem.
	kindMap
	// kindObject has one attribute per field.
	kindObject
	// kindNamed is a list of objects that each have a unique name. OpenTofu
	// sees a map keyed by name, so a plan shows which one changes.
	kindNamed
)

// none is how kindIntOrNone writes null.
const none = "none"

// Field is one setting, or a group of them.
type Field struct {
	// JSON is the key in beacon.yaml, Name the attribute in OpenTofu.
	JSON, Name  string
	Description string

	kind kind
	// required keys must be present in the document, as null if need be.
	required bool
	nullable bool
	enum     []string
	min, max *float64
	elem     *Field
	fields   []*Field
}

// Sections are the parts of a beacon.yaml spec, in alphabetical order.
var Sections = mustLoadSections()

func mustLoadSections() []*Field {
	var root node
	if err := json.Unmarshal(schemaJSON, &root); err != nil {
		panic(fmt.Sprintf("beacon.v1.json: %v", err))
	}
	return parseFields("", root.Properties["spec"])
}

// node is the subset of JSON Schema that beacon.v1.json uses.
type node struct {
	Type                 typeName        `json:"type"`
	Description          string          `json:"description"`
	Const                *string         `json:"const"`
	Enum                 []string        `json:"enum"`
	AnyOf                []node          `json:"anyOf"`
	Properties           map[string]node `json:"properties"`
	Required             []string        `json:"required"`
	Items                *node           `json:"items"`
	AdditionalProperties json.RawMessage `json:"additionalProperties"`
	Minimum              *float64        `json:"minimum"`
	Maximum              *float64        `json:"maximum"`
}

// typeName is a type, or a list of one type and "null".
type typeName struct {
	name     string
	nullable bool
}

func (t *typeName) UnmarshalJSON(data []byte) error {
	var names []string
	if json.Unmarshal(data, &names) != nil {
		return json.Unmarshal(data, &t.name)
	}
	for _, name := range names {
		if name == "null" {
			t.nullable = true
		} else {
			t.name = name
		}
	}
	return nil
}

func parseFields(path string, n node) []*Field {
	fields := make([]*Field, 0, len(n.Properties))
	for key, child := range n.Properties {
		f := parseField(strings.TrimPrefix(path+"."+key, "."), child)
		f.JSON, f.Name = key, snakeCase(key)
		f.required = slices.Contains(n.Required, key)
		fields = append(fields, f)
	}
	slices.SortFunc(fields, func(a, b *Field) int { return strings.Compare(a.Name, b.Name) })
	return fields
}

func parseField(path string, n node) *Field {
	n, nullable := resolveUnion(n)
	f := &Field{nullable: nullable, enum: n.Enum, min: n.Minimum, max: n.Maximum}
	f.Description = descriptions[path]
	if f.Description == "" {
		f.Description = n.Description
	}
	switch n.Type.name {
	case "string":
		f.kind = kindString
	case "boolean":
		f.kind = kindBool
	case "integer":
		f.kind = kindInt
		if nullable {
			f.kind = kindIntOrNone
		}
	case "number":
		f.kind = kindFloat
	case "array":
		f.kind, f.elem = kindList, parseField(path, *n.Items)
		if f.elem.kind == kindObject && slices.ContainsFunc(f.elem.fields, isName) {
			f.kind = kindNamed
			f.elem.fields = slices.DeleteFunc(f.elem.fields, isName)
		}
	case "object":
		if len(n.Properties) > 0 {
			f.kind, f.fields = kindObject, parseFields(path, n)
			break
		}
		var values node
		if err := json.Unmarshal(n.AdditionalProperties, &values); err != nil {
			panic(fmt.Sprintf("beacon.v1.json: %s: %v", path, err))
		}
		f.kind, f.elem = kindMap, parseField(path, values)
	default:
		panic(fmt.Sprintf("beacon.v1.json: %s has unsupported type %q", path, n.Type.name))
	}
	return f
}

func isName(f *Field) bool { return f.JSON == "name" }

// resolveUnion reduces the two unions the schema uses to one node: a type or
// null, and an enum or the empty string.
func resolveUnion(n node) (resolved node, nullable bool) {
	if len(n.AnyOf) == 0 {
		return n, n.Type.nullable
	}
	for _, option := range n.AnyOf {
		switch {
		case option.Type.name == "null":
			nullable = true
		case option.Const != nil:
			resolved.Enum = append(resolved.Enum, *option.Const)
		default:
			option.Enum = append(option.Enum, resolved.Enum...)
			resolved = option
		}
	}
	resolved.Description = n.Description
	return resolved, nullable
}

var wordStart = regexp.MustCompile(`([a-z0-9])([A-Z])`)

func snakeCase(s string) string {
	s = strings.ReplaceAll(s, "MiB", "Mib") // one word: vantageMemoryMiB
	return strings.ToLower(wordStart.ReplaceAllString(s, "${1}_${2}"))
}
