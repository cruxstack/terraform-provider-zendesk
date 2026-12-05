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
	_ datasource.DataSourceWithConfigure        = &groupDataSource{}
	_ datasource.DataSourceWithConfigValidators = &groupDataSource{}
	_ datasource.DataSourceWithConfigure        = &groupsDataSource{}
)

var groupAttrTypes = map[string]attr.Type{
	"id":          types.StringType,
	"name":        types.StringType,
	"description": types.StringType,
	"is_public":   types.BoolType,
	"default":     types.BoolType,
}

func groupObject(g zendesk.Group) types.Object {
	return types.ObjectValueMust(groupAttrTypes, map[string]attr.Value{
		"id":          types.StringValue(zendesk.ID(g.ID)),
		"name":        types.StringValue(g.Name),
		"description": types.StringValue(g.Description),
		"is_public":   types.BoolValue(g.IsPublic),
		"default":     types.BoolValue(g.Default),
	})
}

// NewGroupDataSource returns the zendesk_group data source.
func NewGroupDataSource() datasource.DataSource { return &groupDataSource{} }

type groupDataSource struct {
	client *zendesk.Client
}

type groupDataModel struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	Description types.String `tfsdk:"description"`
	IsPublic    types.Bool   `tfsdk:"is_public"`
	Default     types.Bool   `tfsdk:"default"`
}

func (d *groupDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_group"
}

func (d *groupDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "One agent group, by ID or by name.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "The group ID. Set this or `name`.",
			},
			"name": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "The group's name, matched exactly and then without case. Must match one group.",
			},
			"description": schema.StringAttribute{Computed: true, MarkdownDescription: "Description."},
			"is_public":   schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the group is public."},
			"default":     schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether this is the default group."},
		},
	}
}

func (d *groupDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("name")),
	}
}

func (d *groupDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *groupDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	if !requireClient(d.client, &resp.Diagnostics) {
		return
	}
	var m groupDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := m.ID.ValueString()
	if id == "" {
		var err error
		id, err = resolveImportID(ctx, d.client, zendesk.Groups, m.Name.ValueString(), "zendesk_group",
			func(g zendesk.Group) string { return g.Name },
			func(g zendesk.Group) string { return zendesk.ID(g.ID) })
		if err != nil {
			resp.Diagnostics.AddError("Finding the group failed", explain(err))
			return
		}
	}
	g, err := zendesk.Find[zendesk.Group](ctx, d.client, zendesk.Groups, id)
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Reading group %s failed", id), err)
		return
	}
	if g.Deleted {
		resp.Diagnostics.AddError(fmt.Sprintf("Group %s is deleted", id), "Zendesk keeps deleted groups for reporting, "+
			"but they can't be used.")
		return
	}
	m = groupDataModel{
		ID:          types.StringValue(zendesk.ID(g.ID)),
		Name:        types.StringValue(g.Name),
		Description: types.StringValue(g.Description),
		IsPublic:    types.BoolValue(g.IsPublic),
		Default:     types.BoolValue(g.Default),
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// NewGroupsDataSource returns the zendesk_groups data source.
func NewGroupsDataSource() datasource.DataSource { return &groupsDataSource{} }

type groupsDataSource struct {
	client *zendesk.Client
}

type groupsDataModel struct {
	Groups types.List `tfsdk:"groups"`
}

func (d *groupsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_groups"
}

func (d *groupsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Every agent group in the account, deleted groups excluded, in Zendesk's order.",
		Attributes: map[string]schema.Attribute{
			"groups": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The groups.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"id":          schema.StringAttribute{Computed: true, MarkdownDescription: "The group ID."},
						"name":        schema.StringAttribute{Computed: true, MarkdownDescription: "The group's name."},
						"description": schema.StringAttribute{Computed: true, MarkdownDescription: "Description."},
						"is_public":   schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the group is public."},
						"default":     schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether this is the default group."},
					},
				},
			},
		},
	}
}

func (d *groupsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *groupsDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	if !requireClient(d.client, &resp.Diagnostics) {
		return
	}
	groups, err := zendesk.List[zendesk.Group](ctx, d.client, zendesk.Groups)
	if err != nil {
		addAPIError(&resp.Diagnostics, "Listing groups failed", err)
		return
	}
	vals := make([]attr.Value, 0, len(groups))
	for _, g := range groups {
		if g.Deleted {
			continue
		}
		vals = append(vals, groupObject(g))
	}
	list, diags := types.ListValue(types.ObjectType{AttrTypes: groupAttrTypes}, vals)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &groupsDataModel{Groups: list})...)
}
