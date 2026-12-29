package document

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
)

// ToJSON converts a known value to what beacon.yaml holds. Attributes that are
// not set are left out, which tells the beacon to keep its own value.
func (f *Field) ToJSON(value attr.Value) any {
	if value.IsNull() {
		return nil
	}
	switch f.kind {
	case kindString:
		return value.(basetypes.StringValue).ValueString()
	case kindIntOrNone:
		n, err := strconv.ParseInt(value.(basetypes.StringValue).ValueString(), 10, 64)
		if err != nil {
			return nil // "none": the validator lets nothing else through.
		}
		return n
	case kindBool:
		return value.(basetypes.BoolValue).ValueBool()
	case kindInt:
		return value.(basetypes.Int64Value).ValueInt64()
	case kindFloat:
		return value.(basetypes.Float64Value).ValueFloat64()
	case kindList:
		out := []any{}
		for _, v := range value.(basetypes.ListValue).Elements() {
			out = append(out, f.elem.ToJSON(v))
		}
		return out
	case kindMap:
		out := map[string]any{}
		for k, v := range value.(basetypes.MapValue).Elements() {
			out[k] = f.elem.ToJSON(v)
		}
		return out
	case kindObject:
		out := map[string]any{}
		attributes := value.(basetypes.ObjectValue).Attributes()
		for _, child := range f.fields {
			if v := attributes[child.Name]; !v.IsNull() || child.required {
				out[child.JSON] = child.ToJSON(v)
			}
		}
		return out
	case kindNamed:
		elements := value.(basetypes.MapValue).Elements()
		out := []any{}
		for _, name := range sortedKeys(elements) {
			item := f.elem.ToJSON(elements[name]).(map[string]any)
			item["name"] = name
			out = append(out, item)
		}
		return out
	}
	panic(fmt.Sprintf("%s has no conversion", f.JSON))
}

// FromJSON converts a decoded beacon.yaml value. Keys the schema doesn't know,
// from a newer beacon, are ignored.
func (f *Field) FromJSON(value any) (attr.Value, error) {
	if value == nil {
		if f.kind == kindIntOrNone {
			return types.StringValue(none), nil
		}
		return f.null(), nil
	}
	switch f.kind {
	case kindString:
		if v, ok := value.(string); ok {
			return types.StringValue(v), nil
		}
	case kindIntOrNone:
		if v, ok := value.(float64); ok {
			return types.StringValue(strconv.FormatInt(int64(v), 10)), nil
		}
	case kindBool:
		if v, ok := value.(bool); ok {
			return types.BoolValue(v), nil
		}
	case kindInt:
		if v, ok := value.(float64); ok {
			return types.Int64Value(int64(v)), nil
		}
	case kindFloat:
		if v, ok := value.(float64); ok {
			return types.Float64Value(v), nil
		}
	case kindList:
		if items, ok := value.([]any); ok {
			out := make([]attr.Value, len(items))
			for i, item := range items {
				v, err := f.elem.FromJSON(item)
				if err != nil {
					return nil, err
				}
				out[i] = v
			}
			return types.ListValueMust(f.elem.Type(), out), nil
		}
	case kindMap:
		if entries, ok := value.(map[string]any); ok {
			return f.mapFromJSON(entries)
		}
	case kindNamed:
		if items, ok := value.([]any); ok {
			return f.mapFromJSON(byName(items))
		}
	case kindObject:
		if entries, ok := value.(map[string]any); ok {
			out := make(map[string]attr.Value, len(f.fields))
			for _, child := range f.fields {
				entry, present := entries[child.JSON]
				if !present {
					out[child.Name] = child.null()
					continue
				}
				v, err := child.FromJSON(entry)
				if err != nil {
					return nil, err
				}
				out[child.Name] = v
			}
			return types.ObjectValueMust(f.attrTypes(), out), nil
		}
	}
	return nil, fmt.Errorf("the beacon sent an unexpected %T for %s", value, f.JSON)
}

func (f *Field) mapFromJSON(entries map[string]any) (attr.Value, error) {
	out := make(map[string]attr.Value, len(entries))
	for key, entry := range entries {
		v, err := f.elem.FromJSON(entry)
		if err != nil {
			return nil, err
		}
		out[key] = v
	}
	return types.MapValueMust(f.elem.Type(), out), nil
}

// Refresh updates state with the beacon's live value wherever the beacon says
// the two differ, and keeps it as it is everywhere else. What counts as a
// difference is the beacon's call: it treats `lithium` and `modrinth:lithium`
// as the same mod. Settings that state doesn't hold stay out of it.
//
// changed lists the differences as the plan API does: dotted paths from the
// section, with a named object under its name (`items.survival.env.MOTD`).
func (f *Field) Refresh(state attr.Value, live any, changed []string) (attr.Value, error) {
	return f.refresh(state, live, "", changed)
}

func (f *Field) refresh(state attr.Value, live any, path string, changed []string) (attr.Value, error) {
	if state.IsNull() || !slices.ContainsFunc(changed, func(c string) bool { return overlaps(c, path) }) {
		return state, nil
	}
	switch entries := live.(type) {
	case map[string]any:
		if f.kind != kindObject {
			break
		}
		attributes := state.(basetypes.ObjectValue).Attributes()
		for _, child := range f.fields {
			v, err := child.refresh(attributes[child.Name], entries[child.JSON], join(path, child.JSON), changed)
			if err != nil {
				return nil, err
			}
			attributes[child.Name] = v
		}
		return types.ObjectValueMust(f.attrTypes(), attributes), nil
	case []any:
		if f.kind != kindNamed {
			break
		}
		items := byName(entries)
		elements := state.(basetypes.MapValue).Elements()
		for name, element := range elements {
			item, exists := items[name]
			if !exists {
				delete(elements, name)
				continue
			}
			v, err := f.elem.refresh(element, item, join(path, name), changed)
			if err != nil {
				return nil, err
			}
			elements[name] = v
		}
		return types.MapValueMust(f.elem.Type(), elements), nil
	}
	return f.FromJSON(live)
}

// overlaps reports whether one path is the other or contains it.
func overlaps(a, b string) bool {
	return a == b || a == "" || b == "" || strings.HasPrefix(a, b+".") || strings.HasPrefix(b, a+".")
}

func join(path, key string) string {
	return strings.TrimPrefix(path+"."+key, ".")
}

func byName(items []any) map[string]any {
	out := make(map[string]any, len(items))
	for _, item := range items {
		if entry, ok := item.(map[string]any); ok {
			if name, ok := entry["name"].(string); ok {
				out[name] = entry
			}
		}
	}
	return out
}

// null is the field's "not set" value.
func (f *Field) null() attr.Value {
	switch t := f.Type().(type) {
	case basetypes.BoolType:
		return types.BoolNull()
	case basetypes.Int64Type:
		return types.Int64Null()
	case basetypes.Float64Type:
		return types.Float64Null()
	case basetypes.ListType:
		return types.ListNull(t.ElemType)
	case basetypes.MapType:
		return types.MapNull(t.ElemType)
	case basetypes.ObjectType:
		return types.ObjectNull(t.AttrTypes)
	default:
		return types.StringNull()
	}
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
