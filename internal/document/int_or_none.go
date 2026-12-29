package document

import (
	"context"
	"fmt"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
)

// intOrNoneValidator accepts a whole number in range, or "none".
type intOrNoneValidator struct{ min, max int64 }

func (v intOrNoneValidator) Description(context.Context) string {
	return fmt.Sprintf("a whole number from %d to %d, or %q", v.min, v.max, none)
}

func (v intOrNoneValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v intOrNoneValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() || req.ConfigValue.ValueString() == none {
		return
	}
	n, err := strconv.ParseInt(req.ConfigValue.ValueString(), 10, 64)
	if err != nil || n < v.min || n > v.max {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid value",
			fmt.Sprintf("%q must be %s.", req.ConfigValue.ValueString(), v.Description(ctx)))
	}
}
