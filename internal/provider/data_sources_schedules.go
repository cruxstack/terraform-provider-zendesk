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
	_ datasource.DataSourceWithConfigure        = &scheduleDataSource{}
	_ datasource.DataSourceWithConfigValidators = &scheduleDataSource{}
	_ datasource.DataSourceWithConfigure        = &schedulesDataSource{}
)

var (
	contentDataHolidayAttrTypes = map[string]attr.Type{
		"id":         types.StringType,
		"name":       types.StringType,
		"start_date": types.StringType,
		"end_date":   types.StringType,
	}
	contentScheduleAttrTypes = map[string]attr.Type{
		"id":        types.StringType,
		"name":      types.StringType,
		"time_zone": types.StringType,
		"intervals": types.ListType{ElemType: types.ObjectType{AttrTypes: contentIntervalAttrTypes}},
	}
)

// contentIntervalList lists intervals in Zendesk's order.
func contentIntervalList(api []zendesk.ScheduleInterval) types.List {
	vals := make([]attr.Value, 0, len(api))
	for _, iv := range api {
		vals = append(vals, contentIntervalObject(contentIntervalFromAPI(iv)))
	}
	return types.ListValueMust(types.ObjectType{AttrTypes: contentIntervalAttrTypes}, vals)
}

func contentDataIntervalsSchema() schema.ListNestedAttribute {
	return schema.ListNestedAttribute{
		Computed:            true,
		MarkdownDescription: "The weekly business hours, in Zendesk's order.",
		NestedObject: schema.NestedAttributeObject{
			Attributes: map[string]schema.Attribute{
				"day":        schema.StringAttribute{Computed: true, MarkdownDescription: "The day of the week, `sunday` to `saturday`."},
				"start_time": schema.StringAttribute{Computed: true, MarkdownDescription: "When business hours start, as `HH:MM`."},
				"end_time":   schema.StringAttribute{Computed: true, MarkdownDescription: "When business hours end, as `HH:MM`; `24:00` is midnight."},
			},
		},
	}
}

// NewScheduleDataSource returns the zendesk_schedule data source.
func NewScheduleDataSource() datasource.DataSource { return &scheduleDataSource{} }

type scheduleDataSource struct {
	client *zendesk.Client
}

type scheduleDataModel struct {
	ID        types.String `tfsdk:"id"`
	Name      types.String `tfsdk:"name"`
	TimeZone  types.String `tfsdk:"time_zone"`
	Intervals types.List   `tfsdk:"intervals"`
	Holidays  types.List   `tfsdk:"holidays"`
}

func (d *scheduleDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_schedule"
}

func (d *scheduleDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "One business hours schedule, by ID or by name, with its holidays.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "The schedule ID. Set this or `name`.",
			},
			"name": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "The schedule's name, matched exactly and then without case. Must match one schedule.",
			},
			"time_zone": schema.StringAttribute{Computed: true, MarkdownDescription: "The schedule's time zone, as Zendesk names it."},
			"intervals": contentDataIntervalsSchema(),
			"holidays": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The schedule's holidays, in Zendesk's order.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"id":         schema.StringAttribute{Computed: true, MarkdownDescription: "The holiday ID."},
						"name":       schema.StringAttribute{Computed: true, MarkdownDescription: "The holiday's name."},
						"start_date": schema.StringAttribute{Computed: true, MarkdownDescription: "The first day, as `YYYY-MM-DD`."},
						"end_date":   schema.StringAttribute{Computed: true, MarkdownDescription: "The last day, as `YYYY-MM-DD`."},
					},
				},
			},
		},
	}
}

func (d *scheduleDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("name")),
	}
}

func (d *scheduleDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *scheduleDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	if !requireClient(d.client, &resp.Diagnostics) {
		return
	}
	var m scheduleDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := m.ID.ValueString()
	if id == "" {
		var err error
		id, err = resolveImportID(ctx, d.client, zendesk.Schedules, m.Name.ValueString(), "zendesk_schedule",
			func(s zendesk.Schedule) string { return s.Name },
			func(s zendesk.Schedule) string { return zendesk.ID(s.ID) })
		if err != nil {
			resp.Diagnostics.AddError("Finding the schedule failed", explain(err))
			return
		}
	}
	s, err := zendesk.Find[zendesk.Schedule](ctx, d.client, zendesk.Schedules, id)
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Reading schedule %s failed", id), err)
		return
	}
	holidays, err := zendesk.ListHolidays(ctx, d.client, id)
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Listing the holidays of schedule %s failed", id), err)
		return
	}
	hs := make([]attr.Value, 0, len(holidays))
	for _, h := range holidays {
		hs = append(hs, types.ObjectValueMust(contentDataHolidayAttrTypes, map[string]attr.Value{
			"id":         types.StringValue(zendesk.ID(h.ID)),
			"name":       types.StringValue(h.Name),
			"start_date": types.StringValue(h.StartDate),
			"end_date":   types.StringValue(h.EndDate),
		}))
	}
	m = scheduleDataModel{
		ID:        types.StringValue(zendesk.ID(s.ID)),
		Name:      types.StringValue(s.Name),
		TimeZone:  types.StringValue(s.TimeZone),
		Intervals: contentIntervalList(s.Intervals),
		Holidays:  types.ListValueMust(types.ObjectType{AttrTypes: contentDataHolidayAttrTypes}, hs),
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

// NewSchedulesDataSource returns the zendesk_schedules data source.
func NewSchedulesDataSource() datasource.DataSource { return &schedulesDataSource{} }

type schedulesDataSource struct {
	client *zendesk.Client
}

type schedulesDataModel struct {
	Schedules types.List `tfsdk:"schedules"`
}

func (d *schedulesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_schedules"
}

func (d *schedulesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Every business hours schedule in the account, in Zendesk's order. Holidays aren't " +
			"included; read them with the `zendesk_schedule` data source.",
		Attributes: map[string]schema.Attribute{
			"schedules": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The schedules.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"id":        schema.StringAttribute{Computed: true, MarkdownDescription: "The schedule ID."},
						"name":      schema.StringAttribute{Computed: true, MarkdownDescription: "The schedule's name."},
						"time_zone": schema.StringAttribute{Computed: true, MarkdownDescription: "The schedule's time zone, as Zendesk names it."},
						"intervals": contentDataIntervalsSchema(),
					},
				},
			},
		},
	}
}

func (d *schedulesDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *schedulesDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	if !requireClient(d.client, &resp.Diagnostics) {
		return
	}
	schedules, err := zendesk.List[zendesk.Schedule](ctx, d.client, zendesk.Schedules)
	if err != nil {
		contentAPIError(&resp.Diagnostics, "Listing schedules failed", err, map[int]string{403: contentScheduleHint})
		return
	}
	vals := make([]attr.Value, 0, len(schedules))
	for _, s := range schedules {
		vals = append(vals, types.ObjectValueMust(contentScheduleAttrTypes, map[string]attr.Value{
			"id":        types.StringValue(zendesk.ID(s.ID)),
			"name":      types.StringValue(s.Name),
			"time_zone": types.StringValue(s.TimeZone),
			"intervals": contentIntervalList(s.Intervals),
		}))
	}
	list, diags := types.ListValue(types.ObjectType{AttrTypes: contentScheduleAttrTypes}, vals)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &schedulesDataModel{Schedules: list})...)
}
