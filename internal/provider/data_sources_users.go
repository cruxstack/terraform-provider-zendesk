// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

var _ datasource.DataSourceWithConfigure = &usersDataSource{}

var acctUserAttrTypes = map[string]attr.Type{
	"id":                      types.StringType,
	"name":                    types.StringType,
	"email":                   types.StringType,
	"role":                    types.StringType,
	"custom_role_id":          types.StringType,
	"active":                  types.BoolType,
	"suspended":               types.BoolType,
	"last_login_at":           types.StringType,
	"two_factor_auth_enabled": types.BoolType,
}

// NewUsersDataSource returns the zendesk_users data source.
func NewUsersDataSource() datasource.DataSource { return &usersDataSource{} }

type usersDataSource struct {
	client *zendesk.Client
}

type usersDataModel struct {
	Role         types.String `tfsdk:"role"`
	CustomRoleID types.String `tfsdk:"custom_role_id"`
	Users        types.List   `tfsdk:"users"`
}

func (d *usersDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_users"
}

func (d *usersDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The users with one role, for access reviews of admins and agents. The role filter is " +
			"required, so end users are never listed by accident. Listing `end-user` reads every end user in the " +
			"account, which can take many requests on a large account.",
		Attributes: map[string]schema.Attribute{
			"role": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The role to list: `admin`, `agent` or `end-user`.",
				Validators:          []validator.String{stringvalidator.OneOf("admin", "agent", "end-user")},
			},
			"custom_role_id": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "Only list users with this custom role ID (see `zendesk_custom_roles`). Custom roles " +
					"need the Enterprise plan or above.",
				Validators: []validator.String{stringvalidator.RegexMatches(numericRE, "must be a numeric ID")},
			},
			"users": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The users, in Zendesk's order. Deleted users aren't listed.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"id":    schema.StringAttribute{Computed: true, MarkdownDescription: "The user ID."},
						"name":  schema.StringAttribute{Computed: true, MarkdownDescription: "The user's name."},
						"email": schema.StringAttribute{Computed: true, MarkdownDescription: "The primary email address, or null."},
						"role":  schema.StringAttribute{Computed: true, MarkdownDescription: "`admin`, `agent` or `end-user`."},
						"custom_role_id": schema.StringAttribute{
							Computed:            true,
							MarkdownDescription: "The user's custom role ID, or null.",
						},
						"active":    schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the user is active (not deleted)."},
						"suspended": schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the user is suspended."},
						"last_login_at": schema.StringAttribute{
							Computed:            true,
							MarkdownDescription: "When the user last signed in, in ISO 8601, or null if never.",
						},
						"two_factor_auth_enabled": schema.BoolAttribute{
							Computed:            true,
							MarkdownDescription: "Whether the user has two-factor authentication on. Null when Zendesk doesn't say.",
						},
					},
				},
			},
		},
	}
}

func (d *usersDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *usersDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	if !requireClient(d.client, &resp.Diagnostics) {
		return
	}
	var m usersDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	role := m.Role.ValueString()
	users, err := d.client.ListUsersByRole(ctx, role, m.CustomRoleID.ValueString())
	if err != nil {
		hint := ""
		if m.CustomRoleID.ValueString() != "" {
			hint = acctCustomRolesHint
		}
		acctAddAPIError(&resp.Diagnostics, fmt.Sprintf("Listing users with role %q failed", role), err, hint)
		return
	}
	vals := make([]attr.Value, 0, len(users))
	for _, u := range users {
		vals = append(vals, types.ObjectValueMust(acctUserAttrTypes, map[string]attr.Value{
			"id":                      types.StringValue(zendesk.ID(u.ID)),
			"name":                    types.StringValue(u.Name),
			"email":                   stringOrNull(u.Email),
			"role":                    types.StringValue(u.Role),
			"custom_role_id":          idOrNull(u.CustomRoleID),
			"active":                  types.BoolValue(u.Active),
			"suspended":               types.BoolValue(u.Suspended),
			"last_login_at":           stringOrNull(u.LastLoginAt),
			"two_factor_auth_enabled": boolOrNull(u.TwoFactorAuthEnabled),
		}))
	}
	list, diags := types.ListValue(types.ObjectType{AttrTypes: acctUserAttrTypes}, vals)
	resp.Diagnostics.Append(diags...)
	m.Users = list
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
