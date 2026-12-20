// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

var (
	_ datasource.DataSourceWithConfigure        = &viewDataSource{}
	_ datasource.DataSourceWithConfigValidators = &viewDataSource{}
	_ datasource.DataSourceWithConfigure        = &viewsDataSource{}
)

var viewConditionAttrTypes = map[string]attr.Type{
	"field":           types.StringType,
	"custom_field_id": types.StringType,
	"operator":        types.StringType,
	"value":           types.StringType,
	"values":          types.ListType{ElemType: types.StringType},
}

var viewConditionsAttrTypes = map[string]attr.Type{
	"all": types.ListType{ElemType: types.ObjectType{AttrTypes: viewConditionAttrTypes}},
	"any": types.ListType{ElemType: types.ObjectType{AttrTypes: viewConditionAttrTypes}},
}

var viewDataAttrTypes = map[string]attr.Type{
	"id":          types.StringType,
	"title":       types.StringType,
	"description": types.StringType,
	"active":      types.BoolType,
	"default":     types.BoolType,
	"position":    types.Int64Type,
	"conditions":  types.ObjectType{AttrTypes: viewConditionsAttrTypes},
	"execution":   types.ObjectType{AttrTypes: viewExecutionAttrTypes},
	"restriction": types.ObjectType{AttrTypes: viewRestrictionAttrTypes},
}

func viewConditionListValue(api []zendesk.RuleCondition) types.List {
	vals := make([]attr.Value, len(api))
	for i, c := range api {
		m := ruleConditionFromAPI(c, nil)
		values := types.ListNull(types.StringType)
		if m.Values != nil {
			elems := make([]attr.Value, len(m.Values))
			for j, s := range m.Values {
				elems[j] = s
			}
			values = types.ListValueMust(types.StringType, elems)
		}
		vals[i] = types.ObjectValueMust(viewConditionAttrTypes, map[string]attr.Value{
			"field":           m.Field,
			"custom_field_id": m.CustomFieldID,
			"operator":        m.Operator,
			"value":           m.Value,
			"values":          values,
		})
	}
	return types.ListValueMust(types.ObjectType{AttrTypes: viewConditionAttrTypes}, vals)
}

func viewDataValues(v zendesk.View) map[string]attr.Value {
	return map[string]attr.Value{
		"id":          types.StringValue(zendesk.ID(v.ID)),
		"title":       types.StringValue(v.DisplayTitle()),
		"description": types.StringValue(v.Description),
		"active":      types.BoolValue(v.Active),
		"default":     types.BoolValue(v.Default),
		"position":    types.Int64Value(v.Position),
		"conditions": types.ObjectValueMust(viewConditionsAttrTypes, map[string]attr.Value{
			"all": viewConditionListValue(v.Conditions.All),
			"any": viewConditionListValue(v.Conditions.Any),
		}),
		"execution":   viewExecutionFromAPI(v.Execution, nil),
		"restriction": viewRestrictionFromAPI(v.Restriction),
	}
}

// viewDataAttributes describes a view; id and title are inputs of the
// single-view data source.
func viewDataAttributes(lookup bool) map[string]schema.Attribute {
	condition := schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
		"field": schema.StringAttribute{Computed: true, MarkdownDescription: "The field tested; null for a custom " +
			"ticket field."},
		"custom_field_id": schema.StringAttribute{Computed: true, MarkdownDescription: "The custom ticket field " +
			"tested, for `custom_fields_<id>`."},
		"operator": schema.StringAttribute{Computed: true, MarkdownDescription: "The comparison; null when there is " +
			"none."},
		"value": schema.StringAttribute{Computed: true, MarkdownDescription: "The value, as a string; null when " +
			"Zendesk stores a list or no value."},
		"values": schema.ListAttribute{ElementType: types.StringType, Computed: true, MarkdownDescription: "The value " +
			"as a list of strings, when Zendesk stores a list."},
	}}
	idDesc, titleDesc := "The view ID.", "The view's title, with dynamic content placeholders as written."
	if lookup {
		idDesc = "The view ID. Set this or `title`."
		titleDesc = "The view's title, matched exactly and then without case. Must match one view the provider's " +
			"user can see. Set this or `id`."
	}
	return map[string]schema.Attribute{
		"id":          schema.StringAttribute{Optional: lookup, Computed: true, MarkdownDescription: idDesc},
		"title":       schema.StringAttribute{Optional: lookup, Computed: true, MarkdownDescription: titleDesc},
		"description": schema.StringAttribute{Computed: true, MarkdownDescription: "Description."},
		"active":      schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether agents see the view."},
		"default":     schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether this is one of Zendesk's standard views."},
		"position":    schema.Int64Attribute{Computed: true, MarkdownDescription: "The view's position."},
		"conditions": schema.SingleNestedAttribute{
			Computed:            true,
			MarkdownDescription: "The tickets the view shows.",
			Attributes: map[string]schema.Attribute{
				"all": schema.ListNestedAttribute{Computed: true, MarkdownDescription: "Conditions that must all be met.", NestedObject: condition},
				"any": schema.ListNestedAttribute{Computed: true, MarkdownDescription: "Conditions of which one must be met.", NestedObject: condition},
			},
		},
		"execution": schema.SingleNestedAttribute{
			Computed:            true,
			MarkdownDescription: "How the view shows tickets.",
			Attributes: map[string]schema.Attribute{
				"columns": schema.ListAttribute{ElementType: types.StringType, Computed: true, MarkdownDescription: "The " +
					"columns shown, in order: system column names and custom ticket field IDs."},
				"group_by":    schema.StringAttribute{Computed: true, MarkdownDescription: "The grouping column; `\"\"` when none."},
				"group_order": schema.StringAttribute{Computed: true, MarkdownDescription: "`asc` or `desc`; `\"\"` when not grouped."},
				"sort_by":     schema.StringAttribute{Computed: true, MarkdownDescription: "The sorting column; `\"\"` when none."},
				"sort_order":  schema.StringAttribute{Computed: true, MarkdownDescription: "`asc` or `desc`; `\"\"` when not sorted."},
			},
		},
		"restriction": schema.SingleNestedAttribute{
			Computed:            true,
			MarkdownDescription: "Who can use the view; null when every agent can.",
			Attributes: map[string]schema.Attribute{
				"type": schema.StringAttribute{Computed: true, MarkdownDescription: "`Group` or `User`."},
				"ids":  schema.SetAttribute{ElementType: types.StringType, Computed: true, MarkdownDescription: "The group IDs or the user ID."},
			},
		},
	}
}

