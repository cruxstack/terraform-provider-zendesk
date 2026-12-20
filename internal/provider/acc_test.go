// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

// Acceptance tests run Terraform or OpenTofu against the fake Zendesk API,
// never a real account. They need TF_ACC=1; TF_ACC_TERRAFORM_PATH picks the
// binary.

// testBackoff keeps retries fast against the fake.
var testBackoff = zendesk.Backoff{Base: time.Millisecond, ServerMax: 10 * time.Millisecond, RateLimitMax: 10 * time.Millisecond}

// testEnv is a fake account and a provider wired to it.
type testEnv struct {
	t       *testing.T
	Fake    *fake.Server
	Client  *zendesk.Client
	Prefix  string
	Factory map[string]func() (tfprotov6.ProviderServer, error)
}

// newTestEnv returns an environment for an acceptance test, which it skips
// unless TF_ACC is set.
func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	if os.Getenv("TF_ACC") == "" {
		t.Skip("acceptance test: set TF_ACC=1 (runs against the fake Zendesk API)")
	}
	return newFakeEnv(t)
}

// newFakeEnv returns an environment for tests that call the client directly.
func newFakeEnv(t *testing.T) *testEnv {
	t.Helper()
	srv := fake.New()
	t.Cleanup(srv.Close)
	opts := []zendesk.Option{
		zendesk.WithBaseURL(srv.URL),
		zendesk.WithBackoff(testBackoff),
		zendesk.WithLimiter(zendesk.NewLimiter(1_000_000)),
	}
	c, err := zendesk.New(zendesk.Config{Subdomain: fake.Subdomain, AccessToken: fake.AdminToken}, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return &testEnv{
		t:      t,
		Fake:   srv,
		Client: c,
		Prefix: "tf-acc-" + strings.ToLower(acctest.RandString(6)),
		Factory: map[string]func() (tfprotov6.ProviderServer, error){
			"zendesk": providerserver.NewProtocol6WithError(New("acc", opts...)()),
		},
	}
}

func (e *testEnv) ctx() context.Context { return context.Background() }

// providerConfig is the provider block for test configurations.
func (e *testEnv) providerConfig() string {
	return fmt.Sprintf("provider \"zendesk\" {\n  subdomain    = %q\n  access_token = %q\n}\n", fake.Subdomain, fake.AdminToken)
}

// config prefixes HCL with the provider block.
func (e *testEnv) config(hcl string, args ...any) string {
	return e.providerConfig() + fmt.Sprintf(hcl, args...)
}

// name returns a unique test name.
func (e *testEnv) name(s string) string { return e.Prefix + "-" + s }

// test runs a resource test case against the fake.
func (e *testEnv) test(c resource.TestCase) {
	e.t.Helper()
	c.ProtoV6ProviderFactories = e.Factory
	resource.Test(e.t, c)
}

// idOf reads a resource's ID from state.
func idOf(s *terraform.State, addr string) (string, error) {
	rs, ok := s.RootModule().Resources[addr]
	if !ok {
		return "", fmt.Errorf("%s is not in state", addr)
	}
	return rs.Primary.ID, nil
}

// captureID stores a resource's ID in *dst.
func captureID(addr string, dst *string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		id, err := idOf(s, addr)
		*dst = id
		return err
	}
}

// checkFake runs fn against the fake's copy of an object.
func (e *testEnv) checkFake(kind string, id *string, fn func(fake.Object) error) resource.TestCheckFunc {
	return func(*terraform.State) error {
		o, ok := e.Fake.Object(kind, *id)
		if !ok {
			return fmt.Errorf("%s %s is not in the fake", kind, *id)
		}
		return fn(o)
	}
}

// fakeEquals checks a top-level value of a faked object.
func (e *testEnv) fakeEquals(kind string, id *string, key string, want any) resource.TestCheckFunc {
	return e.checkFake(kind, id, func(o fake.Object) error {
		if got := fmt.Sprint(o[key]); got != fmt.Sprint(want) {
			return fmt.Errorf("%s %s: %s is %q, want %q", kind, *id, key, got, fmt.Sprint(want))
		}
		return nil
	})
}

// importStep imports addr by its state ID and verifies the imported state.
func importStep(addr string, ignore ...string) resource.TestStep {
	return resource.TestStep{
		ResourceName:            addr,
		ImportState:             true,
		ImportStateVerify:       true,
		ImportStateVerifyIgnore: append([]string{"timeouts"}, ignore...),
	}
}

// importByStep imports addr with a given import ID and verifies the
// imported state.
func importByStep(addr, importID string, ignore ...string) resource.TestStep {
	s := importStep(addr, ignore...)
	s.ImportStateId = importID
	return s
}
