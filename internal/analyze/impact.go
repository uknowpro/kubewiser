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
}

type ImpactReview struct {
	Matrix    []MatrixRow `json:"matrix"`
	Unchecked []string    `json:"unchecked"`
}

func ReviewImpact(ctx context.Context, before, after manifest.Set, ns string, report network.Comparison, evidence ImpactEvidence) (ImpactReview, error) {
	result := ImpactReview{Matrix: []MatrixRow{}, Unchecked: []string{
		"Impact rows identify supplied declaration changes and related dependencies. Verify actual traffic and side effects in the target environment.",
		"Terraform review uses a saved plan and an explicit Service mapping. It displays action names only.",
	}}
	paths := map[string]map[string]bool{}
	incomplete := map[string]bool{}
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
			appendImpact(&result, key, detail, paths[key])
		}
	}
	if evidence.TerraformPlan != "" {
		services := platformIndex(after, "Service", "v1", ns)
		if err := appendTerraformImpact(&result, evidence, services, paths); err != nil {
			return result, err
		}
	} else if len(evidence.Services) > 0 {
		return result, fmt.Errorf("Terraform Service mappings require a saved plan")
	}
	return result, nil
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

func appendTerraformImpact(result *ImpactReview, evidence ImpactEvidence, services map[string]map[string]any, paths map[string]map[string]bool) error {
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
	for _, m := range evidence.Services {
		if m.Address == "" || mappings[m.Address] != "" || services[m.Service] == nil {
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
		changed := false
		for _, action := range item.Change.Actions {
			if !slices.Contains([]string{"no-op", "create", "update", "delete"}, action) {
				return fmt.Errorf("unsupported mapped Terraform action")
			}
			changed = changed || action != "no-op"
		}
		if changed {
			appendImpact(result, "terraform/"+service, "mapped Terraform actions: "+strings.Join(item.Change.Actions, ", "), paths["service/"+service])
		}
		delete(mappings, item.Address)
	}
	if len(mappings) != 0 {
		return fmt.Errorf("Terraform mapping not found in supplied resource changes")
	}
	return nil
}
