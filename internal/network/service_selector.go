package network

import (
	"cmp"
	"context"
	"slices"

	"github.com/uknowpro/kubewiser/internal/manifest"
)

type ServiceSelectorCandidate struct {
	Reference    string `json:"reference"`
	Workload     string `json:"workload,omitempty"`
	UsesTemplate bool   `json:"uses_template,omitempty"`
}

type ServiceSelectorResult struct {
	Candidates []ServiceSelectorCandidate `json:"candidates"`
	Issue      string                     `json:"issue,omitempty"`
}

// ReviewServiceSelectors matches supplied Pod labels and Pod template labels.
// It does not infer live endpoints or reachability.
func ReviewServiceSelectors(ctx context.Context, set manifest.Set, namespace string, services []string) (map[string]ServiceSelectorResult, error) {
	result := make(map[string]ServiceSelectorResult, len(services))
	if len(services) == 0 {
		return result, nil
	}
	inventory := buildEvaluationInventory(set, namespace)
	budget := evaluationBudget{limit: maxEnvironmentEntries}
	for _, service := range services {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		targets, _, issue := inventory.serviceTargets(service, &budget)
		selection := ServiceSelectorResult{Candidates: []ServiceSelectorCandidate{}, Issue: issue}
		if (selection.Issue == "" || selection.Issue == "service_backends_unavailable") && (inventory.invalid || len(set.Issues) > 0) {
			selection.Issue = "selector_inventory_incomplete"
		}
		for _, target := range targets {
			candidate := ServiceSelectorCandidate{Reference: target.ref, UsesTemplate: target.template}
			if target.template {
				candidate.Workload = target.ref
			} else if workload, ok := inventory.pods.workloads[target.ref]; ok {
				candidate.Workload = workload.ID()
			}
			selection.Candidates = append(selection.Candidates, candidate)
		}
		slices.SortFunc(selection.Candidates, func(a, b ServiceSelectorCandidate) int { return cmp.Compare(a.Reference, b.Reference) })
		result[service] = selection
	}
	return result, nil
}
