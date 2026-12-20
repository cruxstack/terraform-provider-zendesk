// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/resource"
)

func fieldResources() []func() resource.Resource {
	return []func() resource.Resource{
		NewTicketFieldResource,
		NewUserFieldResource,
		NewOrganizationFieldResource,
		NewTicketFormResource,
		NewTicketFormOrderResource,
	}
}

func fieldDataSources() []func() datasource.DataSource {
	return []func() datasource.DataSource{
		NewTicketFieldDataSource,
		NewTicketFieldsDataSource,
	}
}
