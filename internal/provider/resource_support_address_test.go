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

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

func TestAccSupportAddress_lifecycle(t *testing.T) {
	e := newTestEnv(t)
	email := e.name("help") + "@example.com"
	brand := acctSeedBrand(e, "Hardware", e.name("hw"), nil)
	defaultBrand := fake.IDString(fake.DefaultBrandID)
	addr := "zendesk_support_address.test"
	var id string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_support_address" "test" {
  email    = %q
  name     = "Hardware Support"
  brand_id = %q
}`, email, brand),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID(addr, &id),
					resource.TestCheckResourceAttr(addr, "email", email),
					resource.TestCheckResourceAttr(addr, "name", "Hardware Support"),
					resource.TestCheckResourceAttr(addr, "brand_id", brand),
					resource.TestCheckResourceAttr(addr, "default", "false"),
					resource.TestCheckResourceAttr(addr, "forwarding_status", "waiting"),
					resource.TestCheckResourceAttr(addr, "spf_status", "unknown"),
					resource.TestCheckResourceAttr(addr, "dns_results", "failed"),
					resource.TestCheckResourceAttr(addr, "domain_verification_status", "unknown"),
					resource.TestCheckResourceAttrSet(addr, "domain_verification_code"),
					e.fakeEquals("recipient_addresses", &id, "name", "Hardware Support"),
					e.acctCheckLastItem("POST /api/v2/recipient_addresses", "recipient_address", func(a map[string]any) error {
						if _, ok := a["default"]; ok {
							return fmt.Errorf("create sent default %v, want it left out", a["default"])
						}
						return nil
					}),
				),
			},
			importStep(addr),
			importByStep(addr, email),
			importByStep(addr, strings.ToUpper(email)),
			{
				// Omitted optional attributes keep Zendesk's value.
				Config: e.config(`
resource "zendesk_support_address" "test" {
  email = %q
}`, email),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: e.fakeEquals("recipient_addresses", &id, "brand_id", brand),
			},
			{
				// "" clears the name; false is sent; the email isn't.
				Config: e.config(`
resource "zendesk_support_address" "test" {
  email    = %q
  name     = ""
  brand_id = %q
  default  = false
}`, email, defaultBrand),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPtr(addr, "id", &id),
					resource.TestCheckResourceAttr(addr, "name", ""),
					resource.TestCheckResourceAttr(addr, "brand_id", defaultBrand),
					e.fakeEquals("recipient_addresses", &id, "name", ""),
					e.fakeEquals("recipient_addresses", &id, "brand_id", defaultBrand),
					e.acctCheckLastItem("PUT /api/v2/recipient_addresses/{id}", "recipient_address", func(a map[string]any) error {
						if a["default"] != false {
							return fmt.Errorf("update sent default %v, want false", a["default"])
						}
						if _, ok := a["email"]; ok {
							return fmt.Errorf("update sent the email")
						}
						return nil
					}),
				),
			},
			{
				// A new email replaces the address.
				Config: e.config(`
resource "zendesk_support_address" "test" {
  email = "%s-2@example.com"
}`, e.name("help")),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionDestroyBeforeCreate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					e.acctCheckGone("recipient_addresses", &id),
					captureID(addr, &id),
					resource.TestCheckResourceAttr(addr, "brand_id", defaultBrand),
				),
			},
		},
		CheckDestroy: e.acctCheckGone("recipient_addresses", &id),
	})
}

func TestAccSupportAddress_drift(t *testing.T) {
	e := newTestEnv(t)
	email := e.name("drift") + "@example.zendesk.com"
	addr := "zendesk_support_address.test"
	var id string
	cfg := e.config(`
