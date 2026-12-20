// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

var (
	_ resource.ResourceWithConfigure      = &scheduleResource{}
	_ resource.ResourceWithImportState    = &scheduleResource{}
	_ resource.ResourceWithValidateConfig = &scheduleResource{}
)

const (
	contentTimeZoneKey = "time_zone_alias"

	contentScheduleHint = "Business hours schedules need the Professional plan or above, and more than one schedule " +
		"needs Enterprise. Managing them needs an admin."
	contentHolidayHint = "Zendesk accepts holidays that start no more than two years in the past and end no more than " +
		"two years in the future, with end_date on or after start_date."
)

var (
	contentIntervalAttrTypes = map[string]attr.Type{
		"day":        types.StringType,
		"start_time": types.StringType,
		"end_time":   types.StringType,
	}
	contentHolidayAttrTypes = map[string]attr.Type{
		"name":       types.StringType,
		"start_date": types.StringType,
		"end_date":   types.StringType,
	}
)

// NewScheduleResource returns the zendesk_schedule resource.
func NewScheduleResource() resource.Resource { return &scheduleResource{} }

type scheduleResource struct {
	client *zendesk.Client
}

type scheduleModel struct {
	ID        types.String   `tfsdk:"id"`
	Name      types.String   `tfsdk:"name"`
	TimeZone  types.String   `tfsdk:"time_zone"`
	Intervals types.Set      `tfsdk:"intervals"`
	Holidays  types.Set      `tfsdk:"holidays"`
	Timeouts  timeouts.Value `tfsdk:"timeouts"`
}

// contentTimeZoneAlias records a time zone Zendesk stored under another
// name than the one sent, so the configured name is kept while Zendesk
// keeps that name.
type contentTimeZoneAlias struct {
	Sent   string `json:"sent"`
	Stored string `json:"stored"`
}

// contentPrivate reads and writes private state.
type contentPrivate interface {
	GetKey(context.Context, string) ([]byte, diag.Diagnostics)
	SetKey(context.Context, string, []byte) diag.Diagnostics
}

func contentGetAlias(ctx context.Context, p contentPrivate) contentTimeZoneAlias {
	var a contentTimeZoneAlias
	if p == nil {
		return a
	}
	b, _ := p.GetKey(ctx, contentTimeZoneKey)
	_ = json.Unmarshal(b, &a)
	return a
}

// contentTimeZoneAfterWrite returns the time zone to keep in state after a
// write that sent sent and got stored back, and records the alias.
func contentTimeZoneAfterWrite(ctx context.Context, p contentPrivate, sent, stored string, diags *diag.Diagnostics) types.String {
	if sent == stored {
		diags.Append(p.SetKey(ctx, contentTimeZoneKey, nil)...)
		return types.StringValue(stored)
	}
	b, _ := json.Marshal(contentTimeZoneAlias{Sent: sent, Stored: stored})
	diags.Append(p.SetKey(ctx, contentTimeZoneKey, b)...)
	return types.StringValue(sent)
}

func contentIntervalsFromSet(s types.Set) []contentInterval {
	if !known(s) {
		return nil
	}
	out := make([]contentInterval, 0, len(s.Elements()))
	for _, el := range s.Elements() {
		obj, ok := el.(types.Object)
		if !ok || !known(obj) {
			continue
		}
		a := obj.Attributes()
		day, _ := a["day"].(types.String)
		start, _ := a["start_time"].(types.String)
		end, _ := a["end_time"].(types.String)
		if !known(day) || !known(start) || !known(end) {
			continue
		}
		out = append(out, contentInterval{Day: day.ValueString(), Start: start.ValueString(), End: end.ValueString()})
	}
	return out
}

func contentIntervalObject(iv contentInterval) types.Object {
	return types.ObjectValueMust(contentIntervalAttrTypes, map[string]attr.Value{
		"day":        types.StringValue(iv.Day),
		"start_time": types.StringValue(iv.Start),
		"end_time":   types.StringValue(iv.End),
	})
}

