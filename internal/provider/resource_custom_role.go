// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"fmt"
	"slices"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

var (
	_ resource.ResourceWithConfigure   = &acctCustomRoleResource{}
	_ resource.ResourceWithImportState = &acctCustomRoleResource{}
	_ resource.ResourceWithModifyPlan  = &acctCustomRoleResource{}
)

const acctCustomRoleHint = "Custom agent roles need the Enterprise plan or above, and changing them needs an admin " +
	"(or an agent whose role can manage roles). On other plans Zendesk refuses custom role requests."

// acctRoleReadOnly are configuration keys Zendesk derives; they are never
// sent.
var acctRoleReadOnly = []string{"chat_access", "group_access", "light_agent", "moderate_forums", "organization_notes_editing"}

// acctRoleScopes are the scopes a role can have on a custom object.
var acctRoleScopes = []string{"read", "update", "delete", "create"}

func acctRoleBool(key, desc string) acctField {
	return acctField{key: key, kind: acctBoolField, desc: desc}
}

func acctRoleEnum(key, desc string, oneOf ...string) acctField {
	return acctField{key: key, kind: acctStringField, desc: desc, oneOf: oneOf}
}

// acctRolePermissions are the writable permissions of a role's
// configuration, other than custom_objects.
var acctRolePermissions = []acctField{
	acctRoleEnum("actions_access", "What the agent can do with actions.", "none", "workflows_and_zendesk", "all"),
	acctRoleBool("assign_agent_statuses", "Whether the agent can assign agent statuses."),
	acctRoleBool("assign_tickets_to_any_brand", "Whether the agent can assign tickets to any brand and list every brand."),
	acctRoleBool("assign_tickets_to_any_group", "Whether the agent can assign tickets to any group."),
	acctRoleEnum("brands_ticket_access", "Which brands' tickets the agent can access.", "all", "within-brands", "selected-brands"),
	acctRoleEnum("capacity_rules_access", "What the agent can do with capacity rules.", "none", "all", "view-and-assign"),
	acctRoleEnum("change_management_access", "The agent's access to change management.", "none", "view", "full"),
	acctRoleBool("delete_brands", "Whether the agent can delete brands, within the scope `manage_brands` allows."),
	acctRoleEnum("end_user_list_access", "Whether the agent can view lists of user profiles.", "full", "none"),
	acctRoleEnum("end_user_profile_access", "What the agent can do with end-user profiles.", "edit", "edit-within-org", "full", "readonly"),
	acctRoleBool("execute_it_asset_management_actions", "Whether the agent can run IT asset management actions."),
	acctRoleEnum("explore_access", "The agent's access to Explore.", "edit", "full", "none", "readonly"),
	acctRoleBool("export_views", "Whether the agent can export views."),
	acctRoleEnum("forum_access", "The agent's access to the help center community.", "edit-topics", "full", "readonly"),
	acctRoleBool("forum_access_restricted_content", "Whether the agent can access community content restricted by organization or visibility."),
	acctRoleEnum("groups_ticket_access", "Which groups' tickets the agent can access.", "all", "within-groups", "selected-groups"),
	acctRoleBool("it_asset_management_access", "Whether the agent can access IT asset management."),
	acctRoleEnum("macro_access", "What the agent can do with macros.", "full", "manage-group", "manage-personal", "readonly"),
	acctRoleBool("manage_api_credentials", "Whether the agent can manage OAuth clients, API tokens and Conversations API credentials, and view API usage."),
	acctRoleBool("manage_approval_requests", "Whether the agent can create and manage approval requests."),
	acctRoleBool("manage_automations", "Whether the agent can create and manage automations."),
	acctRoleEnum("manage_brands", "Which brands the agent can create and update: `all` includes brand settings, `member` only the brands the agent belongs to.", "all", "member", "none"),
	acctRoleBool("manage_business_rules", "Whether the agent can view business rules."),
	acctRoleBool("manage_change_management_configuration", "Whether the agent can manage change management configuration."),
	acctRoleBool("manage_contextual_workspaces", "Whether the agent can view, add and edit contextual workspaces."),
	acctRoleEnum("manage_deletion_schedules", "The agent's access to deletion schedules.", "all", "readonly", "none"),
	acctRoleBool("manage_dynamic_content", "Whether the agent can access dynamic content."),
	acctRoleBool("manage_end_user_settings", "Whether the agent can manage end-user settings."),
	acctRoleBool("manage_extensions_and_channels", "Whether the agent can manage channels and extensions."),
	acctRoleBool("manage_facebook", "Whether the agent can manage Facebook pages."),
	acctRoleBool("manage_group_memberships", "Whether the agent can create and manage group memberships."),
	acctRoleBool("manage_groups", "Whether the agent can create and modify groups."),
	acctRoleBool("manage_ip_bans", "Whether the agent can manage IP bans."),
	acctRoleBool("manage_it_asset_configuration", "Whether the agent can manage IT asset configuration."),
	acctRoleBool("manage_macro_content_suggestions", "Whether the agent can manage macro content suggestions."),
	acctRoleBool("manage_malicious_attachments", "Whether the agent can manage malicious attachments."),
	acctRoleBool("manage_organization_fields", "Whether the agent can create and manage organization fields."),
	acctRoleBool("manage_organizations", "Whether the agent can create and modify organizations."),
	acctRoleEnum("manage_roles", "Whether the agent can create and manage custom roles other than their own. It doesn't let them assign roles.", "all-except-self", "none"),
	acctRoleBool("manage_skills", "Whether the agent can create and manage skills."),
	acctRoleBool("manage_slas", "Whether the agent can create and manage SLAs."),
	acctRoleBool("manage_support_apps", "Whether the agent can manage Zendesk Support apps."),
	acctRoleBool("manage_suspended_tickets", "Whether the agent can manage suspended tickets."),
	acctRoleEnum("manage_team_members", "Whether the agent can manage team members, including other agents' role assignments.", "all-with-self-restriction", "readonly", "none"),
	acctRoleBool("manage_ticket_fields", "Whether the agent can create and manage ticket fields."),
	acctRoleBool("manage_ticket_forms", "Whether the agent can create and manage ticket forms."),
	acctRoleBool("manage_ticket_settings", "Whether the agent can manage ticket settings such as comments, attachments, followers, assignments and notifications."),
	acctRoleBool("manage_triggers", "Whether the agent can create and manage triggers."),
	acctRoleBool("manage_user_fields", "Whether the agent can create and manage user fields."),
	acctRoleBool("manage_user_own_contacts", "Whether the agent can manage their own contact information."),
	acctRoleBool("manage_user_own_forwarding_numbers", "Whether the agent can manage their own forwarding numbers."),
	acctRoleBool("manage_user_own_photo", "Whether the agent can manage their own profile photo."),
	acctRoleBool("mask_end_user_email", "Whether the agent can mask end-user email addresses."),
	acctRoleBool("mask_end_user_name", "Whether the agent can mask end-user names."),
	acctRoleBool("mask_end_user_phone", "Whether the agent can mask end-user phone numbers."),
	acctRoleBool("organization_editing", "Whether the agent can add or modify organizations."),
	acctRoleBool("read_macro_content_suggestions", "Whether the agent can read macro content suggestions."),
	acctRoleEnum("report_access", "What the agent can do with reports.", "full", "none", "readonly"),
	acctRoleBool("side_conversation_create", "Whether the agent can contribute to side conversations."),
	acctRoleEnum("ticket_access", "Which tickets the agent can access. Agents need `all` to create or edit end users in the Agent Workspace.", "all", "assigned-only", "within-groups", "within-groups-and-public-groups", "within-organization"),
	acctRoleEnum("ticket_comment_access", "What kind of comments the agent can make.", "public", "none"),
	acctRoleBool("ticket_deletion", "Whether the agent can delete tickets."),
	acctRoleBool("ticket_editing", "Whether the agent can edit ticket properties."),
	acctRoleBool("ticket_merge", "Whether the agent can merge tickets."),
	acctRoleBool("ticket_redaction", "Whether the agent can redact content from the tickets `ticket_access` allows."),
	acctRoleBool("ticket_tag_editing", "Whether the agent can edit ticket tags."),
	acctRoleBool("twitter_search_access", "Whether the agent can access X (formerly Twitter) searches."),
	acctRoleBool("update_user_own_alias", "Whether the agent can update their own alias."),
	acctRoleBool("update_user_own_name", "Whether the agent can update their own name."),
	acctRoleBool("update_user_own_signature", "Whether the agent can update their own signature."),
	acctRoleBool("use_conversational_assistance", "Whether the agent can use Admin Copilot conversational assistance."),
	acctRoleEnum("user_view_access", "What the agent can do with customer lists.", "full", "manage-group", "manage-personal", "none", "readonly"),
	acctRoleEnum("view_access", "What the agent can do with views.", "full", "manage-group", "manage-personal", "playonly", "readonly"),
	acctRoleBool("view_access_logs", "Whether the agent can view access logs."),
	acctRoleBool("view_audit_logs", "Whether the agent can view audit logs."),
	acctRoleBool("view_deleted_tickets", "Whether the agent can view deleted tickets."),
	acctRoleBool("view_filter_tickets", "Whether the agent can view and apply filters to tickets."),
	acctRoleBool("view_reduced_count", "Whether the agent can view reduced counts."),
	acctRoleBool("voice_access", "Whether the agent can answer and place calls to end users."),
	acctRoleBool("voice_dashboard_access", "Whether the agent can view call details on the Talk dashboard."),
}

