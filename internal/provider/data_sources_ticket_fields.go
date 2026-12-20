// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

var (
	_ datasource.DataSourceWithConfigure        = &ticketFieldDataSource{}
	_ datasource.DataSourceWithConfigValidators = &ticketFieldDataSource{}
	_ datasource.DataSourceWithConfigure        = &ticketFieldsDataSource{}
)

var fieldDataOptionAttrTypes = map[string]attr.Type{
	"id":      types.StringType,
	"name":    types.StringType,
	"value":   types.StringType,
	"default": types.BoolType,
}

var fieldListOptionAttrTypes = map[string]attr.Type{
	"name":  types.StringType,
	"value": types.StringType,
}

var fieldListAttrTypes = map[string]attr.Type{
	"id":                   types.StringType,
	"type":                 types.StringType,
	"title":                types.StringType,
	"active":               types.BoolType,
	"removable":            types.BoolType,
	"custom_field_options": types.ListType{ElemType: types.ObjectType{AttrTypes: fieldListOptionAttrTypes}},
}

// NewTicketFieldDataSource returns the zendesk_ticket_field data source.
func NewTicketFieldDataSource() datasource.DataSource { return &ticketFieldDataSource{} }

type ticketFieldDataSource struct {
	client *zendesk.Client
}

type ticketFieldDataModel struct {
	ID                     types.String `tfsdk:"id"`
	Title                  types.String `tfsdk:"title"`
	Type                   types.String `tfsdk:"type"`
	Key                    types.String `tfsdk:"key"`
	Description            types.String `tfsdk:"description"`
	TitleInPortal          types.String `tfsdk:"title_in_portal"`
	AgentDescription       types.String `tfsdk:"agent_description"`
	Active                 types.Bool   `tfsdk:"active"`
	Required               types.Bool   `tfsdk:"required"`
	RequiredInPortal       types.Bool   `tfsdk:"required_in_portal"`
	VisibleInPortal        types.Bool   `tfsdk:"visible_in_portal"`
	EditableInPortal       types.Bool   `tfsdk:"editable_in_portal"`
	CollapsedForAgents     types.Bool   `tfsdk:"collapsed_for_agents"`
	RegexpForValidation    types.String `tfsdk:"regexp_for_validation"`
	Tag                    types.String `tfsdk:"tag"`
	RelationshipTargetType types.String `tfsdk:"relationship_target_type"`
	Removable              types.Bool   `tfsdk:"removable"`
	CustomFieldOptions     types.List   `tfsdk:"custom_field_options"`
}

func (d *ticketFieldDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ticket_field"
}

func (d *ticketFieldDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	str := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{Computed: true, MarkdownDescription: desc}
	}
	boolean := func(desc string) schema.BoolAttribute {
		return schema.BoolAttribute{Computed: true, MarkdownDescription: desc}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "One system or custom ticket field, by ID or by title.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "The field ID. Set this or `title`.",
			},
			"title": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "The field's title, matched exactly and then without case. Must match one field.",
			},
			"type":                     str("The field type, such as `tagger` or the system type `subject`."),
			"key":                      str("The field's key, when Zendesk assigns one."),
			"description":              str("Describes the field's purpose to users."),
			"title_in_portal":          str("The title end users see in the help center."),
			"agent_description":        str("A description only agents see."),
			"active":                   boolean("Whether the field is available."),
			"required":                 boolean("Whether agents must fill the field to solve a ticket."),
			"required_in_portal":       boolean("Whether end users must fill the field to submit a request."),
			"visible_in_portal":        boolean("Whether end users see the field in the help center."),
			"editable_in_portal":       boolean("Whether end users can edit the field in the help center."),
			"collapsed_for_agents":     boolean("Whether the field is hidden with infrequently used fields."),
			"regexp_for_validation":    str("For `regexp` fields: the pattern values must match."),
			"tag":                      str("For `checkbox` fields: the tag added when the box is checked."),
			"relationship_target_type": str("For lookup fields: the type of object the field references."),
			"removable":                boolean("`false` for system fields."),
			"custom_field_options": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The options of a drop-down or multi-select field, in display order.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"id":      str("The option ID."),
					"name":    str("The name agents see."),
					"value":   str("The tag stored when the option is selected."),
					"default": boolean("Whether the option is the field's default value."),
				}},
			},
		},
	}
}

func (d *ticketFieldDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("title")),
	}
}

