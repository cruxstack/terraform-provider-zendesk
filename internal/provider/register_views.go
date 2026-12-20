// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/resource"
)

func viewResources() []func() resource.Resource {
	return []func() resource.Resource{
		NewViewResource,
		NewViewOrderResource,
		NewSLAPolicyResource,
		NewSLAPolicyOrderResource,
	}
}

func viewDataSources() []func() datasource.DataSource {
	return []func() datasource.DataSource{
		NewViewDataSource,
		NewViewsDataSource,
	}
}
