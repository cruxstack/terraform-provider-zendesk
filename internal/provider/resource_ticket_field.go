// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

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
	_ resource.ResourceWithConfigure      = &ticketFieldResource{}
	_ resource.ResourceWithImportState    = &ticketFieldResource{}
	_ resource.ResourceWithModifyPlan     = &ticketFieldResource{}
	_ resource.ResourceWithValidateConfig = &ticketFieldResource{}
)

var (
	fieldTicketOptionTypes = []string{"tagger", "multiselect"}
	fieldTicketLookupTypes = []string{"lookup", "multi_lookup"}
)

// NewTicketFieldResource returns the zendesk_ticket_field resource.
func NewTicketFieldResource() resource.Resource { return &ticketFieldResource{} }

type ticketFieldResource struct {
	client *zendesk.Client
}

type ticketFieldModel struct {
	ID                     types.String   `tfsdk:"id"`
	Type                   types.String   `tfsdk:"type"`
	Key                    types.String   `tfsdk:"key"`
	Title                  types.String   `tfsdk:"title"`
	Description            types.String   `tfsdk:"description"`
	TitleInPortal          types.String   `tfsdk:"title_in_portal"`
	AgentDescription       types.String   `tfsdk:"agent_description"`
	Active                 types.Bool     `tfsdk:"active"`
	Required               types.Bool     `tfsdk:"required"`
	RequiredInPortal       types.Bool     `tfsdk:"required_in_portal"`
	VisibleInPortal        types.Bool     `tfsdk:"visible_in_portal"`
	EditableInPortal       types.Bool     `tfsdk:"editable_in_portal"`
	CollapsedForAgents     types.Bool     `tfsdk:"collapsed_for_agents"`
	RegexpForValidation    types.String   `tfsdk:"regexp_for_validation"`
	Tag                    types.String   `tfsdk:"tag"`
	CustomFieldOptions     types.List     `tfsdk:"custom_field_options"`
	RelationshipTargetType types.String   `tfsdk:"relationship_target_type"`
	RelationshipFilter     types.String   `tfsdk:"relationship_filter"`
	Removable              types.Bool     `tfsdk:"removable"`
	Timeouts               timeouts.Value `tfsdk:"timeouts"`
}

func (m *ticketFieldModel) fromAPI(f *zendesk.TicketField) {
	m.ID = types.StringValue(zendesk.ID(f.ID))
	m.Type = types.StringValue(f.Type)
	m.Key = fieldStringOrNull(f.Key)
	m.Title = types.StringValue(fieldRawOr(f.RawTitle, f.Title))
	m.Description = types.StringValue(fieldRawOrPtr(f.RawDescription, f.Description))
	m.TitleInPortal = types.StringValue(fieldRawOrPtr(f.RawTitleInPortal, f.TitleInPortal))
	m.AgentDescription = fieldString(f.AgentDescription)
	m.Active = types.BoolValue(f.Active)
	m.Required = types.BoolValue(f.Required)
	m.RequiredInPortal = types.BoolValue(f.RequiredInPortal)
	m.VisibleInPortal = types.BoolValue(f.VisibleInPortal)
	m.EditableInPortal = types.BoolValue(f.EditableInPortal)
	m.CollapsedForAgents = types.BoolValue(f.CollapsedForAgents)
	m.RegexpForValidation = fieldString(f.RegexpForValidation)
	m.Tag = fieldString(f.Tag)
	m.CustomFieldOptions = fieldOptionsState(f.CustomFieldOptions, f.Type, fieldTicketOptionTypes, true)
	m.RelationshipTargetType = fieldStringOrNull(f.RelationshipTargetType)
	m.RelationshipFilter = fieldJSONState(f.RelationshipFilter, m.RelationshipFilter)
	m.Removable = types.BoolValue(f.IsRemovable())
}

