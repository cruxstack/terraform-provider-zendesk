// Copyright (c) Cruxstack
// SPDX-License-Identifier: MPL-2.0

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
	_ datasource.DataSourceWithConfigure        = &macroDataSource{}
	_ datasource.DataSourceWithConfigValidators = &macroDataSource{}
	_ datasource.DataSourceWithConfigure        = &macrosDataSource{}
)

var ruleMacroActionAttrTypes = map[string]attr.Type{
	"field":           types.StringType,
	"custom_field_id": types.StringType,
	"value":           types.StringType,
	"values":          types.ListType{ElemType: types.StringType},
}

var ruleMacroSummaryAttrTypes = map[string]attr.Type{
	"id":          types.StringType,
	"title":       types.StringType,
	"description": types.StringType,
	"active":      types.BoolType,
	"default":     types.BoolType,
	"position":    types.Int64Type,
	"restriction": types.ObjectType{AttrTypes: ruleRestrictionAttrTypes},
}

func ruleRestrictionDataSchema() schema.SingleNestedAttribute {
	return schema.SingleNestedAttribute{
		Computed: true,
		MarkdownDescription: "Who can apply the macro. Both attributes are null when every agent can apply the " +
			"macro.",
		Attributes: map[string]schema.Attribute{
			"group_ids": schema.SetAttribute{
				ElementType:         types.StringType,
				Computed:            true,
				MarkdownDescription: "The IDs of the groups whose agents can apply the macro.",
			},
			"user_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The ID of the agent whose personal macro this is.",
			},
		},
	}
}

func ruleMacroActionsValue(api []zendesk.RuleAction) (types.List, error) {
	items := ruleMacroActionsFromAPI(api, nil, false)
	vals := make([]attr.Value, len(items))
	for i, a := range items {
		values := types.ListNull(types.StringType)
		if a.Values != nil {
			elems := make([]attr.Value, len(a.Values))
			for j, v := range a.Values {
				elems[j] = v
			}
			values = types.ListValueMust(types.StringType, elems)
		}
		vals[i] = types.ObjectValueMust(ruleMacroActionAttrTypes, map[string]attr.Value{
			"field": a.Field, "custom_field_id": a.CustomFieldID, "value": a.Value, "values": values,
		})
	}
	l, diags := types.ListValue(types.ObjectType{AttrTypes: ruleMacroActionAttrTypes}, vals)
	if diags.HasError() {
		return l, fmt.Errorf("building actions: %v", diags)
	}
	return l, nil
}

// NewMacroDataSource returns the zendesk_macro data source.
func NewMacroDataSource() datasource.DataSource { return &macroDataSource{} }

type macroDataSource struct {
	client *zendesk.Client
}

type macroDataModel struct {
	ID          types.String `tfsdk:"id"`
	Title       types.String `tfsdk:"title"`
	Description types.String `tfsdk:"description"`
	Active      types.Bool   `tfsdk:"active"`
	Default     types.Bool   `tfsdk:"default"`
	Position    types.Int64  `tfsdk:"position"`
	Restriction types.Object `tfsdk:"restriction"`
	Actions     types.List   `tfsdk:"actions"`
}

func (d *macroDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_macro"
}

func (d *macroDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "One macro, active or inactive, by ID or by title.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "The macro ID. Set this or `title`.",
			},
			"title": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "The macro's title, matched exactly and then without case. Must match one macro. " +
					"Dynamic content placeholders are matched as written.",
			},
			"description": schema.StringAttribute{Computed: true, MarkdownDescription: "Description; `\"\"` when none."},
			"active":      schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether agents can apply the macro."},
			"default":     schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether this is a default macro."},
			"position":    schema.Int64Attribute{Computed: true, MarkdownDescription: "The macro's position."},
			"restriction": ruleRestrictionDataSchema(),
			"actions": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "What the macro does to a ticket, in order, in the form `zendesk_macro` takes.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"field": schema.StringAttribute{
							Computed:            true,
							MarkdownDescription: "The field the action sets; null for custom ticket fields.",
						},
						"custom_field_id": schema.StringAttribute{
							Computed:            true,
							MarkdownDescription: "The custom ticket field the action sets, if any.",
						},
						"value": schema.StringAttribute{
							Computed:            true,
							MarkdownDescription: "The value, as a string; null when Zendesk stores a list.",
						},
						"values": schema.ListAttribute{
							ElementType:         types.StringType,
							Computed:            true,
							MarkdownDescription: "The value, when Zendesk stores a list.",
						},
					},
				},
			},
		},
	}
}

