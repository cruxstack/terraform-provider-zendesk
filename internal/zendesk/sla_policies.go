// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"context"
	"net/http"
	"net/url"
)

// SLAPolicies are service level agreement policies. They list with offset
// pagination. Writes to policies and to their order share this Kind.
var SLAPolicies = Collection{
	Kind:     "sla_policies",
	ListPath: "/api/v2/slas/policies",
	ListKey:  "sla_policies",
	ItemKey:  "sla_policy",
	ItemPath: func(id string) string { return "/api/v2/slas/policies/" + url.PathEscape(id) },
}

// SLAPolicy is an SLA policy.
type SLAPolicy struct {
	ID            int64             `json:"id"`
	Title         string            `json:"title"`
	Description   string            `json:"description"`
	Position      int64             `json:"position"`
	Filter        RuleConditions    `json:"filter"`
	PolicyMetrics []SLAPolicyMetric `json:"policy_metrics"`
	CreatedAt     string            `json:"created_at"`
	UpdatedAt     string            `json:"updated_at"`
}

// SLAPolicyMetric is the target for one metric and priority.
type SLAPolicyMetric struct {
	Priority string `json:"priority"`
	Metric   string `json:"metric"`
	// Target is in minutes.
	Target          int64 `json:"target"`
	TargetInSeconds int64 `json:"target_in_seconds"`
	BusinessHours   bool  `json:"business_hours"`
}

// ReorderSLAPolicies sets the order policies are matched in.
func ReorderSLAPolicies(ctx context.Context, c *Client, ids []int64) error {
	return c.Write(ctx, SLAPolicies.Kind, http.MethodPut, SLAPolicies.ListPath+"/reorder",
		map[string]any{"sla_policy_ids": ids}, nil)
}
