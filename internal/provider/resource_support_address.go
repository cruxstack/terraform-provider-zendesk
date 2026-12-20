// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

var (
	_ resource.ResourceWithConfigure   = &acctSupportAddressResource{}
	_ resource.ResourceWithImportState = &acctSupportAddressResource{}
	_ resource.ResourceWithModifyPlan  = &acctSupportAddressResource{}
)

var acctEmailRE = regexp.MustCompile(`^[^@\s]+@([A-Za-z0-9-]+\.)+[A-Za-z]{2,}$`)

// NewSupportAddressResource returns the zendesk_support_address resource.
func NewSupportAddressResource() resource.Resource { return &acctSupportAddressResource{} }

type acctSupportAddressResource struct {
	client *zendesk.Client
}

type acctSupportAddressModel struct {
	ID                       types.String   `tfsdk:"id"`
	Email                    types.String   `tfsdk:"email"`
	Name                     types.String   `tfsdk:"name"`
	BrandID                  types.String   `tfsdk:"brand_id"`
	Default                  types.Bool     `tfsdk:"default"`
	ForwardingStatus         types.String   `tfsdk:"forwarding_status"`
	SPFStatus                types.String   `tfsdk:"spf_status"`
	DNSResults               types.String   `tfsdk:"dns_results"`
	DomainVerificationStatus types.String   `tfsdk:"domain_verification_status"`
	DomainVerificationCode   types.String   `tfsdk:"domain_verification_code"`
	Timeouts                 timeouts.Value `tfsdk:"timeouts"`
}

// fromAPI sets the model from an address. An email that differs from the
// known one only in case keeps the known spelling.
func (m *acctSupportAddressModel) fromAPI(a *zendesk.SupportAddress) {
	m.ID = types.StringValue(zendesk.ID(a.ID))
	if !known(m.Email) || !strings.EqualFold(m.Email.ValueString(), a.Email) {
		m.Email = types.StringValue(a.Email)
	}
	m.Name = types.StringValue(a.Name)
	m.BrandID = idOrNull(a.BrandID)
	m.Default = types.BoolValue(a.Default)
	m.ForwardingStatus = stringOrNull(a.ForwardingStatus)
	m.SPFStatus = stringOrNull(a.SPFStatus)
	m.DNSResults = stringOrNull(a.DNSResultsText())
	m.DomainVerificationStatus = stringOrNull(a.DomainVerificationStatus)
	m.DomainVerificationCode = stringOrNull(a.DomainVerificationCode)
}

func (m *acctSupportAddressModel) body(create bool) map[string]any {
	body := map[string]any{}
	if create {
		body["email"] = m.Email.ValueString()
	}
	putString(body, "name", m.Name)
	if known(m.BrandID) {
		if n, err := zendesk.ParseID(m.BrandID.ValueString()); err == nil {
			body["brand_id"] = n
		}
	}
	putBool(body, "default", m.Default)
	return body
}

func (r *acctSupportAddressResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_support_address"
}

func (r *acctSupportAddressResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	status := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: desc}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A support address: an email address whose incoming mail becomes tickets, and that " +
			"Zendesk replies from. It is a Zendesk address (`<name>@<subdomain>.zendesk.com`) or an external " +
			"address whose mail server forwards to Zendesk. Optional attributes left out of the configuration keep " +
			"the value Zendesk has. Forwarding and DNS verification are read, not triggered. Destroying the " +
			"account's default address only removes it from state.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The support address ID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"email": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The email address. Zendesk can't change it, so a new value replaces the " +
					"address. An external address must exist and forward to Zendesk before it works. Compared " +
					"without case, since Zendesk may store it lowercased.",
				Validators: []validator.String{stringvalidator.RegexMatches(acctEmailRE, "must be an email address")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplaceIf(acctEmailChanged,
					"A new email address replaces the support address; a change in case only doesn't.",
					"A new email address replaces the support address; a change in case only doesn't.")},
			},
			"name": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "The name shown as the sender of email from the address. Left as Zendesk has it " +
					"when omitted; set `\"\"` to clear it.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"brand_id": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "The ID of the brand that tickets to the address get. Left as Zendesk has it " +
					"when omitted; new addresses get the default brand.",
				Validators:    []validator.String{stringvalidator.RegexMatches(numericRE, "must be a numeric brand ID")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"default": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Whether this is the account's default support address. Setting `true` takes " +
					"the default from the current one. The account always has one, so changing `true` to `false` " +
					"fails at plan time: make another address the default instead. Left as Zendesk has it when " +
					"omitted; new addresses aren't the default.",
				PlanModifiers: []planmodifier.Bool{acctDefaultFromState{}},
			},
			"forwarding_status": status("Whether mail forwarding to Zendesk works: `unknown`, `waiting`, " +
				"`verified` or `failed`. Zendesk addresses don't need forwarding."),
			"spf_status": status("Whether the domain's SPF record allows Zendesk to send for it: `unknown`, " +
				"`verified` or `failed`."),
			"dns_results": status("The result of Zendesk's DNS checks for the domain: `verified` or `failed`."),
			"domain_verification_status": status("Whether the domain's verification TXT record is valid: " +
				"`unknown`, `verified` or `failed`."),
			"domain_verification_code": status("The value of the TXT record that verifies the domain, or null."),
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Read: true, Update: true, Delete: true}),
		},
	}
}

