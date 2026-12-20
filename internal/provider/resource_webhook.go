// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

var (
	_ resource.ResourceWithConfigure      = &webhookResource{}
	_ resource.ResourceWithImportState    = &webhookResource{}
	_ resource.ResourceWithModifyPlan     = &webhookResource{}
	_ resource.ResourceWithValidateConfig = &webhookResource{}
)

const (
	ruleWebhookTriggerSubscription = "conditional_ticket_events"
	ruleAuthBasic                  = "basic_auth"
	ruleAuthBearer                 = "bearer_token"
	ruleAuthAPIKey                 = "api_key"
)

// ruleAuthCredentials lists the write-only attributes each authentication
// type needs.
var ruleAuthCredentials = map[string][]string{
	ruleAuthBasic:  {"username", "password"},
	ruleAuthBearer: {"token"},
	ruleAuthAPIKey: {"header_name", "header_value"},
}

var ruleAuthCredentialNames = []string{"username", "password", "token", "header_name", "header_value"}

// NewWebhookResource returns the zendesk_webhook resource.
func NewWebhookResource() resource.Resource { return &webhookResource{} }

type webhookResource struct {
	client *zendesk.Client
}

type webhookModel struct {
	ID                    types.String      `tfsdk:"id"`
	Name                  types.String      `tfsdk:"name"`
	Description           types.String      `tfsdk:"description"`
	Endpoint              types.String      `tfsdk:"endpoint"`
	HTTPMethod            types.String      `tfsdk:"http_method"`
	RequestFormat         types.String      `tfsdk:"request_format"`
	Status                types.String      `tfsdk:"status"`
	Subscriptions         types.Set         `tfsdk:"subscriptions"`
	CustomHeaders         types.Map         `tfsdk:"custom_headers"`
	Authentication        *webhookAuthModel `tfsdk:"authentication"`
	AuthenticationVersion types.Int64       `tfsdk:"authentication_version"`
	Timeouts              timeouts.Value    `tfsdk:"timeouts"`
}

type webhookAuthModel struct {
	Type        types.String `tfsdk:"type"`
	AddPosition types.String `tfsdk:"add_position"`
	Username    types.String `tfsdk:"username"`
	Password    types.String `tfsdk:"password"`
	Token       types.String `tfsdk:"token"`
	HeaderName  types.String `tfsdk:"header_name"`
	HeaderValue types.String `tfsdk:"header_value"`
}

func (a *webhookAuthModel) credential(name string) types.String {
	switch name {
	case "username":
		return a.Username
	case "password":
		return a.Password
	case "token":
		return a.Token
	case "header_name":
		return a.HeaderName
	case "header_value":
		return a.HeaderValue
	}
	return types.StringNull()
}

// data is the credentials object Zendesk expects for the type.
func (a *webhookAuthModel) data() map[string]any {
	switch a.Type.ValueString() {
	case ruleAuthBasic:
		return map[string]any{"username": a.Username.ValueString(), "password": a.Password.ValueString()}
	case ruleAuthBearer:
		return map[string]any{"token": a.Token.ValueString()}
	case ruleAuthAPIKey:
		return map[string]any{"name": a.HeaderName.ValueString(), "value": a.HeaderValue.ValueString()}
	}
	return nil
}

func (m *webhookModel) fromAPI(ctx context.Context, w *zendesk.Webhook, keepAuth bool, diags *diag.Diagnostics) {
	m.ID = types.StringValue(w.ID)
	m.Name = types.StringValue(w.Name)
	m.Description = types.StringValue(w.Description)
	m.Endpoint = types.StringValue(w.Endpoint)
	m.HTTPMethod = types.StringValue(w.HTTPMethod)
	m.RequestFormat = types.StringValue(w.RequestFormat)
	m.Status = types.StringValue(w.Status)
	subs := w.Subscriptions
	if subs == nil {
		subs = []string{}
	}
	var ds diag.Diagnostics
	m.Subscriptions, ds = types.SetValueFrom(ctx, types.StringType, subs)
	diags.Append(ds...)
	headers := w.CustomHeaders
	if headers == nil {
		headers = map[string]string{}
	}
	m.CustomHeaders, ds = types.MapValueFrom(ctx, types.StringType, headers)
	diags.Append(ds...)
	if keepAuth {
		return
	}
	if w.Authentication == nil || w.Authentication.Type == "" {
		m.Authentication = nil
		return
	}
	m.Authentication = &webhookAuthModel{
		Type:        types.StringValue(w.Authentication.Type),
		AddPosition: types.StringValue(w.Authentication.AddPosition),
		Username:    types.StringNull(),
		Password:    types.StringNull(),
		Token:       types.StringNull(),
		HeaderName:  types.StringNull(),
		HeaderValue: types.StringNull(),
	}
}

