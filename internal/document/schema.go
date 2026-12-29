package document

import (
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/float64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Type is the field's type in OpenTofu.
func (f *Field) Type() attr.Type {
	switch f.kind {
	case kindString, kindIntOrNone:
		return types.StringType
	case kindBool:
		return types.BoolType
	case kindInt:
		return types.Int64Type
	case kindFloat:
		return types.Float64Type
	case kindList:
		return types.ListType{ElemType: f.elem.Type()}
	case kindMap, kindNamed:
		return types.MapType{ElemType: f.elem.Type()}
	case kindObject:
		return types.ObjectType{AttrTypes: f.attrTypes()}
	}
	panic(fmt.Sprintf("%s has no type", f.JSON))
}

func (f *Field) attrTypes() map[string]attr.Type {
	out := make(map[string]attr.Type, len(f.fields))
	for _, child := range f.fields {
		out[child.Name] = child.Type()
	}
	return out
}

// Attribute is the field as a resource attribute. The beacon checks a whole
// document on every plan, so only limits that fit a schema are repeated here.
func (f *Field) Attribute() schema.Attribute {
	desc := f.Description
	// A required key that may be null is one you can leave out.
	required := f.required && !f.nullable
	optional := !required

	switch f.kind {
	case kindString:
		a := schema.StringAttribute{MarkdownDescription: desc, Required: required, Optional: optional}
		if len(f.enum) > 0 {
			a.MarkdownDescription += " One of " + quoteAll(f.enum) + "."
			a.Validators = []validator.String{stringvalidator.OneOf(f.enum...)}
		}
		return a
	case kindIntOrNone:
		return schema.StringAttribute{
			MarkdownDescription: desc, Required: required, Optional: optional,
			Validators: []validator.String{intOrNoneValidator{min: int64(*f.min), max: int64(*f.max)}},
		}
	case kindBool:
		return schema.BoolAttribute{MarkdownDescription: desc, Required: required, Optional: optional}
	case kindInt:
		a := schema.Int64Attribute{MarkdownDescription: desc, Required: required, Optional: optional}
		if f.min != nil && f.max != nil {
			a.Validators = []validator.Int64{int64validator.Between(int64(*f.min), int64(*f.max))}
		}
		return a
	case kindFloat:
		a := schema.Float64Attribute{MarkdownDescription: desc, Required: required, Optional: optional}
		if f.min != nil && f.max != nil {
			a.Validators = []validator.Float64{float64validator.Between(*f.min, *f.max)}
		}
		return a
	case kindObject:
		return schema.SingleNestedAttribute{
			MarkdownDescription: desc, Required: required, Optional: optional,
			Attributes: f.attributes(),
		}
	case kindNamed:
		return schema.MapNestedAttribute{
			MarkdownDescription: desc, Required: required, Optional: optional,
			NestedObject: schema.NestedAttributeObject{Attributes: f.elem.attributes()},
		}
	case kindList:
		if f.elem.kind == kindObject {
			return schema.ListNestedAttribute{
				MarkdownDescription: desc, Required: required, Optional: optional,
				NestedObject: schema.NestedAttributeObject{Attributes: f.elem.attributes()},
			}
		}
		return schema.ListAttribute{MarkdownDescription: desc, Required: required, Optional: optional, ElementType: f.elem.Type()}
	case kindMap:
		return schema.MapAttribute{MarkdownDescription: desc, Required: required, Optional: optional, ElementType: f.elem.Type()}
	}
	panic(fmt.Sprintf("%s has no attribute", f.JSON))
}

func (f *Field) attributes() map[string]schema.Attribute {
	out := make(map[string]schema.Attribute, len(f.fields))
	for _, child := range f.fields {
		out[child.Name] = child.Attribute()
	}
	return out
}

func quoteAll(values []string) string {
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = fmt.Sprintf("`%q`", v)
	}
	return strings.Join(quoted, ", ")
}