// NewViewDataSource returns the zendesk_view data source.
func NewViewDataSource() datasource.DataSource { return &viewDataSource{} }

type viewDataSource struct {
	client *zendesk.Client
}

type viewDataModel struct {
	ID          types.String `tfsdk:"id"`
	Title       types.String `tfsdk:"title"`
	Description types.String `tfsdk:"description"`
	Active      types.Bool   `tfsdk:"active"`
	Default     types.Bool   `tfsdk:"default"`
	Position    types.Int64  `tfsdk:"position"`
	Conditions  types.Object `tfsdk:"conditions"`
	Execution   types.Object `tfsdk:"execution"`
	Restriction types.Object `tfsdk:"restriction"`
}

func (d *viewDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_view"
}

func (d *viewDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "One ticket view, by ID or by title.",
		Attributes:          viewDataAttributes(true),
	}
}

func (d *viewDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("title")),
	}
}

func (d *viewDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *viewDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	if !requireClient(d.client, &resp.Diagnostics) {
		return
	}
	var m viewDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := strings.TrimSpace(m.ID.ValueString())
	if id == "" {
		views, err := zendesk.List[zendesk.View](ctx, d.client, zendesk.Views)
		if err != nil {
			addAPIError(&resp.Diagnostics, "Listing views failed", err)
			return
		}
		title := m.Title.ValueString()
		nameOf := func(v zendesk.View) string { return v.DisplayTitle() }
		idOf := func(v zendesk.View) string { return zendesk.ID(v.ID) }
		found, ok, err := matchOne(views, title, "zendesk_view", nameOf, idOf, true)
		if !ok && err == nil {
			found, ok, err = matchOne(views, title, "zendesk_view", nameOf, idOf, false)
		}
		if err == nil && !ok {
			err = fmt.Errorf("no zendesk_view has the title %q", title)
		}
		if err != nil {
			resp.Diagnostics.AddError("Finding the view failed", err.Error())
			return
		}
		id = found
	}
	v, err := zendesk.FindView(ctx, d.client, id)
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Reading view %s failed", id), err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, viewDataModelOf(*v))...)
}

func viewDataModelOf(v zendesk.View) *viewDataModel {
	vals := viewDataValues(v)
	return &viewDataModel{
		ID:          vals["id"].(types.String),
		Title:       vals["title"].(types.String),
		Description: vals["description"].(types.String),
		Active:      vals["active"].(types.Bool),
		Default:     vals["default"].(types.Bool),
		Position:    vals["position"].(types.Int64),
		Conditions:  vals["conditions"].(types.Object),
		Execution:   vals["execution"].(types.Object),
		Restriction: vals["restriction"].(types.Object),
	}
}

// NewViewsDataSource returns the zendesk_views data source.
func NewViewsDataSource() datasource.DataSource { return &viewsDataSource{} }

type viewsDataSource struct {
	client *zendesk.Client
}

type viewsDataModel struct {
	Views types.List `tfsdk:"views"`
}

func (d *viewsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_views"
}

func (d *viewsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Every view the provider's user can see, active or not: shared views and the user's " +
			"own personal views, by position.",
		Attributes: map[string]schema.Attribute{
			"views": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The views, by position and then ID.",
				NestedObject:        schema.NestedAttributeObject{Attributes: viewDataAttributes(false)},
			},
		},
	}
}

func (d *viewsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *viewsDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	if !requireClient(d.client, &resp.Diagnostics) {
		return
	}
	views, err := zendesk.List[zendesk.View](ctx, d.client, zendesk.Views)
	if err != nil {
		addAPIError(&resp.Diagnostics, "Listing views failed", err)
		return
	}
	for i := range views {
		if views[i].Complete {
			continue
		}
		full, err := zendesk.Read[zendesk.View](ctx, d.client, zendesk.Views, zendesk.ID(views[i].ID))
		if err != nil {
			addAPIError(&resp.Diagnostics, fmt.Sprintf("Reading view %d failed", views[i].ID), err)
			return
		}
		views[i] = *full
	}
	viewSortByPosition(views, func(v zendesk.View) int64 { return v.Position }, func(v zendesk.View) int64 { return v.ID })
	vals := make([]attr.Value, len(views))
	for i, v := range views {
		vals[i] = types.ObjectValueMust(viewDataAttrTypes, viewDataValues(v))
	}
	list, diags := types.ListValue(types.ObjectType{AttrTypes: viewDataAttrTypes}, vals)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &viewsDataModel{Views: list})...)
}