// acctDefaultFromState plans an unconfigured default as the state's false.
// A true one stays unknown on update, and isn't sent, since another address
// may take the default in the same apply.
type acctDefaultFromState struct{}

func (acctDefaultFromState) Description(context.Context) string {
	return "Keeps a false default from state; a true one may change."
}

func (m acctDefaultFromState) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (acctDefaultFromState) PlanModifyBool(_ context.Context, req planmodifier.BoolRequest, resp *planmodifier.BoolResponse) {
	if req.StateValue.IsNull() || !req.PlanValue.IsUnknown() || req.ConfigValue.IsUnknown() {
		return
	}
	if !req.StateValue.ValueBool() {
		resp.PlanValue = req.StateValue
	}
}

// acctEmailChanged reports an email change other than in case, which
// replaces the address. A change in case only updates the state.
func acctEmailChanged(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
	resp.RequiresReplace = !strings.EqualFold(req.PlanValue.ValueString(), req.StateValue.ValueString())
}

func (r *acctSupportAddressResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *acctSupportAddressResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || req.State.Raw.IsNull() {
		return
	}
	var plan, state acctSupportAddressModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	replaced := !strings.EqualFold(plan.Email.ValueString(), state.Email.ValueString())
	if !replaced && known(plan.Default) && !plan.Default.ValueBool() && state.Default.ValueBool() {
		resp.Diagnostics.AddAttributeError(path.Root("default"), "The account needs a default support address",
			fmt.Sprintf("%s is the default support address. Set default = true on another address instead.",
				state.Email.ValueString()))
	}
}

func (r *acctSupportAddressResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan acctSupportAddressModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Create, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	email := plan.Email.ValueString()
	a, err := createObject(ctx, r.client, zendesk.SupportAddresses, plan.body(true),
		func(x zendesk.SupportAddress) bool { return strings.EqualFold(x.Email, email) },
		func(x zendesk.SupportAddress) string { return x.CreatedAt },
		func(x zendesk.SupportAddress) string { return zendesk.ID(x.ID) })
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Creating support address %q failed", email), err)
		return
	}
	plan.fromAPI(a)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *acctSupportAddressResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state acctSupportAddressModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Read, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	id := state.ID.ValueString()
	a, err := zendesk.Find[zendesk.SupportAddress](ctx, r.client, zendesk.SupportAddresses, id)
	if zendesk.IsNotFound(err) {
		removedWarning(&resp.Diagnostics, fmt.Sprintf("Support address %s", id))
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Reading support address %s failed", id), err)
		return
	}
	state.fromAPI(a)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *acctSupportAddressResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan acctSupportAddressModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Update, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	id := plan.ID.ValueString()
	a, err := zendesk.Update[zendesk.SupportAddress](ctx, r.client, zendesk.SupportAddresses, id, plan.body(false))
	if err == nil && a == nil {
		a, err = zendesk.Read[zendesk.SupportAddress](ctx, r.client, zendesk.SupportAddresses, id)
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Updating support address %s failed", id), err)
		return
	}
	plan.fromAPI(a)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *acctSupportAddressResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state acctSupportAddressModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueString()
	ctx, cancel := withTimeout(ctx, state.Timeouts.Delete, defaultTimeout, &resp.Diagnostics)
	defer cancel()
	// Another address may have taken the default since the refresh.
	a, err := zendesk.Read[zendesk.SupportAddress](ctx, r.client, zendesk.SupportAddresses, id)
	if zendesk.IsNotFound(err) {
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Reading support address %s failed", id), err)
		return
	}
	if a.Default {
		resp.Diagnostics.AddWarning("The default support address was only removed from state",
			fmt.Sprintf("Support address %s (%s) is the account's default, which Zendesk doesn't delete. Make another "+
				"address the default first if it should be deleted.", id, state.Email.ValueString()))
		return
	}
	if err := zendesk.Delete(ctx, r.client, zendesk.SupportAddresses, id); err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Deleting support address %s failed", id), err)
	}
}

func (r *acctSupportAddressResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	id, err := resolveImportID(ctx, r.client, zendesk.SupportAddresses, req.ID, "zendesk_support_address",
		func(x zendesk.SupportAddress) string { return x.Email },
		func(x zendesk.SupportAddress) string { return zendesk.ID(x.ID) })
	if err != nil {
		resp.Diagnostics.AddError("Importing zendesk_support_address failed", explain(err))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}