func contentIntervalSet(api []zendesk.ScheduleInterval) types.Set {
	vals := make([]attr.Value, 0, len(api))
	for _, iv := range api {
		vals = append(vals, contentIntervalObject(contentIntervalFromAPI(iv)))
	}
	return types.SetValueMust(types.ObjectType{AttrTypes: contentIntervalAttrTypes}, vals)
}

// contentIntervalsToAPI converts configured intervals; invalid ones are
// reported at plan time and skipped here.
func contentIntervalsToAPI(ivs []contentInterval) []zendesk.ScheduleInterval {
	out := make([]zendesk.ScheduleInterval, 0, len(ivs))
	for _, iv := range ivs {
		if api, err := iv.toAPI(); err == nil {
			out = append(out, api)
		}
	}
	return out
}

// contentIntervalsState keeps the configured intervals when Zendesk's
// describe the same business hours.
func contentIntervalsState(prior types.Set, api []zendesk.ScheduleInterval) types.Set {
	if known(prior) && contentSameHours(contentIntervalsToAPI(contentIntervalsFromSet(prior)), api) {
		return prior
	}
	return contentIntervalSet(api)
}

func contentHolidaysFromSet(s types.Set) []contentHoliday {
	if !known(s) {
		return nil
	}
	out := make([]contentHoliday, 0, len(s.Elements()))
	for _, el := range s.Elements() {
		obj, ok := el.(types.Object)
		if !ok || !known(obj) {
			continue
		}
		a := obj.Attributes()
		name, _ := a["name"].(types.String)
		start, _ := a["start_date"].(types.String)
		end, _ := a["end_date"].(types.String)
		out = append(out, contentHoliday{Name: name.ValueString(), StartDate: start.ValueString(), EndDate: end.ValueString()})
	}
	return out
}

func contentHolidaySet(api []zendesk.Holiday) types.Set {
	vals := make([]attr.Value, 0, len(api))
	for _, h := range api {
		vals = append(vals, types.ObjectValueMust(contentHolidayAttrTypes, map[string]attr.Value{
			"name":       types.StringValue(h.Name),
			"start_date": types.StringValue(h.StartDate),
			"end_date":   types.StringValue(h.EndDate),
		}))
	}
	return types.SetValueMust(types.ObjectType{AttrTypes: contentHolidayAttrTypes}, vals)
}

func (r *scheduleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_schedule"
}

