// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"fmt"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

var (
	_ resource.ResourceWithConfigure      = &dynamicContentItemResource{}
	_ resource.ResourceWithImportState    = &dynamicContentItemResource{}
	_ resource.ResourceWithModifyPlan     = &dynamicContentItemResource{}
	_ resource.ResourceWithValidateConfig = &dynamicContentItemResource{}
)

const (
	contentDCHint = "Dynamic content needs the Professional plan or above, and an admin or an agent allowed to manage " +
		"dynamic content. With OAuth, Zendesk may also require the `dynamic_content:read` and " +
		"`dynamic_content:write` scopes: add them to the provider's `scope` (client credentials) or to the access token."
	contentVariantHint = "Variants must use locales the account has active (the zendesk_locales data source lists " +
		"them), one variant per locale, with non-empty content."
)

var contentVariantAttrTypes = map[string]attr.Type{
	"locale_id": types.StringType,
	"content":   types.StringType,
	"active":    types.BoolType,
	"default":   types.BoolType,
}

// NewDynamicContentItemResource returns the zendesk_dynamic_content_item
// resource.
func NewDynamicContentItemResource() resource.Resource { return &dynamicContentItemResource{} }

type dynamicContentItemResource struct {
	client *zendesk.Client
}

type dynamicContentItemModel struct {
	ID              types.String   `tfsdk:"id"`
	Name            types.String   `tfsdk:"name"`
	DefaultLocaleID types.String   `tfsdk:"default_locale_id"`
	Placeholder     types.String   `tfsdk:"placeholder"`
	Variants        types.Set      `tfsdk:"variants"`
	Timeouts        timeouts.Value `tfsdk:"timeouts"`
}

type contentVariantModel struct {
	LocaleID types.String
	Content  types.String
	Active   types.Bool
	Default  types.Bool
}

func contentVariantsFromSet(l types.Set) []contentVariantModel {
	if !known(l) {
		return nil
	}
	out := make([]contentVariantModel, 0, len(l.Elements()))
	for _, el := range l.Elements() {
		obj, ok := el.(types.Object)
		if !ok || !known(obj) {
			continue
		}
		a := obj.Attributes()
		v := contentVariantModel{
			LocaleID: types.StringUnknown(), Content: types.StringUnknown(),
			Active: types.BoolUnknown(), Default: types.BoolUnknown(),
		}
		if x, ok := a["locale_id"].(types.String); ok {
			v.LocaleID = x
		}
		if x, ok := a["content"].(types.String); ok {
			v.Content = x
		}
		if x, ok := a["active"].(types.Bool); ok {
			v.Active = x
		}
		if x, ok := a["default"].(types.Bool); ok {
			v.Default = x
		}
		out = append(out, v)
	}
	return out
}

func contentVariantSet(vs []contentVariantModel) types.Set {
	vals := make([]attr.Value, 0, len(vs))
	for _, v := range vs {
		vals = append(vals, types.ObjectValueMust(contentVariantAttrTypes, map[string]attr.Value{
			"locale_id": v.LocaleID, "content": v.Content, "active": v.Active, "default": v.Default,
		}))
	}
	return types.SetValueMust(types.ObjectType{AttrTypes: contentVariantAttrTypes}, vals)
}

// contentVariantsState is the state value of Zendesk's variants.
func contentVariantsState(api []zendesk.DynamicContentVariant) types.Set {
	out := make([]contentVariantModel, 0, len(api))
	for _, v := range api {
		out = append(out, contentVariantModel{
			LocaleID: types.StringValue(zendesk.ID(v.LocaleID)), Content: types.StringValue(v.Content),
			Active: types.BoolValue(v.Active), Default: types.BoolValue(v.Default),
		})
	}
	return contentVariantSet(out)
}

// contentDefaultLocale is the default variant's locale, which Zendesk
// keeps as the item's default locale.
func contentDefaultLocale(item *zendesk.DynamicContentItem) string {
	for _, v := range item.Variants {
		if v.Default {
			return zendesk.ID(v.LocaleID)
		}
	}
	return zendesk.ID(item.DefaultLocaleID)
}

func (m *dynamicContentItemModel) fromAPI(item *zendesk.DynamicContentItem) {
	m.ID = types.StringValue(zendesk.ID(item.ID))
	m.Name = types.StringValue(item.Name)
	m.DefaultLocaleID = types.StringValue(contentDefaultLocale(item))
	m.Placeholder = types.StringValue(item.Placeholder)
	m.Variants = contentVariantsState(item.Variants)
}

