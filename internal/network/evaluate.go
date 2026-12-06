package network

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"

	"github.com/uknowpro/kubewiser/internal/manifest"
	"github.com/uknowpro/kubewiser/internal/scan"
	"github.com/uknowpro/kubewiser/internal/tristate"
	core "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
)

const (
	PolicyAllowed = "allowed_by_policy"
	PolicyDenied  = "denied_by_policy"
	PolicyUnknown = "unknown"
	PolicyMixed   = "mixed"
)

type BackendPolicy struct {
	Source       string   `json:"source"`
	Backend      string   `json:"backend"`
	Port         int      `json:"target_port,omitempty"`
	Ingress      string   `json:"ingress"`
	Egress       string   `json:"egress"`
	Result       string   `json:"policy_intent"`
	Policies     []string `json:"policy_refs,omitempty"`
	UsesTemplate bool     `json:"uses_template,omitempty"`
}

type PolicyAssessment struct {
	Result   string          `json:"policy_intent"`
	Backends []BackendPolicy `json:"backends"`
	Issues   []string        `json:"issues,omitempty"`
}

type EvaluatedDependency struct {
	Dependency
	Policy PolicyAssessment `json:"policy"`
}

type EvaluatedEnvironment struct {
	Scope           InputScope            `json:"scope"`
	Version         string                `json:"schema_version"`
	Dependencies    []EvaluatedDependency `json:"dependencies"`
	UnassignedFlows int                   `json:"unassigned_flow_groups,omitempty"`
	Unchecked       []string              `json:"unchecked"`
}

type evaluationPod struct {
	pod      core.Pod
	ref      string
	template bool
}

type evaluationInventory struct {
	pods              podInventory
	sources           map[Workload][]evaluationPod
	declarations      []evaluationPod
	namespaces        map[string]map[string]string
	policies          map[string][]netv1.NetworkPolicy
	unsupportedPolicy bool
	invalid           bool
}

func buildEvaluationInventory(set manifest.Set, defaultNS string) evaluationInventory {
	inventory := evaluationInventory{
		pods: buildPodInventory(set, defaultNS), sources: map[Workload][]evaluationPod{},
		namespaces: map[string]map[string]string{}, policies: map[string][]netv1.NetworkPolicy{},
	}
	for podRef, ref := range inventory.pods.workloads {
		inventory.sources[ref] = append(inventory.sources[ref], evaluationPod{pod: inventory.pods.pods[podRef], ref: podRef})
	}
	seen := map[Workload]bool{}
	declared := map[Workload]bool{}
	for _, r := range set.Resources {
		ref := resourceIdentity(r, defaultNS)
		switch ref.Kind {
		case "Namespace":
			ns, ok := typedObject[core.Namespace](r)
			_, duplicate := inventory.namespaces[ref.Name]
			if !ok || duplicate || ref.Name == "" {
				inventory.invalid = true
				continue
			}
			labels := ns.Labels
			if labels == nil {
				labels = map[string]string{}
			}
			labels["kubernetes.io/metadata.name"] = ref.Name
			inventory.namespaces[ref.Name] = labels
		case "NetworkPolicy":
			if manifest.String(r.Object, "apiVersion") != "networking.k8s.io/v1" {
				inventory.unsupportedPolicy = true
				continue
			}
			var policy netv1.NetworkPolicy
			if ref.Name == "" || seen[ref] || manifest.At(r.Object, "spec", "podSelector") == nil || decodeObject(r.Object, &policy) != nil {
				inventory.invalid = true
				continue
			}
			seen[ref] = true
			policy.Namespace = ref.Namespace
			inventory.policies[ref.Namespace] = append(inventory.policies[ref.Namespace], policy)
		case "CiliumNetworkPolicy", "CiliumClusterwideNetworkPolicy", "GlobalNetworkPolicy", "AdminNetworkPolicy", "BaselineAdminNetworkPolicy":
			inventory.unsupportedPolicy = true
		}
		_, path := scan.PodSpec(r)
		if path == "" || ref.Kind == "Pod" {
			continue
		}
		if declared[ref] {
			inventory.invalid = true
			continue
		}
		declared[ref] = true
		if len(inventory.sources[ref]) > 0 {
			continue
		}
		if pod, ok := declaredPod(r, ref); ok {
			inventory.declarations = append(inventory.declarations, pod)
			inventory.sources[ref] = append(inventory.sources[ref], pod)
		}
	}
	return inventory
}