func (r *scheduleResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A business hours schedule: weekly business hours and holidays in a time zone, used by " +
			"SLA policies and business-hours conditions. Optional attributes left out of the configuration keep the " +
			"value Zendesk has. " + contentScheduleHint,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The schedule ID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The schedule's name.",
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"time_zone": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The schedule's time zone, as Zendesk names it, such as `Eastern Time (US & " +
					"Canada)` or `London`; `GET /api/v2/time_zones` lists the names. When Zendesk stores a value " +
					"under another name, the configured value is kept in state as long as Zendesk keeps that name.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"intervals": schema.SetNestedAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "The weekly business hours. Left as Zendesk has them when omitted; a new " +
					"schedule starts with Monday to Friday, 09:00 to 17:00. Every change replaces the whole week. " +
					"Intervals can't overlap or span calendar days: to cover midnight, end one interval at `24:00` " +
					"and start the next day's at `00:00`. Two sets of intervals that cover the same hours, such " +
					"as 09:00-12:00 plus 12:00-17:00 and 09:00-17:00, are treated as equal.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"day": schema.StringAttribute{
							Required:            true,
							MarkdownDescription: "The day of the week, lowercase: `sunday` to `saturday`.",
							Validators:          []validator.String{stringvalidator.OneOf(contentDays...)},
						},
						"start_time": schema.StringAttribute{
							Required:            true,
							MarkdownDescription: "When business hours start, as `HH:MM` on a 24-hour clock, from `00:00` to `23:59`.",
							Validators: []validator.String{
								stringvalidator.RegexMatches(contentStartRE, "must be HH:MM, from 00:00 to 23:59"),
							},
						},
						"end_time": schema.StringAttribute{
							Required: true,
							MarkdownDescription: "When business hours end, as `HH:MM` on a 24-hour clock, after " +
								"`start_time`. `24:00` is midnight at the end of the day.",
							Validators: []validator.String{
								stringvalidator.RegexMatches(contentEndRE, "must be HH:MM, from 00:01 to 24:00"),
							},
						},
					},
				},
				PlanModifiers: []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
			},
			"holidays": schema.SetNestedAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "The schedule's holidays. Left as Zendesk has them when omitted; set `[]` to " +
					"remove every holiday. When set, holidays are created, updated (matched by name) and deleted " +
					"to match. " + contentHolidayHint,
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"name": schema.StringAttribute{
							Required:            true,
							MarkdownDescription: "The holiday's name.",
							Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
						},
						"start_date": schema.StringAttribute{
							Required:            true,
							MarkdownDescription: "The first day of the holiday, as `YYYY-MM-DD`.",
							Validators:          []validator.String{stringvalidator.RegexMatches(contentDateRE, "must be a date as YYYY-MM-DD")},
						},
						"end_date": schema.StringAttribute{
							Required:            true,
							MarkdownDescription: "The last day of the holiday, as `YYYY-MM-DD`. Same as `start_date` for one day.",
							Validators:          []validator.String{stringvalidator.RegexMatches(contentDateRE, "must be a date as YYYY-MM-DD")},
						},
					},
				},
				PlanModifiers: []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
			},
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Read: true, Update: true, Delete: true}),
		},
	}
}

func (r *scheduleResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *scheduleResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg scheduleModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ivs := contentIntervalsFromSet(cfg.Intervals)
	for _, iv := range ivs {
		if _, err := iv.toAPI(); err != nil && contentDayIndex(iv.Day) >= 0 && contentStartRE.MatchString(iv.Start) &&
			contentEndRE.MatchString(iv.End) {
			resp.Diagnostics.AddAttributeError(path.Root("intervals"), "Invalid interval", err.Error()+".")
		}
	}
	if msg := contentOverlaps(ivs); msg != "" {
		resp.Diagnostics.AddAttributeError(path.Root("intervals"), "Overlapping intervals",
			"Intervals can't overlap: "+msg+".")
	}
	for _, h := range contentHolidaysFromSet(cfg.Holidays) {
		if h.StartDate == "" || h.EndDate == "" {
			continue
		}
		for _, d := range []string{h.StartDate, h.EndDate} {
			if contentDateRE.MatchString(d) && !contentValidDate(d) {
				resp.Diagnostics.AddAttributeError(path.Root("holidays"), "Invalid holiday date",
					fmt.Sprintf("Holiday %q: %s is not a calendar date.", h.Name, d))
			}
		}
		if contentValidDate(h.StartDate) && contentValidDate(h.EndDate) && h.EndDate < h.StartDate {
			resp.Diagnostics.AddAttributeError(path.Root("holidays"), "Holiday ends before it starts",
				fmt.Sprintf("Holiday %q: end_date %s is before start_date %s.", h.Name, h.EndDate, h.StartDate))
		}
	}
}

func (m *scheduleModel) body() map[string]any {
	return map[string]any{"name": m.Name.ValueString(), "time_zone": m.TimeZone.ValueString()}
}