func (d *ticketFieldDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *ticketFieldDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	if !requireClient(d.client, &resp.Diagnostics) {
		return
	}
	var m ticketFieldDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := m.ID.ValueString()
	if id == "" {
		var err error
		id, err = fieldTicketFieldByTitle(ctx, d.client, m.Title.ValueString())
		if err != nil {
			resp.Diagnostics.AddError("Finding the ticket field failed", explain(err))
			return
		}
	}
	f, err := zendesk.Find[zendesk.TicketField](ctx, d.client, zendesk.TicketFields, id)
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Reading ticket field %s failed", id), err)
		return
	}
	opts := make([]attr.Value, 0, len(f.CustomFieldOptions))
	for _, o := range f.CustomFieldOptions {
		opts = append(opts, types.ObjectValueMust(fieldDataOptionAttrTypes, map[string]attr.Value{
			"id":      types.StringValue(zendesk.ID(o.ID)),
			"name":    types.StringValue(o.Name),
			"value":   types.StringValue(o.Value),
			"default": types.BoolValue(o.Default != nil && *o.Default),
		}))
	}
	title := types.StringValue(f.Title)
	if known(m.Title) {
		title = m.Title
	}
	m = ticketFieldDataModel{
		ID:                     types.StringValue(zendesk.ID(f.ID)),
		Title:                  title,
		Type:                   types.StringValue(f.Type),
		Key:                    fieldStringOrNull(f.Key),
		Description:            fieldString(f.Description),
		TitleInPortal:          fieldString(f.TitleInPortal),
		AgentDescription:       fieldString(f.AgentDescription),
		Active:                 types.BoolValue(f.Active),
		Required:               types.BoolValue(f.Required),
		RequiredInPortal:       types.BoolValue(f.RequiredInPortal),
		VisibleInPortal:        types.BoolValue(f.VisibleInPortal),
		EditableInPortal:       types.BoolValue(f.EditableInPortal),
		CollapsedForAgents:     types.BoolValue(f.CollapsedForAgents),
		RegexpForValidation:    fieldString(f.RegexpForValidation),
		Tag:                    fieldString(f.Tag),
		RelationshipTargetType: fieldStringOrNull(f.RelationshipTargetType),
		Removable:              types.BoolValue(f.IsRemovable()),
		CustomFieldOptions:     types.ListValueMust(types.ObjectType{AttrTypes: fieldDataOptionAttrTypes}, opts),
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// fieldTicketFieldByTitle finds the one field with a title, exactly and
// then without case. Unlike an import ID, an all-digit title is a title.
func fieldTicketFieldByTitle(ctx context.Context, c *zendesk.Client, title string) (string, error) {
	fields, err := zendesk.List[zendesk.TicketField](ctx, c, zendesk.TicketFields)
	if err != nil {
		return "", err
	}
	titleOf := func(f zendesk.TicketField) string { return f.Title }
	idOf := func(f zendesk.TicketField) string { return zendesk.ID(f.ID) }
	for _, exact := range []bool{true, false} {
		if id, ok, err := matchOne(fields, title, "zendesk_ticket_field", titleOf, idOf, exact); ok || err != nil {
			return id, err
		}
	}
	return "", fmt.Errorf("no zendesk_ticket_field has the title %q", title)
}

// NewTicketFieldsDataSource returns the zendesk_ticket_fields data source.
func NewTicketFieldsDataSource() datasource.DataSource { return &ticketFieldsDataSource{} }

type ticketFieldsDataSource struct {
	client *zendesk.Client
}

type ticketFieldsDataModel struct {
	TicketFields types.List `tfsdk:"ticket_fields"`
}

func (d *ticketFieldsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ticket_fields"
}

func (d *ticketFieldsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Every system and custom ticket field in the account, ordered by ID.",
		Attributes: map[string]schema.Attribute{
			"ticket_fields": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The ticket fields.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"id":        schema.StringAttribute{Computed: true, MarkdownDescription: "The field ID."},
						"type":      schema.StringAttribute{Computed: true, MarkdownDescription: "The field type."},
						"title":     schema.StringAttribute{Computed: true, MarkdownDescription: "The field's title."},
						"active":    schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the field is available."},
						"removable": schema.BoolAttribute{Computed: true, MarkdownDescription: "`false` for system fields."},
						"custom_field_options": schema.ListNestedAttribute{
							Computed:            true,
							MarkdownDescription: "The options of a drop-down or multi-select field, in display order; empty for other types.",
							NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
								"name":  schema.StringAttribute{Computed: true, MarkdownDescription: "The name agents see."},
								"value": schema.StringAttribute{Computed: true, MarkdownDescription: "The tag stored when the option is selected."},
							}},
						},
					},
				},
			},
		},
	}
}

func (d *ticketFieldsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *ticketFieldsDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	if !requireClient(d.client, &resp.Diagnostics) {
		return
	}
	fields, err := zendesk.List[zendesk.TicketField](ctx, d.client, zendesk.TicketFields)
	if err != nil {
		addAPIError(&resp.Diagnostics, "Listing ticket fields failed", err)
		return
	}
	optType := types.ObjectType{AttrTypes: fieldListOptionAttrTypes}
	vals := make([]attr.Value, 0, len(fields))
	for _, f := range fields {
		opts := make([]attr.Value, 0, len(f.CustomFieldOptions))
		for _, o := range f.CustomFieldOptions {
			opts = append(opts, types.ObjectValueMust(fieldListOptionAttrTypes, map[string]attr.Value{
				"name":  types.StringValue(o.Name),
				"value": types.StringValue(o.Value),
			}))
		}
		vals = append(vals, types.ObjectValueMust(fieldListAttrTypes, map[string]attr.Value{
			"id":                   types.StringValue(zendesk.ID(f.ID)),
			"type":                 types.StringValue(f.Type),
			"title":                types.StringValue(f.Title),
			"active":               types.BoolValue(f.Active),
			"removable":            types.BoolValue(f.IsRemovable()),
			"custom_field_options": types.ListValueMust(optType, opts),
		}))
	}
	list, diags := types.ListValue(types.ObjectType{AttrTypes: fieldListAttrTypes}, vals)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &ticketFieldsDataModel{TicketFields: list})...)
}
