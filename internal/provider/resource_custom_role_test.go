// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

// acctRoleConf checks a permission of a faked role's configuration.
func (e *testEnv) acctRoleConf(id *string, key string, want any) resource.TestCheckFunc {
	return e.checkFake("custom_roles", id, func(o fake.Object) error {
		conf, _ := o["configuration"].(map[string]any)
		if got := fmt.Sprint(conf[key]); got != fmt.Sprint(want) {
			return fmt.Errorf("custom role %s: configuration.%s is %s, want %v", *id, key, got, want)
		}
		return nil
	})
}

func TestAccCustomRole_lifecycle(t *testing.T) {
	e := newTestEnv(t)
	name := e.name("tier1")
	addr := "zendesk_custom_role.test"
	var id string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_custom_role" "test" {
  name        = %q
  description = "First line"
  configuration = {
    ticket_access  = "all"
    macro_access   = "readonly"
    manage_triggers = true
    custom_objects = {
      shipment = ["update", "read"]
    }
  }
}`, name),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID(addr, &id),
					resource.TestCheckResourceAttr(addr, "name", name),
					resource.TestCheckResourceAttr(addr, "description", "First line"),
					resource.TestCheckResourceAttr(addr, "role_type", "0"),
					resource.TestCheckResourceAttr(addr, "configuration.ticket_access", "all"),
					resource.TestCheckResourceAttr(addr, "configuration.macro_access", "readonly"),
					resource.TestCheckResourceAttr(addr, "configuration.manage_triggers", "true"),
					resource.TestCheckResourceAttr(addr, "configuration.custom_objects.shipment.#", "2"),
					// Unconfigured permissions get Zendesk's defaults.
					resource.TestCheckResourceAttr(addr, "configuration.ticket_editing", "true"),
					resource.TestCheckResourceAttr(addr, "configuration.view_access", "manage-personal"),
					e.acctRoleConf(&id, "ticket_access", "all"),
					e.acctRoleConf(&id, "manage_triggers", true),
					e.acctCheckLastItem("POST /api/v2/custom_roles", "custom_role", func(r map[string]any) error {
						conf, _ := r["configuration"].(map[string]any)
						if len(conf) != 4 {
							return fmt.Errorf("create sent %d permissions, want the 4 configured: %v", len(conf), conf)
						}
						scopes := fmt.Sprint(conf["custom_objects"])
						if scopes != "map[shipment:map[scopes:[read update]]]" {
							return fmt.Errorf("custom_objects sent as %s", scopes)
						}
						return nil
					}),
				),
			},
			importStep(addr),
			importByStep(addr, name),
			importByStep(addr, strings.ToUpper(name)),
			{
				// Omitted attributes and permissions keep Zendesk's value.
				Config: e.config(`
resource "zendesk_custom_role" "test" {
  name = %q
}`, name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					e.fakeEquals("custom_roles", &id, "description", "First line"),
					e.acctRoleConf(&id, "macro_access", "readonly"),
				),
			},
			{
				// "" clears a string; false is sent; the whole configuration is
				// sent, without read-only permissions.
				Config: e.config(`
resource "zendesk_custom_role" "test" {
  name        = "%s-renamed"
  description = ""
  configuration = {
    manage_triggers = false
    custom_objects  = {}
  }
}`, name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPtr(addr, "id", &id),
					resource.TestCheckResourceAttr(addr, "name", name+"-renamed"),
					resource.TestCheckResourceAttr(addr, "description", ""),
					resource.TestCheckResourceAttr(addr, "configuration.manage_triggers", "false"),
					resource.TestCheckResourceAttr(addr, "configuration.custom_objects.%", "0"),
					resource.TestCheckResourceAttr(addr, "configuration.macro_access", "readonly"),
					e.fakeEquals("custom_roles", &id, "description", ""),
					e.acctRoleConf(&id, "manage_triggers", false),
					e.acctRoleConf(&id, "custom_objects", map[string]any{}),
					e.acctCheckLastItem("PUT /api/v2/custom_roles/{id}", "custom_role", func(r map[string]any) error {
						conf, _ := r["configuration"].(map[string]any)
						if conf["macro_access"] != "readonly" || conf["ticket_access"] != "all" {
							return fmt.Errorf("update didn't send the whole configuration: %v", conf)
						}
						for _, k := range acctRoleReadOnly {
							if _, ok := conf[k]; ok {
								return fmt.Errorf("update sent read-only %s", k)
							}
						}
						return nil
					}),
				),
			},
			{
				// Only the name changes: no configuration is sent.
				Config: e.config(`
