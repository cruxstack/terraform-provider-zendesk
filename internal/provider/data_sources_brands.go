// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"fmt"
	"sort"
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
	_ datasource.DataSourceWithConfigure        = &brandDataSource{}
	_ datasource.DataSourceWithConfigValidators = &brandDataSource{}
	_ datasource.DataSourceWithConfigure        = &brandsDataSource{}
)

var acctBrandAttrTypes = map[string]attr.Type{
	"id":                 types.StringType,
	"name":               types.StringType,
	"subdomain":          types.StringType,
	"host_mapping":       types.StringType,
	"brand_url":          types.StringType,
	"active":             types.BoolType,
	"default":            types.BoolType,
	"has_help_center":    types.BoolType,
	"help_center_state":  types.StringType,
	"signature_template": types.StringType,
	"ticket_form_ids":    types.ListType{ElemType: types.StringType},
}

func acctBrandValues(b zendesk.Brand) map[string]attr.Value {
	host := acctStringOrEmpty(b.HostMapping)
	if b.HostMappingHidden {
		host = types.StringNull()
	}
	return map[string]attr.Value{
		"id":                 types.StringValue(zendesk.ID(b.ID)),
		"name":               types.StringValue(b.Name),
		"subdomain":          types.StringValue(b.Subdomain),
		"host_mapping":       host,
		"brand_url":          types.StringValue(b.BrandURL),
		"active":             types.BoolValue(b.Active),
		"default":            types.BoolValue(b.Default),
		"has_help_center":    types.BoolValue(b.HasHelpCenter),
		"help_center_state":  types.StringValue(b.HelpCenterState),
		"signature_template": types.StringValue(b.SignatureTemplate),
		"ticket_form_ids":    acctIDList(b.TicketFormIDs),
	}
}

// acctBrandComputedAttrs describes every brand attribute but id and
// subdomain, which the single-brand data source accepts as input.
func acctBrandComputedAttrs() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"name": schema.StringAttribute{Computed: true, MarkdownDescription: "The brand's name."},
		"host_mapping": schema.StringAttribute{
			Computed:            true,
			MarkdownDescription: "The brand's own host name, or `\"\"` when it has none. Only admins can read it.",
		},
		"brand_url":         schema.StringAttribute{Computed: true, MarkdownDescription: "The brand's URL."},
		"active":            schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the brand is active."},
		"default":           schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether this is the default brand."},
		"has_help_center":   schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the brand has a help center."},
		"help_center_state": schema.StringAttribute{Computed: true, MarkdownDescription: "`enabled`, `disabled` or `restricted`."},
		"signature_template": schema.StringAttribute{
			Computed:            true,
			MarkdownDescription: "The agent signature template for the brand's emails.",
		},
		"ticket_form_ids": schema.ListAttribute{
			Computed:            true,
			ElementType:         types.StringType,
			MarkdownDescription: "IDs of the ticket forms available in the brand.",
		},
	}
}

// NewBrandDataSource returns the zendesk_brand data source.
func NewBrandDataSource() datasource.DataSource { return &brandDataSource{} }

type brandDataSource struct {
	client *zendesk.Client
}

func (d *brandDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_brand"
}

func (d *brandDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := acctBrandComputedAttrs()
	attrs["id"] = schema.StringAttribute{
		Optional:            true,
		Computed:            true,
		MarkdownDescription: "The brand ID. Set this or `subdomain`.",
	}
	attrs["subdomain"] = schema.StringAttribute{
		Optional:            true,
		Computed:            true,
		MarkdownDescription: "The brand's subdomain, matched without case. Set this or `id`.",
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "One brand, by ID or by subdomain. Agents without access to every brand only see the " +
			"brands they belong to.",
		Attributes: attrs,
	}
}

func (d *brandDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("subdomain")),
	}
}

