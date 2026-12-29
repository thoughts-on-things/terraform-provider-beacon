package provider

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/thoughts-on-things/terraform-provider-beacon/internal/api"
	"github.com/thoughts-on-things/terraform-provider-beacon/internal/document"
)

const (
	defaultTimeout = 30 * time.Minute

	errNotConfigured    = "The beacon provider isn't configured yet"
	notConfiguredDetail = "Its url or token was still unknown. Apply the resources they come from first."
)

// configResource is a beacon's configuration: the sections of a beacon.yaml.
//
// The beacon is the state. It diffs, validates and applies documents itself,
// so this resource asks it what a change means instead of working it out.
type configResource struct{ client *api.Client }

var (
	_ resource.ResourceWithModifyPlan  = &configResource{}
	_ resource.ResourceWithImportState = &configResource{}
)

func newConfigResource() resource.Resource { return &configResource{} }

func (r *configResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_config"
}

func (r *configResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attributes := map[string]schema.Attribute{
		"manage": schema.SetAttribute{
			Optional:            true,
			Computed:            true,
			ElementType:         types.StringType,
			MarkdownDescription: "Sections to lock in the dashboard, so nobody can change there what the next apply would undo. Defaults to every section set here. Use `[]` to lock none.",
			Validators:          []validator.Set{setvalidator.ValueStringsAre(stringvalidator.OneOf(sectionNames()...))},
		},
		"source": schema.StringAttribute{
			Optional:            true,
			MarkdownDescription: "Where this configuration lives, shown next to locked sections in the dashboard. Defaults to the repository's URL in GitHub Actions and GitLab CI, and to `OpenTofu` elsewhere.",
		},
		"in_sync": schema.BoolAttribute{
			Computed:            true,
			MarkdownDescription: "Whether the beacon runs this configuration. It turns `false` when something differs that the other attributes can't show, such as a server still running old settings, and the next apply fixes it.",
		},
		"timeouts": timeouts.Attributes(ctx, timeouts.Opts{
			Create: true, CreateDescription: "How long to wait for a server restart, such as `45m`. Defaults to `30m`.",
			Update: true, UpdateDescription: "How long to wait for a server restart, such as `45m`. Defaults to `30m`.",
		}),
	}
	for _, section := range document.Sections {
		attributes[section.Name] = section.Attribute()
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A beacon's configuration: the same sections as a [`beacon.yaml`](https://beacon-mc.io/docs/manage/config-as-code), in one resource per beacon.",
		Attributes:          attributes,
	}
}

func sectionNames() []string {
	names := make([]string, len(document.Sections))
	for i, section := range document.Sections {
		names[i] = section.Name
	}
	return names
}

func (r *configResource) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	r.client, _ = req.ProviderData.(*api.Client)
}

// attributeReader is a tfsdk.Plan, State or Config.
type attributeReader interface {
	GetAttribute(ctx context.Context, path path.Path, target any) diag.Diagnostics
}

// desired is what a plan or a state asks of the beacon.
type desired struct {
	sections map[string]attr.Value // set sections by name
	manage   types.Set
}

func readDesired(ctx context.Context, from attributeReader) (desired, diag.Diagnostics) {
	d := desired{sections: map[string]attr.Value{}}
	diags := from.GetAttribute(ctx, path.Root("manage"), &d.manage)
	for _, section := range document.Sections {
		var value types.Object
		diags.Append(from.GetAttribute(ctx, path.Root(section.Name), &value)...)
		if !value.IsNull() {
			d.sections[section.Name] = value
		}
	}
	return d, diags
}

func (d desired) sectionNames() []string {
	names := []string{}
	for name := range d.sections {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// isKnown reports whether every value is known, so there is a document to send.
func (d desired) isKnown(ctx context.Context) bool {
	for _, value := range append([]attr.Value{d.manage}, mapValues(d.sections)...) {
		raw, err := value.ToTerraformValue(ctx)
		if err != nil || !raw.IsFullyKnown() {
			return false
		}
	}
	return true
}

func (d desired) document(ctx context.Context) (api.Document, diag.Diagnostics) {
	var manage []string
	diags := d.manage.ElementsAs(ctx, &manage, false)
	slices.Sort(manage)
	spec := map[string]any{}
	for _, section := range document.Sections {
		if value, ok := d.sections[section.Name]; ok {
			spec[section.JSON] = section.ToJSON(value)
		}
	}
	return api.NewDocument(spec, manage), diags
}

// ModifyPlan asks the beacon to plan the change, so mistakes and restarts show
// up in `tofu plan` instead of half-way through an apply.
func (r *configResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return // destroy
	}
	want, diags := readDesired(ctx, req.Plan)
	resp.Diagnostics.Append(diags...)
	var configured types.Set
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("manage"), &configured)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if configured.IsNull() {
		want.manage, diags = types.SetValueFrom(ctx, types.StringType, want.sectionNames())
		resp.Diagnostics.Append(diags...)
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("manage"), want.manage)...)
	}
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("in_sync"), true)...)
	if resp.Diagnostics.HasError() || r.client == nil || !want.isKnown(ctx) || resp.Plan.Raw.Equal(req.State.Raw) {
		return
	}

	doc, diags := want.document(ctx)
	resp.Diagnostics.Append(diags...)
	owned, diags := lockedByState(ctx, req.State.Raw.IsNull(), req.State)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan, err := r.plan(ctx, doc, owned)
	if err != nil {
		resp.Diagnostics.AddError("The beacon can't plan this configuration", err.Error())
		return
	}
	if plan.RestartsServer {
		resp.Diagnostics.AddWarning("Applying this restarts the Minecraft server", restartDetail(plan))
	}
}

