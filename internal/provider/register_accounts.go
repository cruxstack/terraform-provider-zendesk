// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/resource"
)

func accountResources() []func() resource.Resource {
	return []func() resource.Resource{
		NewAccountSettingsResource,
		NewBrandResource,
		NewCustomRoleResource,
		NewCustomStatusResource,
		NewSupportAddressResource,
	}
}

func accountDataSources() []func() datasource.DataSource {
	return []func() datasource.DataSource{
		NewAccountDataSource,
		NewBrandDataSource,
		NewBrandsDataSource,
		NewCustomRolesDataSource,
		NewLocalesDataSource,
		NewSecuritySettingsDataSource,
		NewSSODataSource,
		NewUsersDataSource,
	}
}