resource "zendesk_custom_role" "test" {
  name = %q
}`, name),
				Check: e.acctCheckLastItem("PUT /api/v2/custom_roles/{id}", "custom_role", func(r map[string]any) error {
					if _, ok := r["configuration"]; ok {
						return fmt.Errorf("update sent a configuration without configured permissions")
					}
					return nil
				}),
			},
		},
		CheckDestroy: e.acctCheckGone("custom_roles", &id),
	})
}

func TestAccCustomRole_drift(t *testing.T) {
	e := newTestEnv(t)
	name := e.name("drift")
	addr := "zendesk_custom_role.test"
	var id string
	cfg := e.config(`
resource "zendesk_custom_role" "test" {
  name = %q
  configuration = {
    ticket_access = "all"
  }
}`, name)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{Config: cfg, Check: captureID(addr, &id)},
			{
				// A configured permission changed in the UI is put back.
				PreConfig: func() {
					e.Fake.Mutate("custom_roles", id, func(o fake.Object) {
						o["configuration"].(map[string]any)["ticket_access"] = "assigned-only"
					})
				},
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: e.acctRoleConf(&id, "ticket_access", "all"),
			},
			{
				// An unconfigured permission changed in the UI is only read.
				PreConfig: func() {
					e.Fake.Mutate("custom_roles", id, func(o fake.Object) {
						o["configuration"].(map[string]any)["manage_slas"] = true
					})
				},
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.TestCheckResourceAttr(addr, "configuration.manage_slas", "true"),
			},
			{
				PreConfig: func() { e.Fake.Remove("custom_roles", id) },
				Config:    cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionCreate)},
				},
				Check: func(s *terraform.State) error {
					newID, err := idOf(s, addr)
					if err == nil && newID == id {
						err = fmt.Errorf("the role kept ID %s after it was deleted", id)
					}
					return err
				},
			},
		},
	})
}

// With Zendesk replacing the configuration on update, unmanaged
// permissions, modelled or not, survive because the whole configuration is
// sent; permissions Zendesk didn't report are planned as unknown.
func TestAccCustomRole_configurationReplaced(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Quirks.Accounts.RoleConfigurationReplaced = true
	name := e.name("replaced")
	conf := fake.Object{"ticket_access": "within-groups", "report_access": "full", "manage_slas": true,
		"light_agent": false, "explore_reports": fake.Object{"ticket_access": "all"}}
	id := e.Fake.Seed("custom_roles", fake.Object{"name": name, "description": "", "role_type": 0, "configuration": conf})
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
import {
  to = zendesk_custom_role.test
  id = %q
}

resource "zendesk_custom_role" "test" {
  name = %q
  configuration = {
    ticket_access = "all"
  }
}`, id, name),
				Check: resource.ComposeAggregateTestCheckFunc(
					e.acctRoleConf(&id, "ticket_access", "all"),
					e.acctRoleConf(&id, "report_access", "full"),
					e.acctRoleConf(&id, "manage_slas", true),
					e.acctRoleConf(&id, "explore_reports", map[string]any{"ticket_access": "all"}),
					// Zendesk filled in a permission it didn't report before.
					resource.TestCheckResourceAttr("zendesk_custom_role.test", "configuration.ticket_merge", "false"),
				),
			},
		},
	})
}

func TestAccCustomRole_planGated(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Quirks.Accounts.NoCustomRoles = true
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_custom_role" "test" {
  name = %q
}`, e.name("gated")),
				ExpectError: regexp.MustCompile(`(?s)Creating custom role.*need the Enterprise plan.*HTTP 403`),
			},
			{
				Config: e.config(`
import {
  to = zendesk_custom_role.test
  id = "Staff"
}

resource "zendesk_custom_role" "test" {
  name = "Staff"
}`),
				ExpectError: regexp.MustCompile(`(?s)Importing zendesk_custom_role failed.*need the Enterprise plan`),
			},
		},
	})
}

func TestAccCustomRole_systemRole(t *testing.T) {
	e := newTestEnv(t)
	lightID := fake.IDString(fake.LightAgentRoleID)
	addr := "zendesk_custom_role.light"
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
import {
  to = zendesk_custom_role.light
  id = "Light agent"
}

resource "zendesk_custom_role" "light" {
  name = "Light agent"
}`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "id", lightID),
					resource.TestCheckResourceAttr(addr, "role_type", "1"),
					resource.TestCheckResourceAttr(addr, "configuration.ticket_comment_access", "none"),
				),
			},
			{
				Config: e.config(`
resource "zendesk_custom_role" "light" {
  name        = "Light agent"
  description = "Changed"
}`),
				ExpectError: regexp.MustCompile(`Zendesk doesn't let system roles change`),
			},
		},
		CheckDestroy: func(*terraform.State) error {
			if _, ok := e.Fake.Object("custom_roles", lightID); !ok {
				return fmt.Errorf("the light agent role was deleted")
			}
			if n := e.Fake.CallCount("DELETE /api/v2/custom_roles/{id}"); n != 0 {
				return fmt.Errorf("%d role deletes sent, want 0", n)
			}
			return nil
		},
	})
}

