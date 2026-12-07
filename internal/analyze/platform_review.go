package analyze

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/uknowpro/kubewiser/internal/manifest"
	"github.com/uknowpro/kubewiser/internal/scan"
	"k8s.io/apimachinery/pkg/util/validation"
)

type PlatformEnvironment struct {
	Distribution string   `json:"distribution"`
	Version      string   `json:"version"`
	Features     []string `json:"features,omitzero"`
}

type RouteMapping struct {
	Route         string `json:"route"`
	TargetService string `json:"target_service"`
}

type SCCReviewBinding struct {
	Workload string `json:"workload"`
	SCC      string `json:"scc"`
}

type NamespaceMapping struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type PlatformEvidence struct {
	Current     PlatformEnvironment `json:"current"`
	Target      PlatformEnvironment `json:"target"`
	Routes      []RouteMapping      `json:"route_mappings,omitempty"`
	Namespaces  []NamespaceMapping  `json:"namespace_mappings,omitempty"`
	SCCBindings []SCCReviewBinding  `json:"scc_bindings,omitempty"`
}

type PlatformReview struct {
	Current   PlatformEnvironment `json:"current"`
	Target    PlatformEnvironment `json:"target"`
	Matrix    []MatrixRow         `json:"matrix"`
	Unchecked []string            `json:"unchecked"`
}

func ReviewPlatform(ctx context.Context, before, after manifest.Set, ns string, evidence PlatformEvidence) (PlatformReview, error) {
	result := PlatformReview{Current: evidence.Current, Target: evidence.Target, Matrix: []MatrixRow{}, Unchecked: []string{
		"Route review uses supplied Service and endpoint port declarations. Check ingress controller behavior, endpoint readiness and routing in the target environment.",
		"SCC review evaluates the explicitly named candidate's selected fields. Service-account authorization, admission mutations and SCC selection are outside static coverage.",
	}}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	for _, item := range []PlatformEnvironment{evidence.Current, evidence.Target} {
		if !slices.Contains([]string{"kubernetes", "openshift", "aks", "eks", "gke"}, item.Distribution) || item.Version == "" {
			return result, fmt.Errorf("platform review requires a supported distribution and version for each side")
		}
	}
	namespaces, rows, err := platformNamespaces(before, after, evidence.Namespaces)
	if err != nil {
		return result, err
	}
	routes, err := platformRoutes(ctx, before, after, ns, namespaces, evidence.Routes)
	if err != nil {
		return result, err
	}
	result.Matrix = append(result.Matrix, routes...)
	result.Matrix = append(result.Matrix, rows...)
	if evidence.Current.Features != nil || evidence.Target.Features != nil {
		result.Matrix = append(result.Matrix, MatrixRow{
			Topic: "platform-features", Resource: "platform",
			Current: platformFeatureSummary(evidence.Current), Target: platformFeatureSummary(evidence.Target),
			Status: "review_required", Evidence: "supplied platform feature lists", Action: "Verify availability and configuration for features the workload depends on",
		})
	}
	bindings := map[string]string{}
	for _, binding := range evidence.SCCBindings {
		if binding.Workload == "" || binding.SCC == "" || bindings[binding.Workload] != "" {
			return result, fmt.Errorf("invalid or duplicate SCC review binding")
		}
		bindings[binding.Workload] = binding.SCC
	}
	sccs := platformIndex(after, "SecurityContextConstraints", "security.openshift.io/v1", ns)
	workloadCounts := map[string]int{}
	for _, r := range after.Resources {
		if spec, _ := scan.PodSpec(r); spec != nil {
			workloadCounts[r.ID()]++
		}
	}
	for _, r := range after.Resources {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		spec, _ := scan.PodSpec(r)
		if spec == nil {
			continue
		}
		id := r.ID()
		sccName, exists := bindings[id]
		if !exists {
			continue
		}
		if workloadCounts[id] != 1 {
			return result, fmt.Errorf("ambiguous SCC workload identity")
		}
		delete(bindings, id)
		row := MatrixRow{Topic: "openshift-scc", Resource: id, Current: "supplied workload security context", Target: sccName, Status: "review_required",
			Evidence: "selected declared constraints", Action: "Verify service-account access, generated defaults and target admission"}
		if scc := sccs[sccName]; scc == nil {
			row.Status, row.Evidence = "input_missing", "named SCC unavailable or ambiguous"
		} else {
			assessment := reviewSCC(spec, scc)
			if len(assessment.missing) > 0 {
				row.Status = "input_missing"
			}
			if len(assessment.conflicts) > 0 {
				row.Status = "action_required"
			}
			if row.Status != "review_required" {
				row.Evidence = strings.Join(append(assessment.conflicts, assessment.missing...), " · ")
			}
		}
		result.Matrix = append(result.Matrix, row)
	}
	if len(bindings) > 0 {
		return result, fmt.Errorf("SCC binding references an unavailable workload")
	}
	for _, r := range after.Resources {
		if manifest.String(r.Object, "apiVersion") != "v1" || manifest.String(r.Object, "kind") != "Namespace" {
			continue
		}
		m := manifest.Map(r.Object["metadata"])
		if level := manifest.String(manifest.Map(m["labels"]), "pod-security.kubernetes.io/enforce"); level != "" {
			result.Matrix = append(result.Matrix, MatrixRow{Topic: "pod-security-admission", Resource: manifest.String(m, "name"), Target: level, Status: "review_required",
				Evidence: "target namespace enforce label", Action: "Verify target admission against the applicable Pod Security Standard version"})
		}
	}
	return result, nil
}

func platformFeatureSummary(environment PlatformEnvironment) string {
	summary := environment.Distribution + " " + environment.Version
	switch {
	case environment.Features == nil:
		return summary + " · feature inventory unavailable"
	case len(environment.Features) == 0:
		return summary + " · supplied feature list is empty"
	default:
		return summary + " · " + strings.Join(environment.Features, ", ")
	}
}

func platformIndex(set manifest.Set, kind, api, fallback string) map[string]map[string]any {
	items := map[string]map[string]any{}
	for _, r := range set.Resources {
		if manifest.String(r.Object, "kind") != kind || manifest.String(r.Object, "apiVersion") != api {
			continue
		}
		name := manifest.String(manifest.Map(r.Object["metadata"]), "name")
		if name == "" {
			continue
		}
		if kind != "SecurityContextConstraints" {
			name = resourceNamespace(r, fallback) + "/" + name
		}
		if _, exists := items[name]; exists {
			items[name] = nil
		} else {
			items[name] = r.Object
		}
	}
	return items
}

func sortedPlatformIDs(indexes ...map[string]map[string]any) []string {
	unique := map[string]bool{}
	for _, index := range indexes {
		for k := range index {
			unique[k] = true
		}
	}
	keys := make([]string, 0, len(unique))
	for k := range unique {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func validNamespacedRef(s string) bool {
	ns, name, ok := strings.Cut(s, "/")
	return ok && len(validation.IsDNS1123Label(ns)) == 0 && len(validation.IsDNS1123Subdomain(name)) == 0
}