// body is the complete webhook: Zendesk's PUT replaces it, and leaving
// authentication out deletes it. creds holds the configured credentials,
// which are sent when sendCreds is set; otherwise only type and position
// are sent, which keeps the stored credentials.
func (m *webhookModel) body(ctx context.Context, creds *webhookAuthModel, sendCreds bool, diags *diag.Diagnostics) map[string]any {
	body := map[string]any{
		"name":           m.Name.ValueString(),
		"endpoint":       m.Endpoint.ValueString(),
		"http_method":    m.HTTPMethod.ValueString(),
		"request_format": m.RequestFormat.ValueString(),
		"status":         m.Status.ValueString(),
	}
	putString(body, "description", m.Description)
	if known(m.Subscriptions) {
		var subs []string
		diags.Append(m.Subscriptions.ElementsAs(ctx, &subs, false)...)
		if subs == nil {
			subs = []string{}
		}
		sort.Strings(subs)
		body["subscriptions"] = subs
	}
	if known(m.CustomHeaders) {
		// {} rather than null: Zendesk may leave headers sent as null as
		// they are.
		headers := map[string]string{}
		diags.Append(m.CustomHeaders.ElementsAs(ctx, &headers, false)...)
		body["custom_headers"] = headers
	}
	if m.Authentication != nil {
		auth := map[string]any{
			"type":         m.Authentication.Type.ValueString(),
			"add_position": m.Authentication.AddPosition.ValueString(),
		}
		if sendCreds && creds != nil {
			auth["data"] = creds.data()
		}
		body["authentication"] = auth
	}
	return body
}

func (r *webhookResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_webhook"
}

func (r *webhookResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	writeOnly := func(desc string, sensitive bool) schema.StringAttribute {
		return schema.StringAttribute{
			Optional:            true,
			WriteOnly:           true,
			Sensitive:           sensitive,
			MarkdownDescription: desc,
			Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
		}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A webhook, which sends HTTP requests to an external endpoint when Zendesk events occur " +
			"or when a trigger or automation calls it. Optional attributes left out of the configuration keep the " +
			"value Zendesk has, except `authentication`, which is removed when left out.\n\n" +
			"Credentials are write-only attributes (Terraform or OpenTofu 1.11 or later): they're sent to Zendesk " +
			"but never stored in state or plan files. They're sent when the webhook is created, when " +
			"`authentication` is added or its `type` changes, and when `authentication_version` changes. Changing " +
			"only a credential's value doesn't change the plan, so change `authentication_version` with it. The " +
			"signing secret isn't exposed.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The webhook ID, a string such as `01EJFTSCC78X5V07NPY2MHR00M`.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The webhook's name.",
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"description": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Description. Left as Zendesk has it when omitted; set `\"\"` to clear it.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"endpoint": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The URL the webhook sends requests to. Use HTTPS when the webhook has authentication.",
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"http_method": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The HTTP method: `GET`, `POST`, `PUT`, `PATCH` or `DELETE`. Webhooks that " +
					"subscribe to Zendesk events must use `POST`.",
				Validators: []validator.String{stringvalidator.OneOf("GET", "POST", "PUT", "PATCH", "DELETE")},
			},
			"request_format": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The format of the request body: `json`, `xml` or `form_encoded`. Webhooks " +
					"that subscribe to Zendesk events must use `json`.",
				Validators: []validator.String{stringvalidator.OneOf("json", "xml", "form_encoded")},
			},
			"status": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "`active` or `inactive`. Inactive webhooks send no requests.",
				Validators:          []validator.String{stringvalidator.OneOf("active", "inactive")},
			},
			"subscriptions": schema.SetAttribute{
				ElementType: types.StringType,
				Optional:    true,
				Computed:    true,
				MarkdownDescription: "What the webhook responds to. Set `[\"conditional_ticket_events\"]`, alone, to " +
					"call it from triggers and automations; or set Zendesk event types, such as " +
					"`zen:event-type:user.deleted`, to send those events. Left as Zendesk has it when omitted.",
				PlanModifiers: []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
			},
			"custom_headers": schema.MapAttribute{
				ElementType: types.StringType,
				Optional:    true,
				Computed:    true,
				MarkdownDescription: "Extra HTTP headers sent with every request, for non-secret information. Put " +
					"credentials in `authentication` instead. Left as Zendesk has it when omitted; set `{}` to remove " +
					"all custom headers.",
				PlanModifiers: []planmodifier.Map{mapplanmodifier.UseStateForUnknown()},
			},
			"authentication": schema.SingleNestedAttribute{
				Optional: true,
				MarkdownDescription: "How the webhook authenticates to the endpoint. Leaving it out means no " +
					"authentication: removing it deletes the webhook's authentication in Zendesk.",
				Attributes: map[string]schema.Attribute{
					"type": schema.StringAttribute{
						Required: true,
						MarkdownDescription: "`basic_auth` (needs `username` and `password`), `bearer_token` (needs " +
							"`token`) or `api_key` (needs `header_name` and `header_value`). Changing it sends the new " +
							"credentials.",
						Validators: []validator.String{stringvalidator.OneOf(ruleAuthBasic, ruleAuthBearer, ruleAuthAPIKey)},
					},
					"add_position": schema.StringAttribute{
						Required:            true,
						MarkdownDescription: "Where the credentials go in the request. Zendesk documents only `header`.",
						Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
					},
					"username": writeOnly("The user name, for `basic_auth`. Write-only.", false),
					"password": writeOnly("The password, for `basic_auth`. Write-only and sensitive.", true),
					"token":    writeOnly("The bearer token, for `bearer_token`. Write-only and sensitive.", true),
					"header_name": writeOnly("The name of the header that carries the key, for `api_key`. "+
						"Write-only.", false),
					"header_value": writeOnly("The key sent in that header, for `api_key`. Write-only and sensitive.", true),
				},
			},
			"authentication_version": schema.Int64Attribute{
				Optional: true,
				MarkdownDescription: "Any number. Changing it sends the credentials in `authentication` to Zendesk " +
					"again, for example after rotating them. Without a change here (or to the authentication " +
					"`type`), updates keep the credentials Zendesk has.",
				Validators: []validator.Int64{int64validator.AlsoRequires(path.MatchRoot("authentication"))},
			},
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Read: true, Update: true, Delete: true}),
		},
	}
}