func TestAccCustomRole_deleteWithMembers(t *testing.T) {
	e := newTestEnv(t)
	name := e.name("members")
	addr := "zendesk_custom_role.test"
	var id, user string
	cfg := e.config(`
resource "zendesk_custom_role" "test" {
  name = %q
}`, name)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{Config: cfg, Check: captureID(addr, &id)},
			{
				PreConfig: func() {
					n, _ := zendesk.ParseID(id)
					user = acctSeedUser(e, "Member", "agent", n, true)
				},
				Config:      cfg,
				Destroy:     true,
				ExpectError: regexp.MustCompile(`(?s)Deleting custom role.*Assign those agents\s+another role first`),
			},
			{
				PreConfig: func() { e.Fake.Remove("users", user) },
				Config:    cfg,
			},
		},
		CheckDestroy: e.acctCheckGone("custom_roles", &id),
	})
}

func TestAccCustomRole_deleteWithMembersAllowed(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Quirks.Accounts.RoleDeleteWithMembers = true
	var id, user string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
resource "zendesk_custom_role" "test" {
  name = %q
}`, e.name("allowed")),
			Check: func(s *terraform.State) error {
				var err error
				id, err = idOf(s, "zendesk_custom_role.test")
				n, _ := zendesk.ParseID(id)
				user = acctSeedUser(e, "Member", "agent", n, true)
				return err
			},
		}},
		CheckDestroy: func(s *terraform.State) error {
			if err := e.acctCheckGone("custom_roles", &id)(s); err != nil {
				return err
			}
			if u, _ := e.Fake.Object("users", user); u["custom_role_id"] != nil {
				return fmt.Errorf("the member kept custom role %v", u["custom_role_id"])
			}
			return nil
		},
	})
}

func TestAccCustomRole_validation(t *testing.T) {
	e := newTestEnv(t)
	for _, tc := range []struct{ conf, want string }{
		{`ticket_access = "everything"`, `value must\s+be one of`},
		{`custom_objects = { shipment = ["update"] }`, `Custom object scopes need read`},
		{`custom_objects = { shipment = ["read", "own"] }`, `value must\s+be one of`},
	} {
		e.test(resource.TestCase{
			Steps: []resource.TestStep{{
				Config: e.config(`
resource "zendesk_custom_role" "test" {
  name = "invalid"
  configuration = {
    %s
  }
}`, tc.conf),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(tc.want),
			}},
		})
	}
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config:      e.config(`resource "zendesk_custom_role" "test" { name = "" }`),
			PlanOnly:    true,
			ExpectError: regexp.MustCompile(`string length must be at least 1`),
		}},
	})
}

func TestAccCustomRole_nameTaken(t *testing.T) {
	e := newTestEnv(t)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config:      e.config(`resource "zendesk_custom_role" "test" { name = "staff" }`),
			ExpectError: regexp.MustCompile(`(?s)Creating custom role "staff" failed.*has already been taken`),
		}},
	})
}

func TestAccCustomRole_importErrors(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Quirks.Accounts.RoleDuplicateNames = true
	a := e.Fake.Seed("custom_roles", fake.Object{"name": "Twin", "role_type": 0, "configuration": fake.Object{}})
	b := e.Fake.Seed("custom_roles", fake.Object{"name": "Twin", "role_type": 0, "configuration": fake.Object{}})
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
import {
  to = zendesk_custom_role.test
  id = "No such role"
}

resource "zendesk_custom_role" "test" {
  name = "No such role"
}`),
				ExpectError: regexp.MustCompile(`no zendesk_custom_role has the ID or name "No such role"`),
			},
			{
				Config: e.config(`
import {
  to = zendesk_custom_role.test
  id = "Twin"
}

resource "zendesk_custom_role" "test" {
  name = "Twin"
}`),
				ExpectError: regexp.MustCompile(fmt.Sprintf(`2 objects of type zendesk_custom_role are named "Twin" \(IDs %s,\s+%s\)`, a, b)),
			},
		},
	})
}