func (d *brandDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *brandDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	if !requireClient(d.client, &resp.Diagnostics) {
		return
	}
	var id, subdomain types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("id"), &id)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("subdomain"), &subdomain)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var brand *zendesk.Brand
	if known(id) {
		b, err := zendesk.Find[zendesk.Brand](ctx, d.client, zendesk.Brands, id.ValueString())
		if err == nil && b.IsDeleted {
			resp.Diagnostics.AddError(fmt.Sprintf("Brand %s is deleted", id.ValueString()), "Zendesk reports the brand as deleted.")
			return
		}
		if err != nil {
			addAPIError(&resp.Diagnostics, fmt.Sprintf("Reading brand %s failed", id.ValueString()), err)
			return
		}
		brand = b
	} else {
		brands, err := zendesk.List[zendesk.Brand](ctx, d.client, zendesk.Brands)
		if err != nil {
			addAPIError(&resp.Diagnostics, "Listing brands failed", err)
			return
		}
		var matches []zendesk.Brand
		for _, b := range brands {
			if !b.IsDeleted && strings.EqualFold(b.Subdomain, subdomain.ValueString()) {
				matches = append(matches, b)
			}
		}
		if len(matches) != 1 {
			ids := make([]string, 0, len(matches))
			for _, b := range matches {
				ids = append(ids, zendesk.ID(b.ID))
			}
			sort.Strings(ids)
			detail := fmt.Sprintf("No brand the credential can see has the subdomain %q.", subdomain.ValueString())
			if len(ids) > 1 {
				detail = fmt.Sprintf("Brands %s have the subdomain %q; use id instead.", strings.Join(ids, ", "), subdomain.ValueString())
			}
			resp.Diagnostics.AddError("Finding the brand failed", detail)
			return
		}
		brand = &matches[0]
	}
	for name, v := range acctBrandValues(*brand) {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(name), v)...)
	}
}

// NewBrandsDataSource returns the zendesk_brands data source.
func NewBrandsDataSource() datasource.DataSource { return &brandsDataSource{} }

type brandsDataSource struct {
	client *zendesk.Client
}

type brandsDataModel struct {
	Brands types.List `tfsdk:"brands"`
}

func (d *brandsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_brands"
}

func (d *brandsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := acctBrandComputedAttrs()
	attrs["id"] = schema.StringAttribute{Computed: true, MarkdownDescription: "The brand ID."}
	attrs["subdomain"] = schema.StringAttribute{Computed: true, MarkdownDescription: "The brand's subdomain."}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Every brand in the account, deleted brands excluded, sorted by name. Agents without " +
			"access to every brand only see the brands they belong to.",
		Attributes: map[string]schema.Attribute{
			"brands": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The brands.",
				NestedObject:        schema.NestedAttributeObject{Attributes: attrs},
			},
		},
	}
}

func (d *brandsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *brandsDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	if !requireClient(d.client, &resp.Diagnostics) {
		return
	}
	brands, err := zendesk.List[zendesk.Brand](ctx, d.client, zendesk.Brands)
	if err != nil {
		addAPIError(&resp.Diagnostics, "Listing brands failed", err)
		return
	}
	// Zendesk sorts by name, but cursor pagination may order by ID.
	sorted := append([]zendesk.Brand(nil), brands...)
	sort.SliceStable(sorted, func(i, j int) bool {
		a, b := strings.ToLower(sorted[i].Name), strings.ToLower(sorted[j].Name)
		if a != b {
			return a < b
		}
		return sorted[i].ID < sorted[j].ID
	})
	vals := make([]attr.Value, 0, len(sorted))
	for _, b := range sorted {
		if b.IsDeleted {
			continue
		}
		vals = append(vals, types.ObjectValueMust(acctBrandAttrTypes, acctBrandValues(b)))
	}
	list, diags := types.ListValue(types.ObjectType{AttrTypes: acctBrandAttrTypes}, vals)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &brandsDataModel{Brands: list})...)
}