// lockedByState lists the sections this resource locked before.
func lockedByState(ctx context.Context, isNew bool, state attributeReader) ([]string, diag.Diagnostics) {
	if isNew {
		return nil, nil
	}
	var locked []string
	diags := state.GetAttribute(ctx, path.Root("manage"), &locked)
	return locked, diags
}

// plan plans doc on the beacon. The lock list is replaced as a whole, so it
// refuses to release a lock that something other than this resource holds.
func (r *configResource) plan(ctx context.Context, doc api.Document, owned []string) (api.Plan, error) {
	plan, err := r.client.Plan(ctx, doc)
	if err != nil {
		return plan, err
	}
	if plan.Manage != nil {
		if others := without(plan.Manage.From, append(slices.Clone(doc.Manage), owned...)); len(others) > 0 {
			return plan, fmt.Errorf(
				"another configuration, such as a beacon.yaml, locked these sections, and applying this would unlock them: %s. "+
					"Add them to this resource, or unlock them under Config as code in the dashboard",
				strings.Join(others, ", "))
		}
	}
	return plan, nil
}

// restartDetail says why the server restarts. It names settings and never
// prints their values, which can be secrets.
func restartDetail(plan api.Plan) string {
	var lines, settings []string
	for _, section := range plan.Sections {
		if !section.RestartsServer {
			continue
		}
		lines = append(lines, section.Notes...)
		for _, change := range section.Server {
			settings = append(settings, change.Path)
		}
	}
	if len(settings) > 0 {
		lines = append(lines, "Server settings that change: "+strings.Join(settings, ", ")+".")
	}
	return strings.Join(lines, "\n")
}

func (r *configResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var limits timeouts.Value
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("timeouts"), &limits)...)
	timeout, diags := limits.Create(ctx, defaultTimeout)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	// A failed create leaves no state, not a tainted resource: applying again
	// plans against whatever the beacon has by then.
	want, _ := r.apply(ctx, req.Plan, nil, timeout, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.State.Raw = req.Plan.Raw
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("manage"), want.manage)...)
}

func (r *configResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var limits timeouts.Value
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("timeouts"), &limits)...)
	timeout, diags := limits.Update(ctx, defaultTimeout)
	resp.Diagnostics.Append(diags...)
	owned, diags := lockedByState(ctx, false, req.State)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	want, saved := r.apply(ctx, req.Plan, owned, timeout, &resp.Diagnostics)
	if !saved {
		return
	}
	resp.State.Raw = req.Plan.Raw
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("manage"), want.manage)...)
	// After a failed restart the settings are saved but don't run yet.
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("in_sync"), !resp.Diagnostics.HasError())...)
}