func declaredPod(r manifest.Resource, w Workload) (evaluationPod, bool) {
	template := manifest.Map(manifest.At(r.Object, "spec", "template"))
	if w.Kind == "CronJob" {
		template = manifest.Map(manifest.At(r.Object, "spec", "jobTemplate", "spec", "template"))
	}
	var t core.PodTemplateSpec
	b, err := json.Marshal(template)
	if err != nil || json.Unmarshal(b, &t) != nil || len(t.Spec.Containers) == 0 || w.Name == "" {
		return evaluationPod{}, false
	}
	t.ObjectMeta.Name, t.ObjectMeta.Namespace = w.Name, w.Namespace
	return evaluationPod{pod: core.Pod{ObjectMeta: t.ObjectMeta, Spec: t.Spec}, ref: w.ID(), template: true}, true
}

// Evaluate uses supplied policy and endpoint declarations. Its result describes policy intent.
func Evaluate(ctx context.Context, set manifest.Set, discovery Discovery) (EvaluatedEnvironment, error) {
	result := EvaluatedEnvironment{
		Scope: discovery.Scope, Version: discovery.Version, UnassignedFlows: discovery.UnassignedFlows,
		Unchecked: discovery.Unchecked, Dependencies: []EvaluatedDependency{},
	}
	inventory := buildEvaluationInventory(set, discovery.Scope.Namespace)
	work := 0
	for _, d := range discovery.Dependencies {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		p := assessDependency(inventory, discovery.Scope, d, &work)
		result.Dependencies = append(result.Dependencies, EvaluatedDependency{Dependency: d, Policy: p})
	}
	return result, nil
}

func assessDependency(inventory evaluationInventory, scope InputScope, d Dependency, work *int) PolicyAssessment {
	result := PolicyAssessment{Result: PolicyUnknown, Backends: []BackendPolicy{}}
	if !scope.PoliciesKnown || inventory.invalid {
		result.Issues = append(result.Issues, "policy_inventory_incomplete")
	}
	if inventory.unsupportedPolicy {
		result.Issues = append(result.Issues, "unsupported_policy_resources")
	}
	sources := inventory.sources[d.Workload]
	if len(sources) == 0 {
		result.Issues = append(result.Issues, "source_workload_unavailable")
		return result
	}
	backends, service, issue := inventory.targets(d.Destination, work)
	if issue != "" {
		result.Issues = append(result.Issues, issue)
		return result
	}
	if len(sources) > 200 || len(backends) > 200 || len(sources)*len(backends) > 1000 {
		result.Issues = append(result.Issues, "path_combination_limit")
		return result
	}
	allowed, denied, unknown := 0, 0, 0
	for _, src := range sources {
		for _, dst := range backends {
			port, resolved := d.Destination.Port, true
			if service != nil {
				port, resolved = serviceTargetPort(*service, dst.pod, port, d.Destination.Protocol)
			}
			in, out := inventory.policies[dst.pod.Namespace], inventory.policies[src.pod.Namespace]
			*work += 1 + len(in) + len(out)
			if *work > maxEnvironmentEntries {
				return PolicyAssessment{Result: PolicyUnknown, Backends: []BackendPolicy{}, Issues: append(result.Issues, "policy_evaluation_limit")}
			}
			row := BackendPolicy{Source: src.ref, Backend: dst.ref, Port: port, Ingress: PolicyUnknown, Egress: PolicyUnknown, Result: PolicyUnknown, UsesTemplate: src.template || dst.template}
			if resolved && !src.pod.Spec.HostNetwork && !dst.pod.Spec.HostNetwork {
				i := direction(in, dst.pod, src.pod, dst.pod, true, inventory.namespaces, d.Destination.Protocol, port)
				e := direction(out, src.pod, dst.pod, dst.pod, false, inventory.namespaces, d.Destination.Protocol, port)
				row.Ingress, row.Egress = state(i), state(e)
				inSnapshotScope := scope.InputKind != "snapshot" || scope.Namespace == "" ||
					(src.pod.Namespace == scope.Namespace && dst.pod.Namespace == scope.Namespace)
				if scope.PoliciesKnown && !inventory.invalid && !inventory.unsupportedPolicy && inSnapshotScope {
					row.Result = state(tristate.And(i, e))
				}
				row.Policies = policyReferences(in, out, dst.pod, src.pod)
			}
			result.Backends = append(result.Backends, row)
			switch row.Result {
			case PolicyAllowed:
				allowed++
			case PolicyDenied:
				denied++
			default:
				unknown++
			}
		}
	}
	slices.SortFunc(result.Backends, func(a, b BackendPolicy) int {
		return cmp.Or(cmp.Compare(a.Source, b.Source), cmp.Compare(a.Backend, b.Backend), cmp.Compare(a.Port, b.Port))
	})
	switch {
	case allowed > 0 && denied > 0:
		result.Result = PolicyMixed
	case unknown > 0:
		result.Issues = append(result.Issues, "unresolved_backend_policy")
	case denied > 0:
		result.Result = PolicyDenied
	case allowed > 0:
		result.Result = PolicyAllowed
	}
	return result
}

