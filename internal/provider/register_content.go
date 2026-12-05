// Copyright (c) Cruxstack
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/resource"
)

func contentResources() []func() resource.Resource {
	return []func() resource.Resource{
		NewScheduleResource,
		NewDynamicContentItemResource,
		NewTicketFieldOrderResource,
		NewUserFieldOrderResource,
		NewOrganizationFieldOrderResource,
	}
}

func contentDataSources() []func() datasource.DataSource {
	return []func() datasource.DataSource{
		NewScheduleDataSource,
		NewSchedulesDataSource,
	}
}