// syncIntervals puts the planned intervals on the schedule when they
// differ from current, and returns the state value.
func (r *scheduleResource) syncIntervals(ctx context.Context, id string, plan types.Set, current []zendesk.ScheduleInterval, diags *diag.Diagnostics) types.Set {
	if !known(plan) {
		return contentIntervalSet(current)
	}
	want := contentIntervalsToAPI(contentIntervalsFromSet(plan))
	if contentSameHours(want, current) {
		return plan
	}
	got, err := zendesk.UpdateScheduleIntervals(ctx, r.client, id, want)
	if err != nil {
		addAPIError(diags, fmt.Sprintf("Updating the intervals of schedule %s failed", id), err)
		return contentIntervalSet(current)
	}
	if !contentSameHours(want, got) {
		diags.AddError(fmt.Sprintf("Zendesk changed the intervals of schedule %s", id),
			"Zendesk accepted the intervals but stored different business hours. Check the intervals in Zendesk and "+
				"report it as a provider issue.")
		return contentIntervalSet(got)
	}
	return plan
}

// syncHolidays creates, updates and deletes holidays to match the plan,
// and returns the state value.
func (r *scheduleResource) syncHolidays(ctx context.Context, id string, plan types.Set, diags *diag.Diagnostics) types.Set {
	current, err := zendesk.ListHolidays(ctx, r.client, id)
	if err != nil {
		addAPIError(diags, fmt.Sprintf("Listing the holidays of schedule %s failed", id), err)
		return types.SetValueMust(types.ObjectType{AttrTypes: contentHolidayAttrTypes}, nil)
	}
	if !known(plan) {
		return contentHolidaySet(current)
	}
	deletes, updates, creates := contentHolidayChanges(current, contentHolidaysFromSet(plan))
	if len(deletes)+len(updates)+len(creates) == 0 {
		return plan
	}
	hints := map[int]string{http.StatusUnprocessableEntity: contentHolidayHint}
	fail := func(what string, err error) types.Set {
		contentAPIError(diags, fmt.Sprintf("%s of schedule %s failed", what, id), err, hints)
		if now, lerr := zendesk.ListHolidays(ctx, r.client, id); lerr == nil {
			return contentHolidaySet(now)
		}
		return contentHolidaySet(current)
	}
	for _, hid := range deletes {
		if err := zendesk.DeleteHoliday(ctx, r.client, id, zendesk.ID(hid)); err != nil {
			return fail(fmt.Sprintf("Deleting holiday %d", hid), err)
		}
	}
	for _, u := range updates {
		body := map[string]any{"name": u.To.Name, "start_date": u.To.StartDate, "end_date": u.To.EndDate}
		if _, err := zendesk.UpdateHoliday(ctx, r.client, id, zendesk.ID(u.ID), body); err != nil {
			return fail(fmt.Sprintf("Updating holiday %q", u.To.Name), err)
		}
	}
	for _, h := range creates {
		body := map[string]any{"name": h.Name, "start_date": h.StartDate, "end_date": h.EndDate}
		if _, err := zendesk.CreateHoliday(ctx, r.client, id, body); err != nil {
			return fail(fmt.Sprintf("Creating holiday %q", h.Name), err)
		}
	}
	after, err := zendesk.ListHolidays(ctx, r.client, id)
	if err != nil {
		addAPIError(diags, fmt.Sprintf("Listing the holidays of schedule %s failed", id), err)
		return plan
	}
	got := contentHolidaySet(after)
	if !got.Equal(plan) {
		diags.AddError(fmt.Sprintf("Zendesk changed the holidays of schedule %s", id),
			"Zendesk accepted the holidays but stored them differently. Check the holidays in Zendesk and report it "+
				"as a provider issue.")
	}
	return got
}