var acctCustomObjectsType = types.MapType{ElemType: types.SetType{ElemType: types.StringType}}

// acctRoleConfigTypes are the attribute types of a role's configuration.
func acctRoleConfigTypes() map[string]attr.Type {
	t := acctFieldTypes(acctRolePermissions)
	t["custom_objects"] = acctCustomObjectsType
	return t
}

// NewCustomRoleResource returns the zendesk_custom_role resource.
func NewCustomRoleResource() resource.Resource { return &acctCustomRoleResource{} }

type acctCustomRoleResource struct {
	client *zendesk.Client
}

type acctCustomRoleModel struct {
	ID            types.String   `tfsdk:"id"`
	Name          types.String   `tfsdk:"name"`
	Description   types.String   `tfsdk:"description"`
	RoleType      types.Int64    `tfsdk:"role_type"`
	Configuration types.Object   `tfsdk:"configuration"`
	Timeouts      timeouts.Value `tfsdk:"timeouts"`
}

// fromAPI sets the model from a role.
func (m *acctCustomRoleModel) fromAPI(r *zendesk.CustomRole) diag.Diagnostics {
	conf, err := r.ConfigurationMap()
	if err != nil {
		var diags diag.Diagnostics
		diags.AddError(fmt.Sprintf("Decoding custom role %d failed", r.ID), err.Error())
		return diags
	}
	m.ID = types.StringValue(zendesk.ID(r.ID))
	m.Name = types.StringValue(r.Name)
	m.Description = types.StringValue(r.Description)
	m.RoleType = types.Int64Value(r.RoleType)
	vals := acctFieldValues(acctRolePermissions, conf, m.Configuration)
	vals["custom_objects"] = acctCustomObjectsValue(conf["custom_objects"])
	obj, diags := types.ObjectValue(acctRoleConfigTypes(), vals)
	m.Configuration = obj
	return diags
}

