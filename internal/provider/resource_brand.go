// Copyright (c) Cruxstack
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

var (
	_ resource.ResourceWithConfigure   = &brandResource{}
	_ resource.ResourceWithImportState = &brandResource{}
	_ resource.ResourceWithModifyPlan  = &brandResource{}
)

const acctBrandPlanHint = "Creating brands needs an admin (or an agent whose custom role can manage brands) and a " +
	"Zendesk plan that includes multiple brands; each plan also caps how many brands an account can have."

// NewBrandResource returns the zendesk_brand resource.
func NewBrandResource() resource.Resource { return &brandResource{} }

type brandResource struct {
	client *zendesk.Client
}

type brandModel struct {
	ID                types.String   `tfsdk:"id"`
	Name              types.String   `tfsdk:"name"`
	Subdomain         types.String   `tfsdk:"subdomain"`
	HostMapping       types.String   `tfsdk:"host_mapping"`
	Active            types.Bool     `tfsdk:"active"`
	SignatureTemplate types.String   `tfsdk:"signature_template"`
	BrandURL          types.String   `tfsdk:"brand_url"`
	Default           types.Bool     `tfsdk:"default"`
	HasHelpCenter     types.Bool     `tfsdk:"has_help_center"`
	HelpCenterState   types.String   `tfsdk:"help_center_state"`
	Timeouts          timeouts.Value `tfsdk:"timeouts"`
}

func (m *brandModel) fromAPI(b *zendesk.Brand) {
	m.ID = types.StringValue(zendesk.ID(b.ID))
	m.Name = types.StringValue(b.Name)
	m.Subdomain = types.StringValue(b.Subdomain)
	switch {
	case !b.HostMappingHidden:
		m.HostMapping = acctStringOrEmpty(b.HostMapping)
	case m.HostMapping.IsUnknown():
		// Only admins see host_mapping; otherwise keep the known value.
		m.HostMapping = types.StringNull()
	}
	m.Active = types.BoolValue(b.Active)
	m.SignatureTemplate = types.StringValue(b.SignatureTemplate)
	m.BrandURL = types.StringValue(b.BrandURL)
	m.Default = types.BoolValue(b.Default)
	m.HasHelpCenter = types.BoolValue(b.HasHelpCenter)
	m.HelpCenterState = types.StringValue(b.HelpCenterState)
}

func (m *brandModel) body() map[string]any {
	body := map[string]any{
		"name":      m.Name.ValueString(),
		"subdomain": m.Subdomain.ValueString(),
	}
	if known(m.HostMapping) {
		// Zendesk reports a brand without a host mapping as null.
		if m.HostMapping.ValueString() == "" {
			body["host_mapping"] = nil
		} else {
			body["host_mapping"] = m.HostMapping.ValueString()
		}
	}
	putBool(body, "active", m.Active)
	putString(body, "signature_template", m.SignatureTemplate)
	return body
}

func (r *brandResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_brand"
}

func (r *brandResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A brand: a customer-facing identity with its own subdomain and, optionally, its own host " +
			"name. Optional attributes left out of the configuration keep the value Zendesk has. Logos aren't managed. " +
			"Destroying a brand deletes it; destroying the account's default brand only removes it from state. Change " +
			"the default brand in the account settings.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The brand ID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The brand's name.",
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"subdomain": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The brand's subdomain: `support` gives `support.zendesk.com`. Lowercase letters, " +
					"digits and hyphens. Must be unique across all Zendesk accounts.",
				Validators: []validator.String{
					stringvalidator.RegexMatches(subdomainRE, "must be lowercase letters, digits and hyphens, such as \"support\""),
				},
			},
			"host_mapping": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "A host name of your own that serves the brand, such as `support.example.com`. " +
					"The host needs a CNAME record pointing at the brand's Zendesk subdomain. Left as Zendesk has it " +
					"when omitted; set `\"\"` to remove the mapping. Only admins can read it.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"active": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Whether the brand is active. Left as Zendesk has it when omitted; new brands are " +
					"active.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"signature_template": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "The agent signature template for the brand's emails, with placeholders such as " +
					"`{{agent.signature}}`. Left as Zendesk has it when omitted.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"brand_url": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The brand's URL, from its host mapping or subdomain.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"default": schema.BoolAttribute{
				Computed:            true,
				MarkdownDescription: "Whether this is the account's default brand.",
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"has_help_center": schema.BoolAttribute{
				Computed:            true,
				MarkdownDescription: "Whether the brand has a help center.",
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"help_center_state": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The state of the brand's help center: `enabled`, `disabled` or `restricted`.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Read: true, Update: true, Delete: true}),
		},
	}
}