// desired returns the configured variants and the default locale.
func (m *dynamicContentItemModel) desired() ([]contentVariant, int64) {
	def, _ := zendesk.ParseID(m.DefaultLocaleID.ValueString())
	var out []contentVariant
	for _, v := range contentVariantsFromSet(m.Variants) {
		loc, err := zendesk.ParseID(v.LocaleID.ValueString())
		if err != nil {
			continue
		}
		d := contentVariant{LocaleID: loc, Content: v.Content.ValueString()}
		if known(v.Active) {
			b := v.Active.ValueBool()
			d.Active = &b
		}
		out = append(out, d)
	}
	return out, def
}

func (m *dynamicContentItemModel) createBody() map[string]any {
	vs, def := m.desired()
	variants := make([]map[string]any, 0, len(vs))
	for _, v := range vs {
		item := map[string]any{"locale_id": v.LocaleID, "content": v.Content, "default": v.LocaleID == def}
		if v.Active != nil {
			item["active"] = *v.Active
		}
		variants = append(variants, item)
	}
	return map[string]any{"name": m.Name.ValueString(), "default_locale_id": def, "variants": variants}
}

func (r *dynamicContentItemResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_dynamic_content_item"
}

func (r *dynamicContentItemResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	numeric := stringvalidator.RegexMatches(numericRE, "must be a numeric locale ID")
	resp.Schema = schema.Schema{
		MarkdownDescription: "A dynamic content item: text with a variant per locale, inserted wherever its " +
			"`placeholder` is used, such as in field titles, macros and triggers. Variants are created, updated " +
			"and deleted to match the configuration. " + contentDCHint,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The item ID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The item's name, unique in the account. Zendesk derives the placeholder from the " +
					"name on creation; renaming keeps the placeholder Zendesk has.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"default_locale_id": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The ID of the default variant's locale, used when no variant matches the " +
					"user's locale. One of the variants must use it. Changing it makes that variant the default.",
				Validators: []validator.String{numeric},
			},
			"placeholder": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The placeholder that inserts the item, such as `{{dc.order_status}}`.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"variants": schema.SetNestedAttribute{
				Required: true,
				MarkdownDescription: "The item's content, one variant per locale. Variants are matched by " +
					"`locale_id`: Zendesk's variants not listed here are deleted. " +
					contentVariantHint,
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"locale_id": schema.StringAttribute{
							Required:            true,
							MarkdownDescription: "The ID of the variant's locale, which must be active in the account.",
							Validators:          []validator.String{numeric},
						},
						"content": schema.StringAttribute{
							Required:            true,
							MarkdownDescription: "The text for this locale.",
							Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
						},
						"active": schema.BoolAttribute{
							Optional: true,
							Computed: true,
							MarkdownDescription: "Whether Zendesk uses the variant; an inactive variant is skipped even " +
								"when the user's locale matches. Left as Zendesk has it when omitted; new variants " +
								"are active. The default variant can't be inactive.",
						},
						"default": schema.BoolAttribute{
							Optional: true,
							Computed: true,
							MarkdownDescription: "Whether this is the default variant. Follows `default_locale_id`; " +
								"when set, it must agree with it.",
						},
					},
				},
				Validators: []validator.Set{setvalidator.SizeAtLeast(1)},
			},
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Read: true, Update: true, Delete: true}),
		},
	}
}

func (r *dynamicContentItemResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *dynamicContentItemResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg dynamicContentItemModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() || !known(cfg.Variants) {
		return
	}
	p := path.Root("variants")
	def := cfg.DefaultLocaleID
	seen := map[string]bool{}
	allKnown := true
	for _, v := range contentVariantsFromSet(cfg.Variants) {
		if !known(v.LocaleID) {
			allKnown = false
			continue
		}
		loc := v.LocaleID.ValueString()
		if seen[loc] {
			resp.Diagnostics.AddAttributeError(p, "Duplicate variant locale",
				fmt.Sprintf("Locale %s has more than one variant. Zendesk allows one variant per locale.", loc))
		}
		seen[loc] = true
		if !known(def) {
			continue
		}
		isDef := loc == def.ValueString()
		switch {
		case known(v.Default) && v.Default.ValueBool() && !isDef:
			resp.Diagnostics.AddAttributeError(p, "Default variant doesn't match default_locale_id",
				fmt.Sprintf("The variant for locale %s has default = true, but default_locale_id is %s.", loc, def.ValueString()))
		case known(v.Default) && !v.Default.ValueBool() && isDef:
			resp.Diagnostics.AddAttributeError(p, "Default variant doesn't match default_locale_id",
				fmt.Sprintf("The variant for locale %s is the default_locale_id's, so it can't have default = false.", loc))
		case isDef && known(v.Active) && !v.Active.ValueBool():
			resp.Diagnostics.AddAttributeError(p, "The default variant must be active",
				fmt.Sprintf("Zendesk can't deactivate the default variant (locale %s). Make another variant the "+
					"default first.", loc))
		}
	}
	if allKnown && known(def) && !seen[def.ValueString()] {
		resp.Diagnostics.AddAttributeError(path.Root("default_locale_id"), "No variant for the default locale",
			fmt.Sprintf("default_locale_id is %s, but no variant uses that locale.", def.ValueString()))
	}
}