// acctCustomObjectsValue reads custom_objects: object key to scopes. A
// missing value is null.
func acctCustomObjectsValue(v any) types.Map {
	objs, ok := v.(map[string]any)
	if !ok {
		return types.MapNull(acctCustomObjectsType.ElemType)
	}
	elems := make(map[string]attr.Value, len(objs))
	for key, o := range objs {
		perm, _ := o.(map[string]any)
		raw, _ := perm["scopes"].([]any)
		scopes := make([]attr.Value, 0, len(raw))
		for _, s := range raw {
			if str, ok := s.(string); ok {
				scopes = append(scopes, types.StringValue(str))
			}
		}
		elems[key] = types.SetValueMust(types.StringType, scopes)
	}
	return types.MapValueMust(acctCustomObjectsType.ElemType, elems)
}

// acctCustomObjectsBody turns custom_objects into Zendesk's shape, scopes
// in a fixed order.
func acctCustomObjectsBody(m types.Map) map[string]any {
	out := map[string]any{}
	for key, v := range m.Elements() {
		set, ok := v.(types.Set)
		if !ok {
			continue
		}
		var scopes []string
		for _, s := range set.Elements() {
			if str, ok := s.(types.String); ok && known(str) {
				scopes = append(scopes, str.ValueString())
			}
		}
		sort.Slice(scopes, func(i, j int) bool {
			return slices.Index(acctRoleScopes, scopes[i]) < slices.Index(acctRoleScopes, scopes[j])
		})
		out[key] = map[string]any{"scopes": acctAnySlice(scopes)}
	}
	return out
}