// apply applies the planned configuration and follows any server restart. It
// reports whether the beacon saved the configuration, which it can do and still
// fail to restart the server.
//
// It plans once more to check the locks, and applies exactly that plan. The hash
// can't come from `tofu plan`: OpenTofu runs ModifyPlan again right before an
// apply and keeps only what that run returns.
func (r *configResource) apply(
	ctx context.Context, planned attributeReader, owned []string, timeout time.Duration, diags *diag.Diagnostics,
) (want desired, saved bool) {
	want, d := readDesired(ctx, planned)
	diags.Append(d...)
	if want.manage.IsUnknown() {
		want.manage, d = types.SetValueFrom(ctx, types.StringType, want.sectionNames())
		diags.Append(d...)
	}
	doc, d := want.document(ctx)
	diags.Append(d...)
	var source types.String
	diags.Append(planned.GetAttribute(ctx, path.Root("source"), &source)...)
	if r.client == nil {
		diags.AddError(errNotConfigured, notConfiguredDetail)
	}
	if diags.HasError() {
		return want, false
	}

	const failed = "Could not apply the configuration"
	plan, err := r.plan(ctx, doc, owned)
	if err != nil {
		diags.AddError(failed, err.Error())
		return want, false
	}
	result, err := r.client.Apply(ctx, doc, plan.Hash, sourceOrDefault(source))
	if err != nil {
		diags.AddError(failed, err.Error())
		return want, false
	}
	for _, warning := range result.Warnings {
		diags.AddWarning("The beacon applied the configuration with a warning", warning)
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for _, id := range result.OperationIDs {
		if err := r.client.WaitOperation(ctx, id); err != nil {
			diags.AddError("The configuration is saved, but the server didn't restart with it", err.Error())
		}
	}
	return want, true
}

// sourceOrDefault matches what `beacon config apply` shows in the dashboard.
func sourceOrDefault(source types.String) string {
	if source.ValueString() != "" {
		return source.ValueString()
	}
	if repo := os.Getenv("GITHUB_REPOSITORY"); repo != "" {
		server := os.Getenv("GITHUB_SERVER_URL")
		if server == "" {
			server = "https://github.com"
		}
		return server + "/" + repo
	}
	if project := os.Getenv("CI_PROJECT_URL"); project != "" {
		return project
	}
	return "OpenTofu"
}

// Read asks the beacon what differs from state and updates only that. Settings
// that aren't configured are never read, as they aren't this resource's.
func (r *configResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if r.client == nil {
		return
	}
	have, diags := readDesired(ctx, req.State)
	resp.Diagnostics.Append(diags...)
	doc, diags := have.document(ctx)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	const failed = "Could not read the beacon's configuration"
	plan, err := r.client.Plan(ctx, doc)
	invalid := api.IsInvalid(err)
	if err != nil && !invalid {
		resp.Diagnostics.AddError(failed, err.Error())
		return
	}
	inSync := err == nil && !plan.HasChanges
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("in_sync"), inSync)...)
	if inSync {
		return
	}

	live, err := r.client.Export(ctx, have.sectionNames()...)
	if err != nil {
		resp.Diagnostics.AddError(failed, err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("manage"), live.Manage)...)

	changed := map[string][]string{}
	for _, section := range plan.Sections {
		for _, change := range section.Changes {
			changed[section.Section] = append(changed[section.Section], change.Path)
		}
	}
	for _, section := range document.Sections {
		value, set := have.sections[section.Name]
		if !set {
			continue
		}
		differs := changed[section.JSON]
		if invalid {
			// The beacon no longer accepts what it was given, for example after
			// an update. It can't say what differs, so take everything it has.
			differs = []string{""}
		}
		value, err := section.Refresh(value, live.Spec[section.JSON], differs)
		if err != nil {
			resp.Diagnostics.AddError(failed, err.Error())
			return
		}
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(section.Name), value)...)
	}
}

// Delete hands the sections back to the dashboard. Settings stay as they are:
// a beacon always has a configuration, so there is nothing to delete.
func (r *configResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if r.client == nil {
		resp.Diagnostics.AddError(errNotConfigured, notConfiguredDetail)
		return
	}
	owned, diags := lockedByState(ctx, false, req.State)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	const failed = "Could not unlock the beacon's sections"
	unlock := api.NewDocument(map[string]any{}, nil)
	plan, err := r.plan(ctx, unlock, owned)
	if err != nil {
		resp.Diagnostics.AddError(failed, err.Error())
		return
	}
	if !plan.HasChanges {
		return
	}
	if _, err := r.client.Apply(ctx, unlock, plan.Hash, ""); err != nil {
		resp.Diagnostics.AddError(failed, err.Error())
	}
}

// ImportState reads the sections named in the import id: "all", or a list such
// as "backups,map".
func (r *configResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if r.client == nil {
		resp.Diagnostics.AddError(errNotConfigured, notConfiguredDetail)
		return
	}
	names := sectionNames()
	if req.ID != "all" {
		names = strings.Split(strings.ReplaceAll(req.ID, " ", ""), ",")
		if unknown := without(names, sectionNames()); len(unknown) > 0 {
			resp.Diagnostics.AddError("Invalid import id", fmt.Sprintf(
				"The id is the sections to import: %q, or some of %s, separated by commas.", "all", strings.Join(sectionNames(), ", ")))
			return
		}
	}
	live, err := r.client.Export(ctx, names...)
	if err != nil {
		resp.Diagnostics.AddError("Could not read the beacon's configuration", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("manage"), live.Manage)...)
	for _, section := range document.Sections {
		if !slices.Contains(names, section.Name) {
			continue
		}
		value, err := section.FromJSON(live.Spec[section.JSON])
		if err != nil {
			resp.Diagnostics.AddError("Could not read the beacon's configuration", err.Error())
			return
		}
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(section.Name), value)...)
	}
}

// without returns the items of a that b doesn't have.
func without(a, b []string) []string {
	return slices.DeleteFunc(slices.Clone(a), func(item string) bool { return slices.Contains(b, item) })
}

func mapValues(m map[string]attr.Value) []attr.Value {
	out := make([]attr.Value, 0, len(m))
	for _, value := range m {
		out = append(out, value)
	}
	return out
}
