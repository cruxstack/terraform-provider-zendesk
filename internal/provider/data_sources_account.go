// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

var _ datasource.DataSourceWithConfigure = &accountDataSource{}

var acctCallerAttrTypes = map[string]attr.Type{
	"id":             types.StringType,
	"name":           types.StringType,
	"email":          types.StringType,
	"role":           types.StringType,
	"custom_role_id": types.StringType,
}

// NewAccountDataSource returns the zendesk_account data source.
func NewAccountDataSource() datasource.DataSource { return &accountDataSource{} }

type accountDataSource struct {
	client *zendesk.Client
}

type accountDataModel struct {
	ID                        types.String `tfsdk:"id"`
	Subdomain                 types.String `tfsdk:"subdomain"`
	CredentialType            types.String `tfsdk:"credential_type"`
	User                      types.Object `tfsdk:"user"`
	RateLimit                 types.Int64  `tfsdk:"rate_limit"`
	RequestBudget             types.Int64  `tfsdk:"request_budget"`
	DefaultBrandID            types.String `tfsdk:"default_brand_id"`
	TimeZone                  types.String `tfsdk:"time_zone"`
	IANATimeZone              types.String `tfsdk:"iana_time_zone"`
	DefaultLocale             types.String `tfsdk:"default_locale"`
	LocaleIDs                 types.List   `tfsdk:"locale_ids"`
	AgentWorkspace            types.Bool   `tfsdk:"agent_workspace"`
	MultipleOrganizations     types.Bool   `tfsdk:"multiple_organizations"`
	APITokenAccess            types.Bool   `tfsdk:"api_token_access"`
	APIPasswordAccessEndUsers types.Bool   `tfsdk:"api_password_access_end_users"`
}

func (d *accountDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_account"
}

func (d *accountDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The account the provider is connected to: who the credential acts as, the rate limits " +
			"that apply, and a few account settings.",
		Attributes: map[string]schema.Attribute{
			"id":        schema.StringAttribute{Computed: true, MarkdownDescription: "The account's subdomain, as a fixed ID."},
			"subdomain": schema.StringAttribute{Computed: true, MarkdownDescription: "The account's subdomain."},
			"credential_type": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "How the provider authenticates: `access_token` or `client_credentials`.",
			},
			"user": schema.SingleNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The user the credential acts as.",
				Attributes: map[string]schema.Attribute{
					"id":    schema.StringAttribute{Computed: true, MarkdownDescription: "The user ID."},
					"name":  schema.StringAttribute{Computed: true, MarkdownDescription: "The user's name."},
					"email": schema.StringAttribute{Computed: true, MarkdownDescription: "The user's primary email address."},
					"role":  schema.StringAttribute{Computed: true, MarkdownDescription: "`admin`, `agent` or `end-user`."},
					"custom_role_id": schema.StringAttribute{
						Computed:            true,
						MarkdownDescription: "The user's custom role ID, or null when the user has none.",
					},
				},
			},
			"rate_limit": schema.Int64Attribute{
				Computed: true,
				MarkdownDescription: "The account's API rate limit in requests a minute, as Zendesk reports it. Null " +
					"when Zendesk hasn't reported it.",
			},
			"request_budget": schema.Int64Attribute{
				Computed: true,
				MarkdownDescription: "The most requests a minute this provider configuration sends: " +
					"`max_requests_per_minute`, or a quarter of `rate_limit` by default.",
			},
			"default_brand_id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The ID of the brand tickets get when they arrive through a channel without a brand.",
			},
			"time_zone":      schema.StringAttribute{Computed: true, MarkdownDescription: "The account's time zone, as Zendesk names it."},
			"iana_time_zone": schema.StringAttribute{Computed: true, MarkdownDescription: "The account's IANA time zone, such as `America/New_York`."},
			"default_locale": schema.StringAttribute{Computed: true, MarkdownDescription: "The account's default locale, such as `en-US`."},
			"locale_ids": schema.ListAttribute{
				Computed:            true,
				ElementType:         types.StringType,
				MarkdownDescription: "IDs of the locales enabled for the account. See `zendesk_locales` for their names.",
			},
			"agent_workspace": schema.BoolAttribute{
				Computed:            true,
				MarkdownDescription: "Whether the Agent Workspace is turned on.",
			},
			"multiple_organizations": schema.BoolAttribute{
				Computed:            true,
				MarkdownDescription: "Whether users can belong to more than one organization.",
			},
			"api_token_access": schema.BoolAttribute{
				Computed:            true,
				MarkdownDescription: "Whether Zendesk API tokens are allowed. This provider never uses them.",
			},
			"api_password_access_end_users": schema.BoolAttribute{
				Computed:            true,
				MarkdownDescription: "Whether end users may call the API with their email and password.",
			},
		},
	}
}

func (d *accountDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *accountDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	if !requireClient(d.client, &resp.Diagnostics) {
		return
	}
	// Whoami also teaches the limiter the account's limit.
	me, err := d.client.Whoami(ctx)
	if err != nil {
		addAPIError(&resp.Diagnostics, "Reading the credential's user failed", err)
		return
	}
	settings, err := d.client.GetAccountSettings(ctx)
	if err != nil {
		addAPIError(&resp.Diagnostics, "Reading the account settings failed", err)
		return
	}
	lim := d.client.Limiter()
	rateLimit := types.Int64Null()
	if n := lim.AccountLimit(); n > 0 {
		rateLimit = types.Int64Value(int64(n))
	}
	m := accountDataModel{
		ID:             types.StringValue(d.client.Subdomain),
		Subdomain:      types.StringValue(d.client.Subdomain),
		CredentialType: types.StringValue(strings.ReplaceAll(d.client.Mode, " ", "_")),
		User: types.ObjectValueMust(acctCallerAttrTypes, map[string]attr.Value{
			"id":             types.StringValue(zendesk.ID(me.ID)),
			"name":           types.StringValue(me.Name),
			"email":          types.StringValue(me.Email),
			"role":           types.StringValue(me.Role),
			"custom_role_id": idOrNull(me.CustomRoleID),
		}),
		RateLimit:                 rateLimit,
		RequestBudget:             types.Int64Value(int64(lim.Budget())),
		DefaultBrandID:            idOrNull(settings.Brands.DefaultBrandID),
		TimeZone:                  types.StringValue(settings.Localization.TimeZone),
		IANATimeZone:              types.StringValue(settings.Localization.IANATimeZone),
		DefaultLocale:             types.StringValue(settings.Localization.DefaultLocaleIdentifier),
		LocaleIDs:                 acctIDList(settings.Localization.LocaleIDs),
		AgentWorkspace:            boolOrNull(settings.Agents.AgentWorkspace),
		MultipleOrganizations:     boolOrNull(settings.User.MultipleOrganizations),
		APITokenAccess:            boolOrNull(settings.API.APITokenAccess.Ptr()),
		APIPasswordAccessEndUsers: boolOrNull(settings.API.APIPasswordAccessEndUsers.Ptr()),
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