resource "zendesk_support_address" "test" {
  email = %q
  name  = "Managed"
}`, email)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: cfg,
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID(addr, &id),
					// A Zendesk address needs no forwarding.
					resource.TestCheckResourceAttr(addr, "forwarding_status", "unknown"),
					resource.TestCheckResourceAttr(addr, "spf_status", "verified"),
					resource.TestCheckNoResourceAttr(addr, "domain_verification_code"),
				),
			},
			{
				PreConfig: func() {
					e.Fake.Mutate("recipient_addresses", id, func(o fake.Object) { o["name"] = "Renamed in the UI" })
				},
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: e.fakeEquals("recipient_addresses", &id, "name", "Managed"),
			},
			{
				// Verification statuses are read without a diff.
				PreConfig: func() {
					e.Fake.Mutate("recipient_addresses", id, func(o fake.Object) { o["forwarding_status"] = "verified" })
				},
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.TestCheckResourceAttr(addr, "forwarding_status", "verified"),
			},
			{
				PreConfig: func() { e.Fake.Remove("recipient_addresses", id) },
				Config:    cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionCreate)},
				},
				Check: func(s *terraform.State) error {
					newID, err := idOf(s, addr)
					if err == nil && newID == id {
						err = fmt.Errorf("the address kept ID %s after it was deleted", id)
					}
					return err
				},
			},
		},
	})
}

func TestAccSupportAddress_default(t *testing.T) {
	e := newTestEnv(t)
	email := e.name("main") + "@example.com"
	seeded := fake.IDString(fake.DefaultSupportAddressID)
	addr := "zendesk_support_address.test"
	var id string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_support_address" "test" {
  email   = %q
  default = true
}`, email),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID(addr, &id),
					resource.TestCheckResourceAttr(addr, "default", "true"),
					e.fakeEquals("recipient_addresses", &id, "default", true),
					e.fakeEquals("recipient_addresses", &seeded, "default", false),
				),
			},
			{
				Config: e.config(`
resource "zendesk_support_address" "test" {
  email   = %q
  default = false
}`, email),
				ExpectError: regexp.MustCompile(`The account needs a default support address`),
			},
			{
				// The seeded address takes the default back out of band.
				PreConfig: func() {
					e.Fake.Mutate("recipient_addresses", seeded, func(o fake.Object) { o["default"] = true })
					e.Fake.Mutate("recipient_addresses", id, func(o fake.Object) { o["default"] = false })
				},
				Config: e.config(`
resource "zendesk_support_address" "test" {
  email = %q
}`, email),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.TestCheckResourceAttr(addr, "default", "false"),
			},
		},
		CheckDestroy: e.acctCheckGone("recipient_addresses", &id),
	})
}

