package analyze

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/uknowpro/kubewiser/internal/manifest"
	"github.com/uknowpro/kubewiser/internal/network"
	"github.com/uknowpro/kubewiser/internal/scan"
)

type TerraformServiceMapping struct {
	Address string `json:"address"`
	Service string `json:"service"`
}

type ImpactEvidence struct {
	TerraformPlan string                    `json:"terraform_plan,omitempty"`
	Services      []TerraformServiceMapping `json:"services,omitempty"`
	NodePools     []string                  `json:"changed_node_pools,omitempty"`
}

type ImpactReview struct {
	Matrix           []MatrixRow                `json:"matrix"`
	NodePools        []NodePoolImpact           `json:"node_pools,omitempty"`
	ServiceSelectors []ServiceSelectorImpact    `json:"service_selectors,omitempty"`
	TerraformPaths   map[string][]TerraformPath `json:"terraform_paths_by_service,omitempty"`
	Unchecked        []string                   `json:"unchecked"`
}

type TerraformPath struct {
	Current *TerraformPathEvidence `json:"current,omitempty"`
	Target  *TerraformPathEvidence `json:"target,omitempty"`
}

type TerraformPathEvidence struct {
	Workload    string `json:"workload"`
	Port        int    `json:"port,omitempty"`
	Protocol    string `json:"protocol,omitempty"`
	Policy      string `json:"policy_intent"`
	Observation string `json:"observation"`
}

type ServiceSelectorImpact struct {
	Service          string                        `json:"service"`
	Clients          []string                      `json:"client_workloads"`
	Before           network.ServiceSelectorResult `json:"before"`
	After            network.ServiceSelectorResult `json:"after"`
	Added            []string                      `json:"added_matches,omitempty"`
	Removed          []string                      `json:"removed_matches,omitempty"`
	ComparisonStatus string                        `json:"comparison_status"`
}

func ReviewImpact(ctx context.Context, before, after manifest.Set, ns string, report network.Comparison, evidence ImpactEvidence, pools NodePoolImpactContext) (ImpactReview, error) {
	result := ImpactReview{Matrix: []MatrixRow{}, Unchecked: []string{
		"Impact rows identify supplied declaration changes and related dependencies. Verify actual traffic and side effects in the target environment.",
		"Terraform review uses a saved plan and an explicit Service mapping. It displays action names only.",
	}}
	paths := map[string]map[string]bool{}
	incomplete := map[string]bool{}
	serviceRows := map[string]int{}
	var changedServices []string
	for _, row := range report.Rows {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		for _, side := range []*network.EvaluatedDependency{row.Before, row.After} {
			if side == nil {
				continue
			}
			e := side.Destination
			if e.Kind == network.ServiceEndpoint {
				id := "service/" + e.Namespace + "/" + e.Name
				trackImpact(paths, id, side.Workload.ID())
				incomplete[id] = incomplete[id] || side.Policy.Result == network.PolicyUnknown
			}
			for _, backend := range side.Policy.Backends {
				for _, p := range backend.Policies {
					trackImpact(paths, "policy/"+p, side.Workload.ID())
				}
			}
		}
	}
	for _, set := range []manifest.Set{before, after} {
		for _, r := range set.Resources {
			if err := ctx.Err(); err != nil {
				return result, err
			}
			spec, _ := scan.PodSpec(r)
			if spec != nil {
				for _, config := range configReferences(spec) {
					trackImpact(paths, "config/"+resourceNamespace(r, ns)+"/"+config, r.ID())
				}
			}
		}
	}
	for _, resource := range []struct {
		kind, api, prefix string
		fields            []string
	}{
		{"Service", "v1", "service", []string{"spec", "selector"}},
		{"NetworkPolicy", "networking.k8s.io/v1", "policy", []string{"spec"}},
		{"ConfigMap", "v1", "config", nil},
	} {
		a, b := platformIndex(before, resource.kind, resource.api, ns), platformIndex(after, resource.kind, resource.api, ns)
		for _, id := range sortedPlatformIDs(a, b) {
			old, next := a[id], b[id]
			if old == nil && next == nil {
				continue
			}
			var changed bool
			if resource.fields == nil {
				changed = !reflect.DeepEqual(old["data"], next["data"]) || !reflect.DeepEqual(old["binaryData"], next["binaryData"])
			} else {
				changed = !reflect.DeepEqual(manifest.At(old, resource.fields...), manifest.At(next, resource.fields...))
			}
			if !changed && (old == nil) == (next == nil) {
				continue
			}
			key := resource.prefix + "/" + id
			detail := "changed declaration"
			if old == nil || next == nil {
				detail = "resource added, removed or ambiguous"
			}
			if incomplete[key] {
				detail += " · dependency policy evidence incomplete"
			}
			if resource.kind == "Service" {
				serviceRows[id] = len(result.Matrix)
				changedServices = append(changedServices, id)
			}
			appendImpact(&result, key, detail, paths[key])
		}
	}
	if len(changedServices) > 0 {
		if err := addServiceSelectorImpact(ctx, &result, before, after, ns, changedServices, serviceRows, paths); err != nil {
			return result, err
		}
	}
	if evidence.TerraformPlan != "" {
		currentServices := platformIndex(before, "Service", "v1", ns)
		targetServices := platformIndex(after, "Service", "v1", ns)
		if err := appendTerraformImpact(ctx, &result, evidence, currentServices, targetServices, paths, report.Rows); err != nil {
			return result, err
		}
	} else if len(evidence.Services) > 0 {
		return result, fmt.Errorf("Terraform Service mappings require a saved plan")
	}
	err := addNodePoolImpact(ctx, &result, before, after, ns, evidence.NodePools, pools)
	return result, err
}

