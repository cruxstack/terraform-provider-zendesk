// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

var _ datasource.DataSourceWithConfigure = &localesDataSource{}

var acctLocaleAttrTypes = map[string]attr.Type{
	"id":     types.StringType,
	"locale": types.StringType,
	"name":   types.StringType,
}

// NewLocalesDataSource returns the zendesk_locales data source.
func NewLocalesDataSource() datasource.DataSource { return &localesDataSource{} }

type localesDataSource struct {
	client *zendesk.Client
}

type localesDataModel struct {
	ID      types.String `tfsdk:"id"`
	Locales types.List   `tfsdk:"locales"`
}

func (d *localesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_locales"
}

func (d *localesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The translation locales available in the account, such as for dynamic content " +
			"variants and help center translations.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "The account's subdomain, as a fixed ID."},
			"locales": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The locales, in Zendesk's order.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"id":     schema.StringAttribute{Computed: true, MarkdownDescription: "The locale ID."},
						"locale": schema.StringAttribute{Computed: true, MarkdownDescription: "The locale code, such as `en-US`."},
						"name":   schema.StringAttribute{Computed: true, MarkdownDescription: "The language's name."},
					},
				},
			},
		},
	}
}

func (d *localesDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *localesDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	if !requireClient(d.client, &resp.Diagnostics) {
		return
	}
	locales, err := zendesk.List[zendesk.Locale](ctx, d.client, zendesk.Locales)
	if err != nil {
		addAPIError(&resp.Diagnostics, "Listing locales failed", err)
		return
	}
	vals := make([]attr.Value, 0, len(locales))
	for _, l := range locales {
		vals = append(vals, types.ObjectValueMust(acctLocaleAttrTypes, map[string]attr.Value{
			"id":     types.StringValue(zendesk.ID(l.ID)),
			"locale": types.StringValue(l.Locale),
			"name":   types.StringValue(l.Name),
		}))
	}
	list, diags := types.ListValue(types.ObjectType{AttrTypes: acctLocaleAttrTypes}, vals)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &localesDataModel{ID: types.StringValue(d.client.Subdomain), Locales: list})...)
}