func (r *webhookResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

// ruleWebhookAuth reads authentication from a plan, state or config
// as an object, which may be null or unknown.
func ruleWebhookAuth(ctx context.Context, get func(context.Context, path.Path, any) diag.Diagnostics, diags *diag.Diagnostics) (types.Object, *webhookAuthModel) {
	var obj types.Object
	diags.Append(get(ctx, path.Root("authentication"), &obj)...)
	if !known(obj) {
		return obj, nil
	}
	var m webhookAuthModel
	diags.Append(obj.As(ctx, &m, basetypes.ObjectAsOptions{})...)
	return obj, &m
}

func (r *webhookResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	_, auth := ruleWebhookAuth(ctx, req.Config.GetAttribute, &resp.Diagnostics)
	if auth != nil && known(auth.Type) {
		allowed := ruleAuthCredentials[auth.Type.ValueString()]
		for _, name := range ruleAuthCredentialNames {
			if known(auth.credential(name)) && !ruleContains(allowed, name) {
				resp.Diagnostics.AddAttributeError(path.Root("authentication").AtName(name), "Unexpected "+name,
					fmt.Sprintf("%s isn't used with type = %q, which takes %s.", name, auth.Type.ValueString(),
						strings.Join(allowed, " and ")))
			}
		}
	}

	var subs types.Set
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("subscriptions"), &subs)...)
	if !known(subs) {
		return
	}
	var names []types.String
	resp.Diagnostics.Append(subs.ElementsAs(ctx, &names, false)...)
	trigger, events := false, false
	for _, n := range names {
		switch {
		case !known(n):
			return
		case n.ValueString() == ruleWebhookTriggerSubscription:
			trigger = true
		default:
			events = true
		}
	}
	if trigger && events {
		resp.Diagnostics.AddAttributeError(path.Root("subscriptions"), "conditional_ticket_events must be alone",
			"A webhook called by triggers and automations subscribes only to conditional_ticket_events. Use a separate "+
				"webhook for Zendesk event types.")
	}
	if events {
		var method, format types.String
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("http_method"), &method)...)
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("request_format"), &format)...)
		if known(method) && method.ValueString() != "POST" {
			resp.Diagnostics.AddAttributeError(path.Root("http_method"), "Event webhooks must use POST",
				"Webhooks that subscribe to Zendesk event types must use http_method = \"POST\".")
		}
		if known(format) && format.ValueString() != "json" {
			resp.Diagnostics.AddAttributeError(path.Root("request_format"), "Event webhooks must use json",
				"Webhooks that subscribe to Zendesk event types must use request_format = \"json\".")
		}
	}
}

func ruleContains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// ruleWebhookSendsCreds reports whether an apply sends the credentials:
// on create, when authentication is added or its type changes, and when
// authentication_version changes.
func ruleWebhookSendsCreds(planAuth, stateAuth *webhookAuthModel, planVersion, stateVersion types.Int64, creating bool) bool {
	if planAuth == nil {
		return false
	}
	if creating || stateAuth == nil {
		return true
	}
	return !planAuth.Type.Equal(stateAuth.Type) || !planVersion.Equal(stateVersion)
}

