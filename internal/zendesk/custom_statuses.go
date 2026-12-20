// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import "net/url"

// CustomStatuses are custom ticket statuses. The list isn't paginated and
// includes inactive statuses.
var CustomStatuses = Collection{
	Kind:     "custom_statuses",
	ListPath: "/api/v2/custom_statuses",
	ListKey:  "custom_statuses",
	ItemKey:  "custom_status",
	ItemPath: func(id string) string { return "/api/v2/custom_statuses/" + url.PathEscape(id) },
}

// CustomStatus is a custom ticket status. The Raw fields hold the dynamic
// content placeholder when one is used, and the plain value otherwise.
type CustomStatus struct {
	ID                    int64  `json:"id"`
	StatusCategory        string `json:"status_category"`
	AgentLabel            string `json:"agent_label"`
	RawAgentLabel         string `json:"raw_agent_label"`
	EndUserLabel          string `json:"end_user_label"`
	RawEndUserLabel       string `json:"raw_end_user_label"`
	Description           string `json:"description"`
	RawDescription        string `json:"raw_description"`
	EndUserDescription    string `json:"end_user_description"`
	RawEndUserDescription string `json:"raw_end_user_description"`
	Active                bool   `json:"active"`
	Default               bool   `json:"default"`
	CreatedAt             string `json:"created_at"`
	UpdatedAt             string `json:"updated_at"`
}