func (i evaluationInventory) targets(e Endpoint, work *int) ([]evaluationPod, *core.Service, string) {
	switch e.Kind {
	case PodEndpoint:
		key := namespaceName(e.Namespace, e.Name)
		if pod, ok := i.pods.pods[key]; ok {
			return []evaluationPod{{ref: key, pod: pod}}, nil, ""
		}
		return nil, nil, "destination_pod_unavailable"
	case ServiceEndpoint:
		return i.serviceTargets(namespaceName(e.Namespace, e.Name), work)
	default:
		return nil, nil, "external_path_requires_dns_routing_firewall_and_target_evidence"
	}
}

func (i evaluationInventory) serviceTargets(key string, work *int) ([]evaluationPod, *core.Service, string) {
	s, ok := i.pods.services[key]
	if !ok {
		return nil, nil, "destination_service_unavailable"
	}
	if len(s.Spec.Selector) == 0 || s.Spec.Type == core.ServiceTypeExternalName {
		return nil, nil, "service_has_no_local_selector"
	}
	*work += len(i.pods.pods) + len(i.declarations)
	if *work > maxEnvironmentEntries {
		return nil, nil, "backend_selection_limit"
	}
	var targets []evaluationPod
	for name, pod := range i.pods.pods {
		if serviceSelects(s, pod) {
			targets = append(targets, evaluationPod{ref: name, pod: pod})
		}
	}
	for _, pod := range i.declarations {
		if serviceSelects(s, pod.pod) {
			targets = append(targets, pod)
		}
	}
	if len(targets) == 0 {
		return nil, nil, "service_backends_unavailable"
	}
	return targets, &s, ""
}

func policyReferences(ingress, egress []netv1.NetworkPolicy, dest, src core.Pod) []string {
	var refs []string
	for j, policies := range [][]netv1.NetworkPolicy{ingress, egress} {
		pod := dest
		if j == 1 {
			pod = src
		}
		for _, p := range policies {
			selector, err := meta.LabelSelectorAsSelector(&p.Spec.PodSelector)
			if err == nil && selector.Matches(labels.Set(pod.Labels)) {
				refs = append(refs, namespaceName(p.Namespace, p.Name))
			}
		}
	}
	slices.Sort(refs)
	return slices.Compact(refs)
}
