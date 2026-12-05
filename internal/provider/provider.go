// Copyright (c) Cruxstack
// SPDX-License-Identifier: MPL-2.0

// Package provider implements the zendesk Terraform provider.
package provider

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/providervalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

// Environment variables read when the matching attribute isn't set.
const (
	EnvSubdomain            = "ZENDESK_SUBDOMAIN"
	EnvAccessToken          = "ZENDESK_ACCESS_TOKEN"
	EnvClientID             = "ZENDESK_CLIENT_ID"
	EnvClientSecret         = "ZENDESK_CLIENT_SECRET"
	EnvMaxRequestsPerMinute = "ZENDESK_MAX_REQUESTS_PER_MINUTE"
)

const (
	defaultTokenLifetime = 1800
	defaultScope         = "read write"
)

var (
	_ provider.Provider                     = &Provider{}
	_ provider.ProviderWithConfigValidators = &Provider{}
)

// Provider is the zendesk provider.
type Provider struct {
	version    string
	clientOpts []zendesk.Option
}

// New returns a constructor for the provider. Options are for tests.
func New(version string, opts ...zendesk.Option) func() provider.Provider {
	return func() provider.Provider {
		return &Provider{version: version, clientOpts: opts}
	}
}

type providerModel struct {
	Subdomain            types.String `tfsdk:"subdomain"`
	AccessToken          types.String `tfsdk:"access_token"`
	ClientID             types.String `tfsdk:"client_id"`
	ClientSecret         types.String `tfsdk:"client_secret"`
	TokenLifetime        types.Int64  `tfsdk:"token_lifetime"`
	Scope                types.String `tfsdk:"scope"`
	MaxRequestsPerMinute types.Int64  `tfsdk:"max_requests_per_minute"`
}

func (p *Provider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "zendesk"
	resp.Version = p.version
}

func (p *Provider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	nonEmpty := []validator.String{stringvalidator.LengthAtLeast(1)}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manage Zendesk Support configuration: groups, brands, fields, ticket forms, custom " +
			"statuses, webhooks, business rules (triggers, automations, macros, views, SLA policies), schedules, dynamic " +
			"content, custom roles, support addresses and account settings. Authenticates with OAuth only.",
		Attributes: map[string]schema.Attribute{
			"subdomain": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "The account's subdomain: `example` for `example.zendesk.com`. Read from `" + EnvSubdomain +
					"` when unset. Required in one of the two places.",
				Validators: []validator.String{stringvalidator.RegexMatches(subdomainRE, "must be a subdomain such as \"example\"")},
			},
			"access_token": schema.StringAttribute{
				Optional:  true,
				Sensitive: true,
				MarkdownDescription: "An OAuth access token, used as is and never refreshed. Typically an admin's own token from " +
					"the authorization code flow. Read from `" + EnvAccessToken + "` when unset. Takes precedence over " +
					"`client_id` and `client_secret`.",
				Validators: nonEmpty,
			},
			"client_id": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "Identifier of a confidential OAuth client, for the client credentials grant. The provider " +
					"mints tokens as the client's owner and renews them. Read from `" + EnvClientID + "` when unset.",
				Validators: nonEmpty,
			},
			"client_secret": schema.StringAttribute{
				Optional:            true,
				Sensitive:           true,
				MarkdownDescription: "Secret of the OAuth client. Read from `" + EnvClientSecret + "` when unset.",
				Validators:          nonEmpty,
			},
			"token_lifetime": schema.Int64Attribute{
				Optional: true,
				MarkdownDescription: fmt.Sprintf("Lifetime in seconds of tokens minted with client credentials, sent as `expires_in`. "+
					"Between 300 and 172800. Defaults to %d. Always sent, because older OAuth clients otherwise mint tokens "+
					"that never expire.", defaultTokenLifetime),
				Validators: []validator.Int64{int64validator.Between(300, 172800)},
			},
			"scope": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "Space-separated OAuth scopes requested for tokens minted with client credentials. " +
					"Defaults to `" + defaultScope + "`. Add `security:read` for the `zendesk_security_settings` and " +
					"`zendesk_sso` data sources if `read` doesn't cover them. Not used with `access_token`.",
				Validators: nonEmpty,
			},
			"max_requests_per_minute": schema.Int64Attribute{
				Optional: true,
				MarkdownDescription: "Most requests a minute this provider configuration sends. Defaults to a quarter of the " +
					"account's rate limit, which Zendesk reports on the first request, leaving the rest to the account's other " +
					"clients. Read from `" + EnvMaxRequestsPerMinute + "` when unset.",
				Validators: []validator.Int64{int64validator.AtLeast(1)},
			},
		},
	}
}