func acctAnySlice(s []string) []any {
	out := make([]any, len(s))
	for i, v := range s {
		out[i] = v
	}
	return out
}

// acctRoleConfigBody returns the permissions cfg sets, with their planned
// values.
func acctRoleConfigBody(cfg, plan types.Object) map[string]any {
	body := acctFieldsBody(acctRolePermissions, cfg, plan)
	if c, ok := acctAttr(cfg, "custom_objects").(types.Map); ok && !c.IsNull() {
		if p, ok := acctAttr(plan, "custom_objects").(types.Map); ok && known(p) {
			body["custom_objects"] = acctCustomObjectsBody(p)
		}
	}
	return body
}

// acctRoleConfigMismatch finds the permissions sent that Zendesk didn't
// keep.
func acctRoleConfigMismatch(sent map[string]any, r *zendesk.CustomRole, plan types.Object) []acctDiff {
	conf, err := r.ConfigurationMap()
	if err != nil {
		return nil
	}
	out := acctFieldsMismatch(acctRolePermissions, "configuration.", sent, conf, plan)
	if _, ok := sent["custom_objects"]; ok {
		want, _ := acctAttr(plan, "custom_objects").(types.Map)
		if got := acctCustomObjectsValue(conf["custom_objects"]); !got.Equal(want) {
			out = append(out, acctDiff{"custom_objects", fmt.Sprintf("configuration.custom_objects: sent %s, Zendesk has %s",
				acctShow(want), acctShow(got))})
		}
	}
	return out
}

// acctScopesNeedRead requires the read scope on any custom object that has
// other scopes.
type acctScopesNeedRead struct{}

func (acctScopesNeedRead) Description(context.Context) string {
	return "each custom object with scopes includes read"
}

func (v acctScopesNeedRead) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (acctScopesNeedRead) ValidateMap(_ context.Context, req validator.MapRequest, resp *validator.MapResponse) {
	if !known(req.ConfigValue) {
		return
	}
	for key, v := range req.ConfigValue.Elements() {
		set, ok := v.(types.Set)
		if !ok || !known(set) || len(set.Elements()) == 0 {
			continue
		}
		hasRead, allKnown := false, true
		for _, s := range set.Elements() {
			str, _ := s.(types.String)
			allKnown = allKnown && known(str)
			hasRead = hasRead || str.ValueString() == "read"
		}
		if allKnown && !hasRead {
			resp.Diagnostics.AddAttributeError(req.Path.AtMapKey(key), "Custom object scopes need read",
				fmt.Sprintf("Zendesk requires the read scope when any other scope is granted on %q. Add \"read\".", key))
		}
	}
}

func (r *acctCustomRoleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_custom_role"
}

func (r *acctCustomRoleResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	confAttrs := acctFieldAttrs(acctRolePermissions)
	confAttrs["custom_objects"] = schema.MapAttribute{
		ElementType: types.SetType{ElemType: types.StringType},
		Optional:    true,
		Computed:    true,
		MarkdownDescription: "Permissions on custom objects: a map from custom object key to the scopes granted, " +
			"from " + acctQuotedList(acctRoleScopes, "and") + ". `read` is required when any other scope is " +
			"granted. The map is sent whole: objects left out of it lose their permissions. Left as Zendesk has " +
			"it when omitted.",
		Validators: []validator.Map{
			mapvalidator.ValueSetsAre(setvalidator.ValueStringsAre(stringvalidator.OneOf(acctRoleScopes...))),
			acctScopesNeedRead{},
		},
		PlanModifiers: []planmodifier.Map{mapplanmodifier.UseStateForUnknown()},
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A custom agent role: a named set of permissions to assign to agents. Custom roles " +
			"need the Enterprise plan or above. Optional attributes and permissions left out of the configuration " +
			"keep the value Zendesk has. Assigning roles to agents isn't managed here. System roles (light agent, " +
			"contributor and other roles whose `role_type` isn't `0`) can be imported to reference, but Zendesk " +
			"doesn't let them be changed or deleted: changes fail at plan time and destroying one only removes it " +
			"from state. Zendesk refuses to delete a role agents still have.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The role ID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The role's name.",
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"description": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Description. Left as Zendesk has it when omitted; set `\"\"` to clear it.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"role_type": schema.Int64Attribute{
				Computed: true,
				MarkdownDescription: "The kind of role: `0` for a custom agent role. System roles have other values: " +
					"`1` light agent, `2` chat agent, `3` contributor, `4` admin, `5` billing admin.",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"configuration": schema.SingleNestedAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "The role's permissions. Only the permissions set here are managed; the others " +
					"keep the value Zendesk has, which for a new role is Zendesk's default. When permissions are set, " +
					"an update sends the role's whole configuration as Zendesk has it with them applied, so " +
					"permissions this resource doesn't model (such as `explore_reports` and `ai_agents`) are kept.",
				Attributes:    confAttrs,
				PlanModifiers: []planmodifier.Object{objectplanmodifier.UseStateForUnknown()},
			},
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Read: true, Update: true, Delete: true}),
		},
	}
}