func (r *webhookResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	creating := req.State.Raw.IsNull()
	planObj, planAuth := ruleWebhookAuth(ctx, req.Plan.GetAttribute, &resp.Diagnostics)
	_, cfgAuth := ruleWebhookAuth(ctx, req.Config.GetAttribute, &resp.Diagnostics)
	if planObj.IsUnknown() || planAuth == nil || cfgAuth == nil || !known(planAuth.Type) {
		return
	}
	var planVersion, stateVersion types.Int64
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("authentication_version"), &planVersion)...)
	var stateAuth *webhookAuthModel
	if !creating {
		_, stateAuth = ruleWebhookAuth(ctx, req.State.GetAttribute, &resp.Diagnostics)
		resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("authentication_version"), &stateVersion)...)
	}
	if resp.Diagnostics.HasError() || planVersion.IsUnknown() {
		return
	}
	if !ruleWebhookSendsCreds(planAuth, stateAuth, planVersion, stateVersion, creating) {
		return
	}
	for _, name := range ruleAuthCredentials[planAuth.Type.ValueString()] {
		if cfgAuth.credential(name).IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root("authentication").AtName(name), "Missing "+name,
				fmt.Sprintf("This apply sends the webhook's credentials to Zendesk (the webhook or its authentication "+
					"is new, the type changed, or authentication_version changed), and type = %q needs %s. Set it "+
					"in the configuration; it isn't stored in state.", planAuth.Type.ValueString(), name))
		}
	}
}

func (r *webhookResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan webhookModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	_, creds := ruleWebhookAuth(ctx, req.Config.GetAttribute, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Create, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	body := plan.body(ctx, creds, true, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	name, endpoint := plan.Name.ValueString(), plan.Endpoint.ValueString()
	w, err := createObject(ctx, r.client, zendesk.Webhooks, body,
		func(w zendesk.Webhook) bool { return w.Name == name && w.Endpoint == endpoint },
		func(w zendesk.Webhook) string { return w.CreatedAt },
		func(w zendesk.Webhook) string { return w.ID })
	if err != nil {
		ruleAddAPIError(&resp.Diagnostics, fmt.Sprintf("Creating webhook %q failed", name), err, ruleWebhookHint(err))
		return
	}
	plan.fromAPI(ctx, w, true, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *webhookResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state webhookModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Read, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	id := state.ID.ValueString()
	w, err := zendesk.Find[zendesk.Webhook](ctx, r.client, zendesk.Webhooks, id)
	if zendesk.IsNotFound(err) {
		removedWarning(&resp.Diagnostics, fmt.Sprintf("Webhook %s", id))
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Reading webhook %s failed", id), err)
		return
	}
	state.fromAPI(ctx, w, false, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *webhookResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan, state webhookModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	_, creds := ruleWebhookAuth(ctx, req.Config.GetAttribute, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Update, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	id := plan.ID.ValueString()
	send := ruleWebhookSendsCreds(plan.Authentication, state.Authentication, plan.AuthenticationVersion,
		state.AuthenticationVersion, false)
	body := plan.body(ctx, creds, send, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	// PUT returns 204 No Content, so the webhook is read back.
	w, err := zendesk.Update[zendesk.Webhook](ctx, r.client, zendesk.Webhooks, id, body)
	if err == nil && w == nil {
		w, err = zendesk.Read[zendesk.Webhook](ctx, r.client, zendesk.Webhooks, id)
	}
	if err != nil {
		ruleAddAPIError(&resp.Diagnostics, fmt.Sprintf("Updating webhook %s failed", id), err, ruleWebhookHint(err))
		return
	}
	plan.fromAPI(ctx, w, true, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *webhookResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state webhookModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Delete, defaultTimeout, &resp.Diagnostics)
	defer cancel()
	id := state.ID.ValueString()
	if err := zendesk.Delete(ctx, r.client, zendesk.Webhooks, id); err != nil {
		hint := ""
		if k := zendesk.KindOf(err); k == zendesk.KindInvalid || k == zendesk.KindConflict {
			hint = "If triggers or automations still call the webhook, remove it from their actions first."
		}
		ruleAddAPIError(&resp.Diagnostics, fmt.Sprintf("Deleting webhook %s failed", id), err, hint)
	}
}

func (r *webhookResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	id, err := ruleResolveStringID(ctx, r.client, zendesk.Webhooks, req.ID, "zendesk_webhook",
		func(w zendesk.Webhook) string { return w.Name },
		func(w zendesk.Webhook) string { return w.ID })
	if err != nil {
		resp.Diagnostics.AddError("Importing zendesk_webhook failed", explain(err))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}

// ruleWebhookHint explains Zendesk's webhook limit.
func ruleWebhookHint(err error) string {
	if ruleErrorCode(err) == "WebhookLimitExceeded" {
		return "The account has reached its webhook limit (trial accounts allow 10). Delete unused webhooks first."
	}
	return ""
}