func (m *ticketFieldModel) rules() fieldTypeRules {
	return fieldTypeRules{
		Type:                   m.Type,
		Options:                m.CustomFieldOptions,
		Tag:                    m.Tag,
		RegexpForValidation:    m.RegexpForValidation,
		RelationshipTargetType: m.RelationshipTargetType,
		RelationshipFilter:     m.RelationshipFilter,
		OptionTypes:            fieldTicketOptionTypes,
		LookupTypes:            fieldTicketLookupTypes,
	}
}

// createBody sends every known value the field's type accepts.
func (m *ticketFieldModel) createBody() map[string]any {
	t := m.Type.ValueString()
	body := map[string]any{"type": t, "title": m.Title.ValueString()}
	putString(body, "description", m.Description)
	putString(body, "title_in_portal", m.TitleInPortal)
	putString(body, "agent_description", m.AgentDescription)
	putBool(body, "active", m.Active)
	putBool(body, "required", m.Required)
	putBool(body, "required_in_portal", m.RequiredInPortal)
	putBool(body, "visible_in_portal", m.VisibleInPortal)
	putBool(body, "editable_in_portal", m.EditableInPortal)
	putBool(body, "collapsed_for_agents", m.CollapsedForAgents)
	if t == "regexp" {
		putString(body, "regexp_for_validation", m.RegexpForValidation)
	}
	if t == "checkbox" {
		putString(body, "tag", m.Tag)
	}
	if fieldContains(fieldTicketLookupTypes, t) {
		putString(body, "relationship_target_type", m.RelationshipTargetType)
		fieldPutJSON(body, "relationship_filter", m.RelationshipFilter)
	}
	if fieldContains(fieldTicketOptionTypes, t) && known(m.CustomFieldOptions) {
		body["custom_field_options"] = fieldOptionsBody(fieldOptionsFromList(m.CustomFieldOptions), nil, true)
	}
	return body
}

// updateBody sends the values that differ from state.
func (m *ticketFieldModel) updateBody(state *ticketFieldModel) map[string]any {
	t := state.Type.ValueString()
	body := map[string]any{}
	fieldPutChangedString(body, "title", m.Title, state.Title)
	fieldPutChangedString(body, "description", m.Description, state.Description)
	fieldPutChangedString(body, "title_in_portal", m.TitleInPortal, state.TitleInPortal)
	if _, ok := body["title"]; ok && known(m.TitleInPortal) {
		// Zendesk may copy a new title into title_in_portal unless it is sent.
		body["title_in_portal"] = m.TitleInPortal.ValueString()
	}
	fieldPutChangedString(body, "agent_description", m.AgentDescription, state.AgentDescription)
	fieldPutChangedBool(body, "active", m.Active, state.Active)
	fieldPutChangedBool(body, "required", m.Required, state.Required)
	fieldPutChangedBool(body, "required_in_portal", m.RequiredInPortal, state.RequiredInPortal)
	fieldPutChangedBool(body, "visible_in_portal", m.VisibleInPortal, state.VisibleInPortal)
	fieldPutChangedBool(body, "editable_in_portal", m.EditableInPortal, state.EditableInPortal)
	fieldPutChangedBool(body, "collapsed_for_agents", m.CollapsedForAgents, state.CollapsedForAgents)
	if t == "regexp" {
		fieldPutChangedString(body, "regexp_for_validation", m.RegexpForValidation, state.RegexpForValidation)
	}
	if t == "checkbox" {
		fieldPutChangedString(body, "tag", m.Tag, state.Tag)
	}
	if fieldContains(fieldTicketLookupTypes, t) {
		fieldPutChangedJSON(body, "relationship_filter", m.RelationshipFilter, state.RelationshipFilter)
	}
	if fieldOptionsChanged(m.CustomFieldOptions, state.CustomFieldOptions) {
		body["custom_field_options"] = fieldOptionsBody(fieldOptionsFromList(m.CustomFieldOptions),
			fieldOptionIDs(state.CustomFieldOptions), true)
	}
	return body
}

func (r *ticketFieldResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ticket_field"
}