func (r *brandResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

// ModifyPlan marks values Zendesk derives as unknown when what they derive
// from changes.
func (r *brandResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || req.State.Raw.IsNull() {
		return
	}
	var plan, state brandModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !plan.Subdomain.Equal(state.Subdomain) || !plan.HostMapping.Equal(state.HostMapping) {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("brand_url"), types.StringUnknown())...)
	}
	if !plan.Active.Equal(state.Active) {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("has_help_center"), types.BoolUnknown())...)
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("help_center_state"), types.StringUnknown())...)
	}
}

func (r *brandResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan brandModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Create, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	subdomain := plan.Subdomain.ValueString()
	b, err := createObject(ctx, r.client, zendesk.Brands, plan.body(),
		func(b zendesk.Brand) bool { return strings.EqualFold(b.Subdomain, subdomain) && !b.IsDeleted },
		func(b zendesk.Brand) string { return b.CreatedAt },
		func(b zendesk.Brand) string { return zendesk.ID(b.ID) })
	if err != nil {
		acctAddAPIError(&resp.Diagnostics, fmt.Sprintf("Creating brand %q failed", subdomain), err, acctBrandPlanHint)
		return
	}
	plan.fromAPI(b)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *brandResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state brandModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Read, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	b, err := zendesk.Find[zendesk.Brand](ctx, r.client, zendesk.Brands, state.ID.ValueString())
	if zendesk.IsNotFound(err) || (err == nil && b.IsDeleted) {
		removedWarning(&resp.Diagnostics, fmt.Sprintf("Brand %s", state.ID.ValueString()))
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Reading brand %s failed", state.ID.ValueString()), err)
		return
	}
	state.fromAPI(b)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *brandResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan brandModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Update, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	id := plan.ID.ValueString()
	b, err := zendesk.Update[zendesk.Brand](ctx, r.client, zendesk.Brands, id, plan.body())
	if err == nil && b == nil {
		b, err = zendesk.Read[zendesk.Brand](ctx, r.client, zendesk.Brands, id)
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Updating brand %s failed", id), err)
		return
	}
	plan.fromAPI(b)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *brandResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state brandModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if state.Default.ValueBool() {
		resp.Diagnostics.AddWarning("The default brand was only removed from state",
			fmt.Sprintf("Brand %s is the account's default brand, which Zendesk doesn't delete. Make another brand the "+
				"default in the account settings first if it should be deleted.", state.ID.ValueString()))
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Delete, defaultTimeout, &resp.Diagnostics)
	defer cancel()
	if err := zendesk.Delete(ctx, r.client, zendesk.Brands, state.ID.ValueString()); err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Deleting brand %s failed", state.ID.ValueString()), err)
	}
}

func (r *brandResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	raw := strings.TrimSpace(req.ID)
	if numericRE.MatchString(raw) {
		// An all-digit subdomain matches when no brand has it as its ID.
		if id, ok := acctBrandBySubdomain(ctx, r.client, raw); ok {
			resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
			return
		}
	}
	id, err := resolveImportID(ctx, r.client, zendesk.Brands, raw, "zendesk_brand",
		func(b zendesk.Brand) string {
			if b.IsDeleted {
				return ""
			}
			return b.Subdomain
		},
		func(b zendesk.Brand) string { return zendesk.ID(b.ID) })
	if err != nil {
		resp.Diagnostics.AddError("Importing zendesk_brand failed", explain(err))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}

// acctBrandBySubdomain returns the ID of the one brand with an all-digit
// subdomain, when no brand has that ID.
func acctBrandBySubdomain(ctx context.Context, c *zendesk.Client, subdomain string) (string, bool) {
	if _, err := zendesk.Find[zendesk.Brand](ctx, c, zendesk.Brands, subdomain); !zendesk.IsNotFound(err) {
		return "", false
	}
	brands, err := zendesk.List[zendesk.Brand](ctx, c, zendesk.Brands)
	if err != nil {
		return "", false
	}
	var ids []string
	for _, b := range brands {
		if !b.IsDeleted && b.Subdomain == subdomain {
			ids = append(ids, zendesk.ID(b.ID))
		}
	}
	if len(ids) != 1 {
		return "", false
	}
	return ids[0], true
}