func addServiceSelectorImpact(ctx context.Context, result *ImpactReview, before, after manifest.Set, ns string, services []string, rows map[string]int, paths map[string]map[string]bool) error {
	current, err := network.ReviewServiceSelectors(ctx, before, ns, services)
	if err != nil {
		return err
	}
	target, err := network.ReviewServiceSelectors(ctx, after, ns, services)
	if err != nil {
		return err
	}
	for _, service := range services {
		impact := ServiceSelectorImpact{Service: service, Before: current[service], After: target[service],
			Clients: []string{}, ComparisonStatus: "supplied_matches_compared"}
		for workload := range paths["service/"+service] {
			impact.Clients = append(impact.Clients, workload)
		}
		slices.Sort(impact.Clients)
		comparable := func(side network.ServiceSelectorResult) bool {
			return side.Issue == "" || side.Issue == "service_backends_unavailable"
		}
		row := &result.Matrix[rows[service]]
		if comparable(impact.Before) && comparable(impact.After) {
			impact.Added = selectorDifferences(impact.After, impact.Before)
			impact.Removed = selectorDifferences(impact.Before, impact.After)
			row.Evidence += fmt.Sprintf(" · supplied backend matches %d → %d (%d added, %d removed)", len(impact.Before.Candidates), len(impact.After.Candidates), len(impact.Added), len(impact.Removed))
		} else {
			impact.ComparisonStatus = "selector_evidence_incomplete"
			row.Evidence += " · backend selector comparison incomplete"
		}
		result.ServiceSelectors = append(result.ServiceSelectors, impact)
	}
	return nil
}

func selectorDifferences(side, other network.ServiceSelectorResult) []string {
	known := make(map[string]bool, len(other.Candidates))
	for _, entry := range other.Candidates {
		known[entry.Reference] = true
	}
	var differences []string
	for _, entry := range side.Candidates {
		if !known[entry.Reference] {
			differences = append(differences, entry.Reference)
		}
	}
	return differences
}

func trackImpact(paths map[string]map[string]bool, key, id string) {
	if paths[key] == nil {
		paths[key] = map[string]bool{}
	}
	paths[key][id] = true
}