func (d *macroDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("title")),
	}
}

func (d *macroDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *macroDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	if !requireClient(d.client, &resp.Diagnostics) {
		return
	}
	var m macroDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := m.ID.ValueString()
	if id == "" {
		var err error
		id, err = resolveImportID(ctx, d.client, zendesk.Macros, m.Title.ValueString(), "zendesk_macro",
			func(m zendesk.Macro) string { return m.DisplayTitle() },
			func(m zendesk.Macro) string { return zendesk.ID(m.ID) })
		if err != nil {
			resp.Diagnostics.AddError("Finding the macro failed", explain(err))
			return
		}
	}
	mac, err := ruleFindMacro(ctx, d.client, id)
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Reading macro %s failed", id), err)
		return
	}
	actions, err := ruleMacroActionsValue(mac.Actions)
	if err != nil {
		resp.Diagnostics.AddError(fmt.Sprintf("Reading macro %s failed", id), err.Error())
		return
	}
	m = macroDataModel{
		ID:          types.StringValue(zendesk.ID(mac.ID)),
		Title:       types.StringValue(mac.DisplayTitle()),
		Description: types.StringValue(mac.Description),
		Active:      types.BoolValue(mac.Active),
		Default:     types.BoolValue(mac.Default),
		Position:    types.Int64Value(mac.Position),
		Restriction: ruleRestrictionFromAPI(mac.Restriction),
		Actions:     actions,
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// NewMacrosDataSource returns the zendesk_macros data source.
func NewMacrosDataSource() datasource.DataSource { return &macrosDataSource{} }

type macrosDataSource struct {
	client *zendesk.Client
}

type macrosDataModel struct {
	Macros types.List `tfsdk:"macros"`
}

func (d *macrosDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_macros"
}

func (d *macrosDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Every macro in the account, active and inactive, agents' personal macros included, in " +
			"Zendesk's order (alphabetical by default). Use `zendesk_macro` for a macro's actions.",
		Attributes: map[string]schema.Attribute{
			"macros": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The macros.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"id":          schema.StringAttribute{Computed: true, MarkdownDescription: "The macro ID."},
						"title":       schema.StringAttribute{Computed: true, MarkdownDescription: "The macro's title, as configured."},
						"description": schema.StringAttribute{Computed: true, MarkdownDescription: "Description; `\"\"` when none."},
						"active":      schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether agents can apply the macro."},
						"default":     schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether this is a default macro."},
						"position":    schema.Int64Attribute{Computed: true, MarkdownDescription: "The macro's position."},
						"restriction": ruleRestrictionDataSchema(),
					},
				},
			},
		},
	}
}

func (d *macrosDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *macrosDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	if !requireClient(d.client, &resp.Diagnostics) {
		return
	}
	macros, err := zendesk.List[zendesk.Macro](ctx, d.client, zendesk.Macros)
	if err != nil {
		addAPIError(&resp.Diagnostics, "Listing macros failed", err)
		return
	}
	vals := make([]attr.Value, 0, len(macros))
	for _, m := range macros {
		vals = append(vals, types.ObjectValueMust(ruleMacroSummaryAttrTypes, map[string]attr.Value{
			"id":          types.StringValue(zendesk.ID(m.ID)),
			"title":       types.StringValue(m.DisplayTitle()),
			"description": types.StringValue(m.Description),
			"active":      types.BoolValue(m.Active),
			"default":     types.BoolValue(m.Default),
			"position":    types.Int64Value(m.Position),
			"restriction": ruleRestrictionFromAPI(m.Restriction),
		}))
	}
	list, diags := types.ListValue(types.ObjectType{AttrTypes: ruleMacroSummaryAttrTypes}, vals)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &macrosDataModel{Macros: list})...)
}