func (r *dynamicContentItemResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var plan dynamicContentItemModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	prior := map[string]contentVariantModel{}
	if !req.State.Raw.IsNull() {
		var state dynamicContentItemModel
		resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
		if resp.Diagnostics.HasError() {
			return
		}
		if !plan.Name.Equal(state.Name) {
			// Zendesk may derive a new placeholder from the new name.
			plan.Placeholder = types.StringUnknown()
		}
		for _, v := range contentVariantsFromSet(state.Variants) {
			prior[v.LocaleID.ValueString()] = v
		}
	}
	vs := contentVariantsFromSet(plan.Variants)
	for i, v := range vs {
		if !known(v.LocaleID) {
			continue
		}
		loc := v.LocaleID.ValueString()
		isDefault := known(plan.DefaultLocaleID) && loc == plan.DefaultLocaleID.ValueString()
		if v.Active.IsUnknown() {
			if p, ok := prior[loc]; ok && known(p.Active) {
				vs[i].Active = p.Active
			}
			if isDefault {
				// The default variant is always active.
				vs[i].Active = types.BoolValue(true)
			}
		}
		if v.Default.IsUnknown() && known(plan.DefaultLocaleID) {
			vs[i].Default = types.BoolValue(loc == plan.DefaultLocaleID.ValueString())
		}
	}
	if known(plan.Variants) {
		plan.Variants = contentVariantSet(vs)
	}
	resp.Diagnostics.Append(resp.Plan.Set(ctx, &plan)...)
}

// applyVariants writes the variant changes and returns the item as Zendesk
// has it afterwards.
func (r *dynamicContentItemResource) applyVariants(ctx context.Context, item *zendesk.DynamicContentItem, m *dynamicContentItemModel, diags *diag.Diagnostics) *zendesk.DynamicContentItem {
	itemID := zendesk.ID(item.ID)
	desired, def := m.desired()
	steps := contentVariantSteps(item.Variants, desired, def)
	if len(steps) == 0 {
		return item
	}
	ids := make(map[int64]int64, len(item.Variants))
	for _, v := range item.Variants {
		ids[v.LocaleID] = v.ID
	}
	hints := map[int]string{http.StatusForbidden: contentDCHint, http.StatusUnprocessableEntity: contentVariantHint}
	for _, st := range steps {
		var err error
		switch st.Op {
		case "create":
			var v *zendesk.DynamicContentVariant
			if v, err = zendesk.CreateDynamicContentVariant(ctx, r.client, itemID, st.Body); err == nil {
				ids[st.LocaleID] = v.ID
			}
		case "update":
			err = zendesk.UpdateDynamicContentVariant(ctx, r.client, itemID, zendesk.ID(ids[st.LocaleID]), st.Body)
		case "delete":
			err = zendesk.DeleteDynamicContentVariant(ctx, r.client, itemID, zendesk.ID(ids[st.LocaleID]))
		}
		if err != nil {
			verb := map[string]string{"create": "Creating", "update": "Updating", "delete": "Deleting"}[st.Op]
			contentAPIError(diags, fmt.Sprintf("%s the locale %d variant of dynamic content item %s failed", verb, st.LocaleID, itemID), err, hints)
			break
		}
	}
	after, err := zendesk.Read[zendesk.DynamicContentItem](ctx, r.client, zendesk.DynamicContentItems, itemID)
	if err != nil {
		addAPIError(diags, fmt.Sprintf("Reading dynamic content item %s failed", itemID), err)
		return item
	}
	if !diags.HasError() && contentDefaultLocale(after) != zendesk.ID(def) {
		diags.AddError(fmt.Sprintf("Zendesk didn't change the default locale of dynamic content item %s", itemID),
			fmt.Sprintf("The variant for locale %d was made the default, but Zendesk reports locale %s as the default. "+
				"Change the default variant in Zendesk, then run apply again.", def, contentDefaultLocale(after)))
	}
	return after
}

