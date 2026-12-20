// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/resource"
)

func ruleResources() []func() resource.Resource {
	return []func() resource.Resource{
		NewWebhookResource,
		NewTriggerCategoryResource,
		NewTriggerResource,
		NewTriggerOrderResource,
		NewAutomationResource,
		NewMacroResource,
	}
}

func ruleDataSources() []func() datasource.DataSource {
	return []func() datasource.DataSource{
		NewMacroDataSource,
		NewMacrosDataSource,
	}
}