func (r *ticketFieldResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	quoted := make([]string, len(zendesk.TicketFieldCustomTypes))
	for i, t := range zendesk.TicketFieldCustomTypes {
		quoted[i] = "`" + t + "`"
	}
	optStr := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{
			Optional:            true,
			Computed:            true,
			MarkdownDescription: desc,
			PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
		}
	}
	optBool := func(desc string) schema.BoolAttribute {
		return schema.BoolAttribute{
			Optional:            true,
			Computed:            true,
			MarkdownDescription: desc,
			PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
		}
	}
	target, filter := fieldRelationshipSchemas("`lookup` and `multi_lookup`")
	tag := optStr("For `checkbox` fields: a lowercase tag added to tickets when the box is checked. Not allowed for " +
		"other types. A tag can't be used by another field or option. Left as Zendesk has it when omitted; " +
		"set `\"\"` to clear it.")
	tag.Validators = []validator.String{fieldLowercaseValidator{}}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A custom ticket field, or a system ticket field brought under management by import. " +
			"Optional attributes left out of the configuration keep the value Zendesk has. Position isn't managed; " +
			"ticket forms set the order of their fields. Destroying a system field (`removable = false`) only " +
			"removes it from state.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The field ID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"type": schema.StringAttribute{
				Required: true,
				MarkdownDescription: fmt.Sprintf("The field type: one of %s for a custom field. Imported system "+
					"fields keep their system type. Changing it replaces the field, which deletes its values from "+
					"tickets.", strings.Join(quoted, ", ")),
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"key": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The field's key, when Zendesk assigns one. System-managed fields use a `standard::` prefix.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"title": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The title agents see. A dynamic content placeholder is kept as written.",
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"description": optStr("Describes the field's purpose to users. Left as Zendesk has it when omitted; " +
				"set `\"\"` to clear it."),
			"title_in_portal": optStr("The title end users see in the help center. Left as Zendesk has it when " +
				"omitted; Zendesk uses `title` until it's set, so a new `title` may change it."),
			"agent_description": optStr("A description only agents see. Left as Zendesk has it when omitted; set " +
				"`\"\"` to clear it."),
			"active":   optBool("Whether the field is available. Left as Zendesk has it when omitted; new fields are active."),
			"required": optBool("Whether agents must fill the field to solve a ticket. Left as Zendesk has it when omitted."),
			"required_in_portal": optBool("Whether end users must fill the field to submit a request. Left as " +
				"Zendesk has it when omitted."),
			"visible_in_portal": optBool("Whether end users see the field in the help center. Left as Zendesk has " +
				"it when omitted. End users can fill the field only when it's also `editable_in_portal`."),
			"editable_in_portal": optBool("Whether end users can edit the field in the help center. Left as " +
				"Zendesk has it when omitted."),
			"collapsed_for_agents": optBool("Whether the field is hidden with infrequently used fields in the " +
				"agent interface (classic interface only). Left as Zendesk has it when omitted."),
			"regexp_for_validation": optStr("For `regexp` fields: the pattern values must match. Not allowed for " +
				"other types. Left as Zendesk has it when omitted."),
			"tag":                      tag,
			"custom_field_options":     fieldOptionsSchema(true, fieldTicketOptionTypes, "tickets and macros"),
			"relationship_target_type": target,
			"relationship_filter":      filter,
			"removable": schema.BoolAttribute{
				Computed:            true,
				MarkdownDescription: "`false` for system fields, which Zendesk doesn't delete.",
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Read: true, Update: true, Delete: true}),
		},
	}
}

func (r *ticketFieldResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *ticketFieldResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg ticketFieldModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	cfg.rules().validate(&resp.Diagnostics)
}