func (r *scheduleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan scheduleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Create, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	name := plan.Name.ValueString()
	s, err := createObject(ctx, r.client, zendesk.Schedules, plan.body(),
		func(s zendesk.Schedule) bool { return s.Name == name },
		func(s zendesk.Schedule) string { return s.CreatedAt },
		func(s zendesk.Schedule) string { return zendesk.ID(s.ID) })
	if err != nil {
		contentAPIError(&resp.Diagnostics, fmt.Sprintf("Creating schedule %q failed", name), err,
			map[int]string{http.StatusForbidden: contentScheduleHint, http.StatusNotFound: contentScheduleHint})
		return
	}
	id := zendesk.ID(s.ID)
	state := plan
	state.ID = types.StringValue(id)
	state.Name = types.StringValue(s.Name)
	state.TimeZone = contentTimeZoneAfterWrite(ctx, resp.Private, plan.TimeZone.ValueString(), s.TimeZone, &resp.Diagnostics)
	// Anything that fails from here leaves the schedule in state, tainted.
	state.Intervals = r.syncIntervals(ctx, id, plan.Intervals, s.Intervals, &resp.Diagnostics)
	state.Holidays = r.syncHolidays(ctx, id, plan.Holidays, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *scheduleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state scheduleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Read, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	id := state.ID.ValueString()
	s, err := zendesk.Find[zendesk.Schedule](ctx, r.client, zendesk.Schedules, id)
	var holidays []zendesk.Holiday
	if err == nil {
		holidays, err = zendesk.ListHolidays(ctx, r.client, id)
	}
	if zendesk.IsNotFound(err) {
		removedWarning(&resp.Diagnostics, fmt.Sprintf("Schedule %s", id))
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Reading schedule %s failed", id), err)
		return
	}
	state.ID = types.StringValue(zendesk.ID(s.ID))
	state.Name = types.StringValue(s.Name)
	// Keep the configured name while Zendesk still has the name it stored
	// for it.
	alias := contentGetAlias(ctx, req.Private)
	aliased := alias.Sent != "" && alias.Stored == s.TimeZone && alias.Sent == state.TimeZone.ValueString()
	if !aliased {
		state.TimeZone = types.StringValue(s.TimeZone)
	}
	state.Intervals = contentIntervalsState(state.Intervals, s.Intervals)
	state.Holidays = contentHolidaySet(holidays)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *scheduleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan, prior scheduleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Update, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	id := prior.ID.ValueString()
	state := plan
	state.ID = prior.ID
	if !plan.Name.Equal(prior.Name) || !plan.TimeZone.Equal(prior.TimeZone) {
		s, err := zendesk.Update[zendesk.Schedule](ctx, r.client, zendesk.Schedules, id, plan.body())
		if err == nil && s == nil {
			s, err = zendesk.Read[zendesk.Schedule](ctx, r.client, zendesk.Schedules, id)
		}
		if err != nil {
			addAPIError(&resp.Diagnostics, fmt.Sprintf("Updating schedule %s failed", id), err)
			return
		}
		state.Name = types.StringValue(s.Name)
		state.TimeZone = contentTimeZoneAfterWrite(ctx, resp.Private, plan.TimeZone.ValueString(), s.TimeZone, &resp.Diagnostics)
	}
	if known(plan.Intervals) {
		current := contentIntervalsToAPI(contentIntervalsFromSet(prior.Intervals))
		state.Intervals = r.syncIntervals(ctx, id, plan.Intervals, current, &resp.Diagnostics)
	}
	if known(plan.Holidays) && !plan.Holidays.Equal(prior.Holidays) {
		state.Holidays = r.syncHolidays(ctx, id, plan.Holidays, &resp.Diagnostics)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *scheduleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state scheduleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Delete, defaultTimeout, &resp.Diagnostics)
	defer cancel()
	if err := zendesk.Delete(ctx, r.client, zendesk.Schedules, state.ID.ValueString()); err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Deleting schedule %s failed", state.ID.ValueString()), err)
	}
}

func (r *scheduleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	id, err := resolveImportID(ctx, r.client, zendesk.Schedules, strings.TrimSpace(req.ID), "zendesk_schedule",
		func(s zendesk.Schedule) string { return s.Name },
		func(s zendesk.Schedule) string { return zendesk.ID(s.ID) })
	if err != nil {
		resp.Diagnostics.AddError("Importing zendesk_schedule failed", explain(err))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}