// existingID returns the ID of the item named name when a create failed
// validation, or "".
func (r *dynamicContentItemResource) existingID(ctx context.Context, name string, err error) string {
	if zendesk.KindOf(err) != zendesk.KindInvalid {
		return ""
	}
	r.client.Invalidate(zendesk.DynamicContentItems.Kind)
	items, lerr := zendesk.List[zendesk.DynamicContentItem](ctx, r.client, zendesk.DynamicContentItems)
	if lerr != nil {
		return ""
	}
	for _, i := range items {
		if i.Name == name {
			return zendesk.ID(i.ID)
		}
	}
	return ""
}

func (r *dynamicContentItemResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan dynamicContentItemModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Create, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	name := plan.Name.ValueString()
	item, err := createObject(ctx, r.client, zendesk.DynamicContentItems, plan.createBody(),
		func(i zendesk.DynamicContentItem) bool { return i.Name == name },
		func(i zendesk.DynamicContentItem) string { return i.CreatedAt },
		func(i zendesk.DynamicContentItem) string { return zendesk.ID(i.ID) })
	if err != nil {
		summary := fmt.Sprintf("Creating dynamic content item %q failed", name)
		if id := r.existingID(ctx, name, err); id != "" {
			resp.Diagnostics.AddError(summary, fmt.Sprintf("A dynamic content item named %q already exists (ID %s), and "+
				"names are unique. %s\n\n%s", name, id, importHint("zendesk_dynamic_content_item", id), explain(err)))
			return
		}
		contentAPIError(&resp.Diagnostics, summary, err,
			map[int]string{http.StatusForbidden: contentDCHint, http.StatusUnprocessableEntity: contentVariantHint})
		return
	}
	// Zendesk may ignore some variant settings on creation, and an adopted
	// item keeps its variants: put them right. A failure leaves the item in
	// state, tainted.
	item = r.applyVariants(ctx, item, &plan, &resp.Diagnostics)
	plan.fromAPI(item)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *dynamicContentItemResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state dynamicContentItemModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Read, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	id := state.ID.ValueString()
	item, err := zendesk.Find[zendesk.DynamicContentItem](ctx, r.client, zendesk.DynamicContentItems, id)
	if zendesk.IsNotFound(err) {
		removedWarning(&resp.Diagnostics, fmt.Sprintf("Dynamic content item %s", id))
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		contentAPIError(&resp.Diagnostics, fmt.Sprintf("Reading dynamic content item %s failed", id), err,
			map[int]string{http.StatusForbidden: contentDCHint})
		return
	}
	state.fromAPI(item)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *dynamicContentItemResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan, prior dynamicContentItemModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Update, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	id := prior.ID.ValueString()
	var item *zendesk.DynamicContentItem
	var err error
	if !plan.Name.Equal(prior.Name) {
		// The name is the only item attribute Zendesk updates.
		item, err = zendesk.Update[zendesk.DynamicContentItem](ctx, r.client, zendesk.DynamicContentItems, id,
			map[string]any{"name": plan.Name.ValueString()})
	}
	if err == nil && item == nil {
		item, err = zendesk.Read[zendesk.DynamicContentItem](ctx, r.client, zendesk.DynamicContentItems, id)
	}
	if err != nil {
		contentAPIError(&resp.Diagnostics, fmt.Sprintf("Updating dynamic content item %s failed", id), err,
			map[int]string{http.StatusForbidden: contentDCHint})
		return
	}
	item = r.applyVariants(ctx, item, &plan, &resp.Diagnostics)
	plan.fromAPI(item)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *dynamicContentItemResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state dynamicContentItemModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Delete, defaultTimeout, &resp.Diagnostics)
	defer cancel()
	if err := zendesk.Delete(ctx, r.client, zendesk.DynamicContentItems, state.ID.ValueString()); err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Deleting dynamic content item %s failed", state.ID.ValueString()), err)
	}
}

func (r *dynamicContentItemResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	id, err := resolveImportID(ctx, r.client, zendesk.DynamicContentItems, req.ID, "zendesk_dynamic_content_item",
		func(i zendesk.DynamicContentItem) string { return i.Name },
		func(i zendesk.DynamicContentItem) string { return zendesk.ID(i.ID) })
	if err != nil {
		resp.Diagnostics.AddError("Importing zendesk_dynamic_content_item failed", explain(err))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}