func TestAccCustomRole_ambiguousCreateAdopts(t *testing.T) {
	e := newTestEnv(t)
	name := e.name("ambiguous")
	e.Fake.FailNext("POST /api/v2/custom_roles", 1, fake.Failure{Status: http.StatusBadGateway, Commit: true})
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
resource "zendesk_custom_role" "test" {
  name = %q
  configuration = {
    report_access = "none"
  }
}`, name),
			Check: func(*terraform.State) error {
				n := 0
				for _, r := range e.Fake.Objects("custom_roles") {
					if r["name"] == name {
						n++
					}
				}
				if n != 1 {
					return fmt.Errorf("%d roles named %q, want 1", n, name)
				}
				if n := e.Fake.CallCount("POST /api/v2/custom_roles"); n != 1 {
					return fmt.Errorf("%d creates sent, want 1", n)
				}
				return nil
			},
		}},
	})
}

func TestAcctCustomObjects(t *testing.T) {
	v := acctCustomObjectsValue(map[string]any{"shipment": map[string]any{"scopes": []any{"update", "read"}}, "product": map[string]any{}})
	if v.IsNull() || len(v.Elements()) != 2 {
		t.Fatalf("custom_objects = %v", v)
	}
	if got := fmt.Sprint(acctCustomObjectsBody(v)); got != "map[product:map[scopes:[]] shipment:map[scopes:[read update]]]" {
		t.Errorf("body = %s", got)
	}
	if !acctCustomObjectsValue(nil).IsNull() {
		t.Error("missing custom_objects is not null")
	}
}

func TestAcctScopesNeedRead(t *testing.T) {
	set := func(vals ...attr.Value) attr.Value { return types.SetValueMust(types.StringType, vals) }
	for _, tc := range []struct {
		scopes  attr.Value
		wantErr bool
	}{
		{set(types.StringValue("read"), types.StringValue("update")), false},
		{set(), false},
		{set(types.StringValue("update")), true},
		{set(types.StringUnknown(), types.StringValue("update")), false},
	} {
		m := types.MapValueMust(types.SetType{ElemType: types.StringType}, map[string]attr.Value{"x": tc.scopes})
		var resp validator.MapResponse
		acctScopesNeedRead{}.ValidateMap(context.Background(), validator.MapRequest{Path: path.Root("custom_objects"), ConfigValue: m}, &resp)
		if resp.Diagnostics.HasError() != tc.wantErr {
			t.Errorf("%v: error = %t, want %t", tc.scopes, resp.Diagnostics.HasError(), tc.wantErr)
		}
	}
}

func TestAcctRoleConfigMismatch(t *testing.T) {
	plan := types.ObjectValueMust(acctRoleConfigTypes(), acctRoleConfigNulls(map[string]attr.Value{
		"ticket_access": types.StringValue("all"),
		"export_views":  types.BoolValue(true),
	}))
	role := &zendesk.CustomRole{ID: 1, Configuration: []byte(`{"ticket_access":"all","export_views":false}`)}
	sent := map[string]any{"ticket_access": "all", "export_views": true}
	diffs := acctRoleConfigMismatch(sent, role, plan)
	if len(diffs) != 1 || diffs[0].key != "export_views" || !strings.Contains(diffs[0].msg, "sent true, Zendesk has false") {
		t.Fatalf("diffs = %v", diffs)
	}
	state := types.ObjectValueMust(acctRoleConfigTypes(), acctRoleConfigNulls(map[string]attr.Value{
		"ticket_access": types.StringValue("all"),
		"export_views":  types.BoolValue(false),
	}))
	kept := acctKeepPlanned(state, plan, diffs)
	if got := kept.Attributes()["export_views"]; !got.Equal(types.BoolValue(true)) {
		t.Errorf("export_views kept as %v, want the planned true", got)
	}
}

// acctRoleConfigNulls returns a configuration with set values and every
// other attribute null.
func acctRoleConfigNulls(set map[string]attr.Value) map[string]attr.Value {
	out := map[string]attr.Value{}
	for k, t := range acctRoleConfigTypes() {
		switch t {
		case types.BoolType:
			out[k] = types.BoolNull()
		case types.StringType:
			out[k] = types.StringNull()
		default:
			out[k] = types.MapNull(acctCustomObjectsType.ElemType)
		}
	}
	for k, v := range set {
		out[k] = v
	}
	return out
}