func TestAccSupportAddress_defaultOnlyLeavesState(t *testing.T) {
	e := newTestEnv(t)
	seeded := fake.IDString(fake.DefaultSupportAddressID)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
import {
  to = zendesk_support_address.main
  id = "support@example.zendesk.com"
}

resource "zendesk_support_address" "main" {
  email = "support@example.zendesk.com"
}`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("zendesk_support_address.main", "id", seeded),
				resource.TestCheckResourceAttr("zendesk_support_address.main", "default", "true"),
				resource.TestCheckResourceAttr("zendesk_support_address.main", "brand_id", fake.IDString(fake.DefaultBrandID)),
			),
		}},
		CheckDestroy: func(*terraform.State) error {
			if _, ok := e.Fake.Object("recipient_addresses", seeded); !ok {
				return fmt.Errorf("the default address was deleted")
			}
			if n := e.Fake.CallCount("DELETE /api/v2/recipient_addresses/{id}"); n != 0 {
				return fmt.Errorf("%d address deletes sent, want 0", n)
			}
			return nil
		},
	})
}

// Delete checks Zendesk, not the state, for whether the address is still
// the default: another address may have taken it earlier in the apply.
func TestAcctSupportAddressDeleteRechecksDefault(t *testing.T) {
	ctx := context.Background()
	e := newFakeEnv(t)
	r := &acctSupportAddressResource{client: e.Client}
	var sch fwresource.SchemaResponse
	r.Schema(ctx, fwresource.SchemaRequest{}, &sch)
	seeded := fake.IDString(fake.DefaultSupportAddressID)
	del := func() diag.Diagnostics {
		state := tfsdk.State{Schema: sch.Schema, Raw: tftypes.NewValue(sch.Schema.Type().TerraformType(ctx), nil)}
		state.SetAttribute(ctx, path.Root("id"), seeded)
		state.SetAttribute(ctx, path.Root("email"), "support@example.zendesk.com")
		state.SetAttribute(ctx, path.Root("default"), true)
		var resp fwresource.DeleteResponse
		r.Delete(ctx, fwresource.DeleteRequest{State: state}, &resp)
		return resp.Diagnostics
	}
	if d := del(); d.HasError() || d.WarningsCount() != 1 {
		t.Fatalf("deleting the default: %v, want one warning", d)
	}
	if _, ok := e.Fake.Object("recipient_addresses", seeded); !ok {
		t.Fatal("the default address was deleted")
	}
	other := e.Fake.Seed("recipient_addresses", fake.Object{"email": "next@example.com", "name": "", "default": true})
	e.Fake.Mutate("recipient_addresses", seeded, func(o fake.Object) { o["default"] = false })
	if d := del(); d.HasError() || d.WarningsCount() != 0 {
		t.Fatalf("deleting the former default: %v", d)
	}
	if _, ok := e.Fake.Object("recipient_addresses", seeded); ok {
		t.Fatalf("the former default wasn't deleted after %s took the default", other)
	}
	if d := del(); d.HasError() || d.WarningsCount() != 0 {
		t.Fatalf("deleting an address that is gone: %v", d)
	}
}

// An address updated after another takes the default doesn't take it back.
func TestAccSupportAddress_updateKeepsNewDefault(t *testing.T) {
	e := newTestEnv(t)
	seeded := fake.IDString(fake.DefaultSupportAddressID)
	email := e.name("next") + "@example.com"
	var id string
	cfg := func(name string, def bool) string {
		return e.config(`
import {
  to = zendesk_support_address.main
  id = "support@example.zendesk.com"
}

resource "zendesk_support_address" "main" {
  email      = "support@example.zendesk.com"
  name       = %q
  depends_on = [zendesk_support_address.next]
}

resource "zendesk_support_address" "next" {
  email   = %q
  default = %t
}`, name, email, def)
	}
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{Config: cfg("Example", false), Check: captureID("zendesk_support_address.next", &id)},
			{
				Config: cfg("Renamed", true),
				Check: resource.ComposeAggregateTestCheckFunc(
					e.fakeEquals("recipient_addresses", &id, "default", true),
					e.fakeEquals("recipient_addresses", &seeded, "default", false),
					e.fakeEquals("recipient_addresses", &seeded, "name", "Renamed"),
				),
			},
		},
	})
}

// Zendesk lowercases the email; the configured spelling is kept, and a
// change in case only updates the state.
func TestAccSupportAddress_emailCase(t *testing.T) {
	e := newTestEnv(t)
	local := e.name("Case")
	addr := "zendesk_support_address.test"
	var id string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_support_address" "test" {
  email = "%s@Example.com"
}`, local),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID(addr, &id),
					resource.TestCheckResourceAttr(addr, "email", local+"@Example.com"),
					e.fakeEquals("recipient_addresses", &id, "email", strings.ToLower(local)+"@example.com"),
				),
			},
			{
				Config: e.config(`
resource "zendesk_support_address" "test" {
  email = "%s@EXAMPLE.COM"
}`, local),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPtr(addr, "id", &id),
					resource.TestCheckResourceAttr(addr, "email", local+"@EXAMPLE.COM"),
				),
			},
		},
	})
}