func (r *ticketFieldResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	if req.State.Raw.IsNull() {
		var cfg ticketFieldModel
		resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
		if resp.Diagnostics.HasError() {
			return
		}
		if known(cfg.Type) && !fieldContains(zendesk.TicketFieldCustomTypes, cfg.Type.ValueString()) {
			resp.Diagnostics.AddAttributeError(path.Root("type"), "Not a custom ticket field type",
				fmt.Sprintf("Zendesk creates custom fields of type %s. System fields such as %q can only be imported.",
					strings.Join(zendesk.TicketFieldCustomTypes, ", "), cfg.Type.ValueString()))
		}
		cfg.rules().validateCreate(&resp.Diagnostics)
		return
	}
	var plan, state ticketFieldModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Zendesk shows title to end users until title_in_portal is set on its
	// own, so a new title may change an unconfigured title_in_portal.
	var cfgPortal types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("title_in_portal"), &cfgPortal)...)
	if cfgPortal.IsNull() && known(plan.Title) && !plan.Title.Equal(state.Title) && state.TitleInPortal.Equal(state.Title) {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("title_in_portal"), types.StringUnknown())...)
	}
	opts, removed := fieldPlanOptions(plan.CustomFieldOptions, state.CustomFieldOptions, true)
	if !opts.Equal(plan.CustomFieldOptions) {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("custom_field_options"), opts)...)
	}
	fieldWarnRemovedOptions(&resp.Diagnostics, fmt.Sprintf("ticket field %q", state.Title.ValueString()),
		"tickets and macros", removed)
}

func (r *ticketFieldResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan ticketFieldModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Create, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	title, typ := plan.Title.ValueString(), plan.Type.ValueString()
	f, err := createObject(ctx, r.client, zendesk.TicketFields, plan.createBody(),
		func(f zendesk.TicketField) bool {
			return f.Type == typ && (f.Title == title || fieldRawOr(f.RawTitle, f.Title) == title)
		},
		func(f zendesk.TicketField) string { return f.CreatedAt },
		func(f zendesk.TicketField) string { return zendesk.ID(f.ID) })
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Creating ticket field %q failed", title), err)
		return
	}
	plan.fromAPI(f)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *ticketFieldResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state ticketFieldModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Read, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	id := state.ID.ValueString()
	f, err := zendesk.Find[zendesk.TicketField](ctx, r.client, zendesk.TicketFields, id)
	if zendesk.IsNotFound(err) {
		removedWarning(&resp.Diagnostics, fmt.Sprintf("Ticket field %s", id))
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Reading ticket field %s failed", id), err)
		return
	}
	state.fromAPI(f)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *ticketFieldResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan, state ticketFieldModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Update, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	id := state.ID.ValueString()
	var f *zendesk.TicketField
	var err error
	if body := plan.updateBody(&state); len(body) > 0 {
		f, err = zendesk.Update[zendesk.TicketField](ctx, r.client, zendesk.TicketFields, id, body)
	}
	if err == nil && f == nil {
		f, err = zendesk.Read[zendesk.TicketField](ctx, r.client, zendesk.TicketFields, id)
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Updating ticket field %s failed", id), err)
		return
	}
	plan.fromAPI(f)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *ticketFieldResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state ticketFieldModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueString()
	if known(state.Removable) && !state.Removable.ValueBool() {
		resp.Diagnostics.AddWarning("The system ticket field was only removed from state",
			fmt.Sprintf("Ticket field %s (%s) is a system field, which Zendesk doesn't delete. It keeps its "+
				"current settings.", id, state.Title.ValueString()))
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Delete, defaultTimeout, &resp.Diagnostics)
	defer cancel()
	if err := zendesk.Delete(ctx, r.client, zendesk.TicketFields, id); err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Deleting ticket field %s failed", id), err)
	}
}

func (r *ticketFieldResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	id, err := resolveImportID(ctx, r.client, zendesk.TicketFields, req.ID, "zendesk_ticket_field",
		func(f zendesk.TicketField) string { return f.Title },
		func(f zendesk.TicketField) string { return zendesk.ID(f.ID) })
	if err != nil {
		resp.Diagnostics.AddError("Importing zendesk_ticket_field failed", explain(err))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}