func (p *Provider) ConfigValidators(context.Context) []provider.ConfigValidator {
	return []provider.ConfigValidator{
		providervalidator.RequiredTogether(path.MatchRoot("client_id"), path.MatchRoot("client_secret")),
	}
}

func (p *Provider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var m providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	for name, v := range map[string]interface{ IsUnknown() bool }{
		"subdomain": m.Subdomain, "access_token": m.AccessToken, "client_id": m.ClientID, "client_secret": m.ClientSecret,
		"token_lifetime": m.TokenLifetime, "scope": m.Scope, "max_requests_per_minute": m.MaxRequestsPerMinute,
	} {
		if v.IsUnknown() {
			resp.Diagnostics.AddAttributeError(path.Root(name), "Unknown provider configuration",
				fmt.Sprintf("%s isn't known until apply, so the provider can't connect to Zendesk during plan. Pass a value "+
					"that is known at plan time, such as a variable.", name))
		}
	}
	if resp.Diagnostics.HasError() {
		return
	}

	cfg := zendesk.Config{
		UserAgent:     fmt.Sprintf("terraform-provider-zendesk/%s (%s)", p.version, req.TerraformVersion),
		TokenLifetime: defaultTokenLifetime * time.Second,
		Scope:         defaultScope,
	}
	cfg.Subdomain = fromConfigOrEnv(m.Subdomain, EnvSubdomain)
	cfg.AccessToken = fromConfigOrEnv(m.AccessToken, EnvAccessToken)
	if cfg.AccessToken == "" {
		cfg.ClientID = fromConfigOrEnv(m.ClientID, EnvClientID)
		cfg.ClientSecret = fromConfigOrEnv(m.ClientSecret, EnvClientSecret)
	}
	if !m.Scope.IsNull() {
		cfg.Scope = m.Scope.ValueString()
	}
	if !m.TokenLifetime.IsNull() {
		cfg.TokenLifetime = time.Duration(m.TokenLifetime.ValueInt64()) * time.Second
	}
	if !m.MaxRequestsPerMinute.IsNull() {
		cfg.MaxRequestsPerMinute = int(m.MaxRequestsPerMinute.ValueInt64())
	} else if v := os.Getenv(EnvMaxRequestsPerMinute); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			resp.Diagnostics.AddError("Invalid "+EnvMaxRequestsPerMinute, fmt.Sprintf("%q is not a positive whole number.", v))
			return
		}
		cfg.MaxRequestsPerMinute = n
	}

	switch {
	case cfg.Subdomain == "":
		resp.Diagnostics.AddAttributeError(path.Root("subdomain"), "Missing Zendesk subdomain",
			"Set subdomain in the provider configuration or "+EnvSubdomain+".")
		return
	case cfg.AccessToken == "" && (cfg.ClientID == "" || cfg.ClientSecret == ""):
		resp.Diagnostics.AddError("Missing Zendesk credentials",
			"Set access_token (or "+EnvAccessToken+"), or client_id and client_secret (or "+EnvClientID+" and "+
				EnvClientSecret+"). The provider uses OAuth only; Zendesk API tokens aren't supported.")
		return
	}

	client, err := zendesk.New(cfg, p.clientOpts...)
	if err != nil {
		resp.Diagnostics.AddError("Invalid zendesk provider configuration", err.Error())
		return
	}
	me, err := client.Whoami(ctx)
	if err != nil {
		addAPIError(&resp.Diagnostics, "Connecting to Zendesk failed", err)
		return
	}
	if me.Role != "" && me.Role != "admin" {
		resp.Diagnostics.AddWarning("The Zendesk credential doesn't act as an admin",
			fmt.Sprintf("The credential acts as %s (%s), whose role is %q. Most resources need an admin, or an agent "+
				"with a custom role that allows managing them.", me.Name, me.Email, me.Role))
	}
	resp.ResourceData = client
	resp.DataSourceData = client
}

// fromConfigOrEnv returns the configured value, or the environment variable
// when unset.
func fromConfigOrEnv(v types.String, env string) string {
	if !v.IsNull() && v.ValueString() != "" {
		return v.ValueString()
	}
	return os.Getenv(env)
}

func (p *Provider) Resources(context.Context) []func() resource.Resource {
	var out []func() resource.Resource
	for _, group := range [][]func() resource.Resource{
		coreResources(),
		accountResources(),
		fieldResources(),
		ruleResources(),
		viewResources(),
		contentResources(),
	} {
		out = append(out, group...)
	}
	return out
}

func (p *Provider) DataSources(context.Context) []func() datasource.DataSource {
	var out []func() datasource.DataSource
	for _, group := range [][]func() datasource.DataSource{
		coreDataSources(),
		accountDataSources(),
		fieldDataSources(),
		ruleDataSources(),
		viewDataSources(),
		contentDataSources(),
	} {
		out = append(out, group...)
	}
	return out
}