func TestAccSupportAddress_emailCaseKept(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Quirks.Accounts.AddressEmailCaseKept = true
	email := e.name("Kept") + "@Example.com"
	var id string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_support_address" "test" {
  email = %q
}`, email),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_support_address.test", &id),
					e.fakeEquals("recipient_addresses", &id, "email", email),
				),
			},
			importStep("zendesk_support_address.test"),
		},
	})
}

func TestAccSupportAddress_noBrandDefault(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Quirks.Accounts.AddressNoBrandDefault = true
	addr := "zendesk_support_address.test"
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_support_address" "test" {
  email = "%s@example.com"
}`, e.name("nobrand")),
				Check: resource.TestCheckNoResourceAttr(addr, "brand_id"),
			},
			importStep(addr),
		},
	})
}

func TestAccSupportAddress_validation(t *testing.T) {
	e := newTestEnv(t)
	for _, tc := range []struct{ hcl, want string }{
		{`email = "not-an-email"`, `must be an email address`},
		{`
  email    = "ok@example.com"
  brand_id = "hardware"`, `must be a numeric brand ID`},
	} {
		e.test(resource.TestCase{
			Steps: []resource.TestStep{{
				Config:      e.config("resource \"zendesk_support_address\" \"test\" {\n  %s\n}", tc.hcl),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(tc.want),
			}},
		})
	}
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config:      e.config(`resource "zendesk_support_address" "test" { email = "SUPPORT@example.zendesk.com" }`),
				ExpectError: regexp.MustCompile(`(?s)Creating support address.*has already been taken`),
			},
			{
				Config:      e.config(`resource "zendesk_support_address" "test" { email = "help@other.zendesk.com" }`),
				ExpectError: regexp.MustCompile(`(?s)Creating support address.*Email: is invalid`),
			},
			{
				Config: e.config(`
resource "zendesk_support_address" "test" {
  email    = "ok@example.com"
  brand_id = "999"
}`),
				ExpectError: regexp.MustCompile(`(?s)Creating support address.*Brand: is invalid`),
			},
		},
	})
}

func TestAccSupportAddress_importErrors(t *testing.T) {
	e := newTestEnv(t)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
import {
  to = zendesk_support_address.test
  id = "nobody@example.com"
}

resource "zendesk_support_address" "test" {
  email = "nobody@example.com"
}`),
			ExpectError: regexp.MustCompile(`no zendesk_support_address has the ID or name "nobody@example.com"`),
		}},
	})
}

func TestAccSupportAddress_ambiguousCreateAdopts(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.MaxPageSize = 1
	email := e.name("ambiguous") + "@example.com"
	e.Fake.FailNext("POST /api/v2/recipient_addresses", 1, fake.Failure{Status: http.StatusBadGateway, Commit: true})
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
resource "zendesk_support_address" "test" {
  email = %q
  name  = "Once"
}`, email),
			Check: func(*terraform.State) error {
				n := 0
				for _, a := range e.Fake.Objects("recipient_addresses") {
					if a["email"] == email {
						n++
					}
				}
				if n != 1 {
					return fmt.Errorf("%d addresses with %q, want 1", n, email)
				}
				if n := e.Fake.CallCount("POST /api/v2/recipient_addresses"); n != 1 {
					return fmt.Errorf("%d creates sent, want 1", n)
				}
				return nil
			},
		}},
	})
}

func TestAcctSupportAddressFromAPI(t *testing.T) {
	m := acctSupportAddressModel{}
	m.fromAPI(&zendesk.SupportAddress{ID: 7, Email: "a@example.com", DNSResults: []byte(`{"cname":"verified"}`)})
	if m.Email.ValueString() != "a@example.com" || m.DNSResults.ValueString() != `{"cname":"verified"}` {
		t.Errorf("model = %+v", m)
	}
	if !m.BrandID.IsNull() || !m.ForwardingStatus.IsNull() {
		t.Errorf("missing values not null: %+v", m)
	}
	m.fromAPI(&zendesk.SupportAddress{ID: 7, Email: "A@EXAMPLE.COM"})
	if m.Email.ValueString() != "a@example.com" {
		t.Errorf("email changed case: %v", m.Email)
	}
	if !m.DNSResults.IsNull() {
		t.Errorf("missing dns_results = %v, want null", m.DNSResults)
	}
}
