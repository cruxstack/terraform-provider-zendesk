// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

var _ datasource.DataSourceWithConfigure = &customRolesDataSource{}

const acctCustomRolesHint = "Custom agent roles need the Enterprise plan or above. On other plans Zendesk refuses to " +
	"list them."

var acctCustomRoleAttrTypes = map[string]attr.Type{
	"id":                types.StringType,
	"name":              types.StringType,
	"description":       types.StringType,
	"role_type":         types.Int64Type,
	"team_member_count": types.Int64Type,
	"configuration":     types.StringType,
}

// acctCanonicalJSON re-encodes a JSON object with sorted keys, so the
// string only changes when the content does.
func acctCanonicalJSON(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "{}", nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// NewCustomRolesDataSource returns the zendesk_custom_roles data source.
func NewCustomRolesDataSource() datasource.DataSource { return &customRolesDataSource{} }

type customRolesDataSource struct {
	client *zendesk.Client
}

type customRolesDataModel struct {
	CustomRoles types.List `tfsdk:"custom_roles"`
}

func (d *customRolesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_custom_roles"
}

func (d *customRolesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Every custom agent role in the account, for access reviews. Custom roles need the " +
			"Enterprise plan or above.",
		Attributes: map[string]schema.Attribute{
			"custom_roles": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The custom roles, in Zendesk's order.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"id":          schema.StringAttribute{Computed: true, MarkdownDescription: "The role ID."},
						"name":        schema.StringAttribute{Computed: true, MarkdownDescription: "The role's name."},
						"description": schema.StringAttribute{Computed: true, MarkdownDescription: "Description."},
						"role_type": schema.Int64Attribute{
							Computed: true,
							MarkdownDescription: "The kind of role: `0` custom agent, `1` light agent, `2` chat agent, " +
								"`3` contributor, `4` admin, `5` billing admin.",
						},
						"team_member_count": schema.Int64Attribute{
							Computed:            true,
							MarkdownDescription: "How many team members have the role.",
						},
						"configuration": schema.StringAttribute{
							Computed: true,
							MarkdownDescription: "The role's permissions as a JSON object with sorted keys. Decode it " +
								"with `jsondecode()`.",
						},
					},
				},
			},
		},
	}
}

func (d *customRolesDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *customRolesDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	if !requireClient(d.client, &resp.Diagnostics) {
		return
	}
	roles, err := zendesk.List[zendesk.CustomRole](ctx, d.client, zendesk.CustomRoles)
	if err != nil {
		acctAddAPIError(&resp.Diagnostics, "Listing custom roles failed", err, acctCustomRolesHint)
		return
	}
	vals := make([]attr.Value, 0, len(roles))
	for _, r := range roles {
		conf, err := acctCanonicalJSON(r.Configuration)
		if err != nil {
			resp.Diagnostics.AddError(fmt.Sprintf("Decoding custom role %d failed", r.ID), err.Error())
			return
		}
		vals = append(vals, types.ObjectValueMust(acctCustomRoleAttrTypes, map[string]attr.Value{
			"id":                types.StringValue(zendesk.ID(r.ID)),
			"name":              types.StringValue(r.Name),
			"description":       types.StringValue(r.Description),
			"role_type":         types.Int64Value(r.RoleType),
			"team_member_count": types.Int64Value(r.TeamMemberCount),
			"configuration":     types.StringValue(conf),
		}))
	}
	list, diags := types.ListValue(types.ObjectType{AttrTypes: acctCustomRoleAttrTypes}, vals)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &customRolesDataModel{CustomRoles: list})...)
}