func configReferences(spec map[string]any) []string {
	found := map[string]bool{}
	for _, field := range []string{"containers", "initContainers"} {
		for _, raw := range manifest.Slice(spec[field]) {
			container := manifest.Map(raw)
			for _, item := range manifest.Slice(container["env"]) {
				if name := manifest.String(manifest.Map(manifest.At(manifest.Map(item), "valueFrom", "configMapKeyRef")), "name"); name != "" {
					found[name] = true
				}
			}
			for _, item := range manifest.Slice(container["envFrom"]) {
				if name := manifest.String(manifest.Map(manifest.At(manifest.Map(item), "configMapRef")), "name"); name != "" {
					found[name] = true
				}
			}
		}
	}
	for _, raw := range manifest.Slice(spec["volumes"]) {
		if name := manifest.String(manifest.Map(manifest.At(manifest.Map(raw), "configMap")), "name"); name != "" {
			found[name] = true
		}
	}
	names := make([]string, 0, len(found))
	for name := range found {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func appendImpact(report *ImpactReview, id, detail string, affected map[string]bool) {
	names := make([]string, 0, len(affected))
	for workload := range affected {
		names = append(names, workload)
	}
	slices.Sort(names)
	n := len(names)
	if n > 20 {
		names = names[:20]
	}
	report.Matrix = append(report.Matrix, MatrixRow{Topic: "change-impact", Resource: id, Target: fmt.Sprintf("%d supplied workload links", n),
		Status: "review_required", Evidence: detail + " · " + strings.Join(names, " · "), Action: "Recheck identified dependencies and target behavior"})
}

func appendTerraformImpact(ctx context.Context, result *ImpactReview, evidence ImpactEvidence, currentServices, targetServices map[string]map[string]any, paths map[string]map[string]bool, comparison []network.ComparedPath) error {
	b, err := manifest.ReadBounded(evidence.TerraformPlan, manifest.MaxFile)
	if err != nil {
		return err
	}
	var plan struct {
		Format  string `json:"format_version"`
		Changes []struct {
			Address string `json:"address"`
			Type    string `json:"type"`
			Mode    string `json:"mode"`
			Change  struct {
				Actions []string `json:"actions"`
			} `json:"change"`
		} `json:"resource_changes"`
	}
	if json.Unmarshal(b, &plan) != nil || !strings.HasPrefix(plan.Format, "1.") || len(plan.Changes) > manifest.MaxResources {
		return fmt.Errorf("unsupported Terraform plan JSON")
	}
	mappings := map[string]string{}
	affected := map[string][]TerraformPath{}
	for _, m := range evidence.Services {
		if m.Address == "" || mappings[m.Address] != "" || !validNamespacedRef(m.Service) {
			return fmt.Errorf("invalid, duplicate or unmatched Terraform Service mapping")
		}
		mappings[m.Address] = m.Service
	}
	for _, item := range plan.Changes {
		service := mappings[item.Address]
		if service == "" {
			continue
		}
		if item.Type != "kubernetes_service_v1" || item.Mode != "managed" || len(item.Change.Actions) == 0 {
			return fmt.Errorf("mapped Terraform change must be a managed kubernetes_service_v1")
		}
		matched, exists := targetServices[service]
		if !exists && slices.Equal(item.Change.Actions, []string{"delete"}) {
			matched = currentServices[service]
		}
		if matched == nil {
			return fmt.Errorf("invalid, duplicate or unmatched Terraform Service mapping")
		}
		changed := false
		for _, action := range item.Change.Actions {
			if !slices.Contains([]string{"no-op", "create", "update", "delete"}, action) {
				return fmt.Errorf("unsupported mapped Terraform action")
			}
			changed = changed || action != "no-op"
		}
		if changed {
			appendImpact(result, "terraform/"+service, "mapped Terraform actions: "+strings.Join(item.Change.Actions, ", "), paths["service/"+service])
			affected[service] = []TerraformPath{}
		}
		delete(mappings, item.Address)
	}
	if len(mappings) != 0 {
		return fmt.Errorf("Terraform mapping not found in supplied resource changes")
	}
	for _, row := range comparison {
		if err := ctx.Err(); err != nil {
			return err
		}
		beforeService, before := terraformPath(affected, row.Before, row.BeforeObservation)
		afterService, after := terraformPath(affected, row.After, row.AfterObservation)
		if beforeService == afterService && before != nil {
			affected[beforeService] = append(affected[beforeService], TerraformPath{Current: before, Target: after})
			continue
		}
		if before != nil {
			affected[beforeService] = append(affected[beforeService], TerraformPath{Current: before})
		}
		if after != nil {
			affected[afterService] = append(affected[afterService], TerraformPath{Target: after})
		}
	}
	result.TerraformPaths = affected
	return nil
}

func terraformPath(affected map[string][]TerraformPath, side *network.EvaluatedDependency, observation string) (string, *TerraformPathEvidence) {
	if side == nil || side.Destination.Kind != network.ServiceEndpoint {
		return "", nil
	}
	d := side.Destination
	service := d.Namespace + "/" + d.Name
	if _, ok := affected[service]; !ok {
		return "", nil
	}
	return service, &TerraformPathEvidence{Workload: side.Workload.ID(), Port: d.Port, Protocol: d.Protocol, Policy: side.Policy.Result, Observation: observation}
}