func (r *acctCustomRoleResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

// ModifyPlan refuses changes to system roles, and marks permissions
// Zendesk didn't report as unknown when an update sends the configuration,
// since Zendesk may fill them in.
func (r *acctCustomRoleResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || req.State.Raw.IsNull() {
		return
	}
	var plan, state, cfg acctCustomRoleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if plan.Name.Equal(state.Name) && plan.Description.Equal(state.Description) &&
		plan.Configuration.Equal(state.Configuration) {
		return
	}
	if known(state.RoleType) && state.RoleType.ValueInt64() != 0 {
		resp.Diagnostics.AddError("Zendesk doesn't let system roles change",
			fmt.Sprintf("Custom role %s (%s) is a system role (role_type %d). Keep its configuration as Zendesk has it, "+
				"or create a custom role instead.", state.ID.ValueString(), state.Name.ValueString(), state.RoleType.ValueInt64()))
		return
	}
	if !known(plan.Configuration) || !acctSetsAny(cfg.Configuration) {
		return
	}
	vals := plan.Configuration.Attributes()
	changed := false
	for k, v := range vals {
		if c := acctAttr(cfg.Configuration, k); v.IsNull() && (c == nil || c.IsNull()) {
			vals[k] = acctUnknownOf(v.Type(ctx))
			changed = true
		}
	}
	if changed {
		obj, diags := types.ObjectValue(acctRoleConfigTypes(), vals)
		resp.Diagnostics.Append(diags...)
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("configuration"), obj)...)
	}
}

// acctSetsAny reports whether a configured object sets any attribute.
func acctSetsAny(cfg types.Object) bool {
	if cfg.IsNull() || cfg.IsUnknown() {
		return false
	}
	for _, v := range cfg.Attributes() {
		if !v.IsNull() {
			return true
		}
	}
	return false
}

// acctUnknownOf returns an unknown value of a configuration attribute type.
func acctUnknownOf(t attr.Type) attr.Value {
	switch t {
	case types.BoolType:
		return types.BoolUnknown()
	case types.StringType:
		return types.StringUnknown()
	}
	return types.MapUnknown(acctCustomObjectsType.ElemType)
}

func (r *acctCustomRoleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan, cfg acctCustomRoleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Create, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	name := plan.Name.ValueString()
	body := map[string]any{"name": name}
	putString(body, "description", plan.Description)
	conf := acctRoleConfigBody(cfg.Configuration, plan.Configuration)
	if len(conf) > 0 {
		body["configuration"] = conf
	}
	role, err := createObject(ctx, r.client, zendesk.CustomRoles, body,
		func(x zendesk.CustomRole) bool { return x.Name == name },
		func(x zendesk.CustomRole) string { return x.CreatedAt },
		func(x zendesk.CustomRole) string { return zendesk.ID(x.ID) })
	if err != nil {
		acctAddAPIError(&resp.Diagnostics, fmt.Sprintf("Creating custom role %q failed", name), err, acctCustomRoleHint)
		return
	}
	planned := plan.Configuration
	resp.Diagnostics.Append(plan.fromAPI(role)...)
	diffs := acctRoleConfigMismatch(conf, role, planned)
	acctMismatch(&resp.Diagnostics, true, fmt.Sprintf("Custom role %q", name), diffs)
	plan.Configuration = acctKeepPlanned(plan.Configuration, planned, diffs)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *acctCustomRoleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state acctCustomRoleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Read, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	id := state.ID.ValueString()
	role, err := zendesk.Find[zendesk.CustomRole](ctx, r.client, zendesk.CustomRoles, id)
	if zendesk.IsNotFound(err) {
		removedWarning(&resp.Diagnostics, fmt.Sprintf("Custom role %s", id))
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		acctAddAPIError(&resp.Diagnostics, fmt.Sprintf("Reading custom role %s failed", id), err, acctCustomRoleHint)
		return
	}
	resp.Diagnostics.Append(state.fromAPI(role)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *acctCustomRoleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan, cfg acctCustomRoleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Update, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	id := plan.ID.ValueString()
	body := map[string]any{"name": plan.Name.ValueString()}
	putString(body, "description", plan.Description)
	conf := acctRoleConfigBody(cfg.Configuration, plan.Configuration)
	if len(conf) > 0 {
		// Send the whole configuration, in case Zendesk replaces it.
		current, err := zendesk.Read[zendesk.CustomRole](ctx, r.client, zendesk.CustomRoles, id)
		if err != nil {
			acctAddAPIError(&resp.Diagnostics, fmt.Sprintf("Reading custom role %s failed", id), err, acctCustomRoleHint)
			return
		}
		whole, err := current.ConfigurationMap()
		if err != nil {
			resp.Diagnostics.AddError(fmt.Sprintf("Decoding custom role %s failed", id), err.Error())
			return
		}
		for _, k := range acctRoleReadOnly {
			delete(whole, k)
		}
		for k, v := range conf {
			whole[k] = v
		}
		body["configuration"] = whole
	}
	role, err := zendesk.Update[zendesk.CustomRole](ctx, r.client, zendesk.CustomRoles, id, body)
	if err == nil && role == nil {
		role, err = zendesk.Read[zendesk.CustomRole](ctx, r.client, zendesk.CustomRoles, id)
	}
	if err != nil {
		acctAddAPIError(&resp.Diagnostics, fmt.Sprintf("Updating custom role %s failed", id), err, acctCustomRoleHint)
		return
	}
	planned := plan.Configuration
	resp.Diagnostics.Append(plan.fromAPI(role)...)
	acctMismatch(&resp.Diagnostics, false, fmt.Sprintf("Custom role %s", id), acctRoleConfigMismatch(conf, role, planned))
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *acctCustomRoleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state acctCustomRoleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueString()
	if known(state.RoleType) && state.RoleType.ValueInt64() != 0 {
		resp.Diagnostics.AddWarning("The system role was only removed from state",
			fmt.Sprintf("Custom role %s (%s) is a system role, which Zendesk doesn't delete.", id, state.Name.ValueString()))
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Delete, defaultTimeout, &resp.Diagnostics)
	defer cancel()
	err := zendesk.Delete(ctx, r.client, zendesk.CustomRoles, id)
	if zendesk.KindOf(err) == zendesk.KindInvalid {
		resp.Diagnostics.AddError(fmt.Sprintf("Deleting custom role %s failed", id), "Zendesk doesn't delete a role "+
			"that agents still have. Assign those agents another role first, then destroy again.\n\n"+explain(err))
		return
	}
	if err != nil {
		acctAddAPIError(&resp.Diagnostics, fmt.Sprintf("Deleting custom role %s failed", id), err, acctCustomRoleHint)
	}
}

func (r *acctCustomRoleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	id, err := resolveImportID(ctx, r.client, zendesk.CustomRoles, req.ID, "zendesk_custom_role",
		func(x zendesk.CustomRole) string { return x.Name },
		func(x zendesk.CustomRole) string { return zendesk.ID(x.ID) })
	if err != nil {
		hint := ""
		if k := zendesk.KindOf(err); k == zendesk.KindForbidden || k == zendesk.KindNotFound {
			hint = acctCustomRoleHint + "\n\n"
		}
		resp.Diagnostics.AddError("Importing zendesk_custom_role failed", hint+explain(err))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}
