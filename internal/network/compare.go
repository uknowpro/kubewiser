package network

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/uknowpro/kubewiser/internal/manifest"
)

type EnvironmentInput struct {
	Set        manifest.Set
	Scope      InputScope
	FlowFile   string
	FlowData   []byte
	SourceCode *GoSourceInput
}

type DependencyRef struct {
	Workload    Workload `json:"workload"`
	Destination Endpoint `json:"destination"`
}

type WorkloadMapping struct {
	From Workload `json:"from"`
	To   Workload `json:"to"`
}

type EndpointMapping struct {
	From Endpoint `json:"from"`
	To   Endpoint `json:"to"`
}

type CompareOptions struct {
	Workloads []WorkloadMapping `json:"workloads,omitempty"`
	Endpoints []EndpointMapping `json:"endpoints,omitempty"`
	Required  []DependencyRef   `json:"required,omitempty"`
}

type ComparedPath struct {
	Before            *EvaluatedDependency `json:"before,omitempty"`
	After             *EvaluatedDependency `json:"after,omitempty"`
	BeforeObservation string               `json:"before_observation,omitempty"`
	AfterObservation  string               `json:"after_observation,omitempty"`
	Required          bool                 `json:"required"`
	Status            string               `json:"status"`
	NextCheck         string               `json:"next_check"`
}

type Comparison struct {
	Gate                  *GateReport    `json:"gate,omitempty"`
	Version               string         `json:"schema_version"`
	Before                InputScope     `json:"before_scope"`
	After                 InputScope     `json:"after_scope"`
	BeforeUnchecked       []string       `json:"before_unchecked"`
	AfterUnchecked        []string       `json:"after_unchecked"`
	BeforeUnassignedFlows int            `json:"before_unassigned_flow_groups"`
	AfterUnassignedFlows  int            `json:"after_unassigned_flow_groups"`
	Rows                  []ComparedPath `json:"rows"`
	Counts                map[string]int `json:"counts"`
}

func Inspect(ctx context.Context, input EnvironmentInput) (EvaluatedEnvironment, error) {
	discovered, err := Discover(ctx, input.Set, input.Scope)
	if err != nil {
		return EvaluatedEnvironment{}, err
	}
	if input.SourceCode != nil {
		if err := attachGoSource(ctx, &discovered, input.Set, *input.SourceCode); err != nil {
			return EvaluatedEnvironment{}, err
		}
	}
	if input.FlowData != nil {
		if input.FlowFile != "" {
			return EvaluatedEnvironment{}, fmt.Errorf("provide one source of flow evidence")
		}
		flows, err := parseFlows(ctx, input.FlowData, true)
		if err != nil {
			return EvaluatedEnvironment{}, err
		}
		if err := attachFlows(ctx, &discovered, input.Set, flows); err != nil {
			return EvaluatedEnvironment{}, err
		}
	} else if err := AttachObservations(ctx, &discovered, input.Set, input.FlowFile); err != nil {
		return EvaluatedEnvironment{}, err
	}
	return Evaluate(ctx, input.Set, discovered)
}

func CompareEnvironments(ctx context.Context, before, after EnvironmentInput, options CompareOptions) (Comparison, error) {
	a, err := Inspect(ctx, before)
	if err != nil {
		return Comparison{}, fmt.Errorf("current environment: %w", err)
	}
	b, err := Inspect(ctx, after)
	if err != nil {
		return Comparison{}, fmt.Errorf("target environment: %w", err)
	}
	return compareEvaluated(a, b, options)
}

func compareEvaluated(before, after EvaluatedEnvironment, o CompareOptions) (Comparison, error) {
	result := Comparison{
		Version: DependencyReportVersion, Before: before.Scope, After: after.Scope,
		BeforeUnchecked: before.Unchecked, AfterUnchecked: after.Unchecked,
		BeforeUnassignedFlows: before.UnassignedFlows, AfterUnassignedFlows: after.UnassignedFlows,
		Rows: []ComparedPath{}, Counts: map[string]int{},
	}
	workloads := map[Workload]Workload{}
	targetWorkloads := map[Workload]bool{}
	for _, m := range o.Workloads {
		if !validWorkload(m.From) || !validWorkload(m.To) || workloads[m.From].Name != "" || targetWorkloads[m.To] {
			return result, fmt.Errorf("invalid or conflicting workload mapping")
		}
		workloads[m.From], targetWorkloads[m.To] = m.To, true
	}
	endpoints := map[Endpoint]Endpoint{}
	targetEndpoints := map[Endpoint]bool{}
	for _, m := range o.Endpoints {
		if !validEndpoint(m.From) || !validEndpoint(m.To) || endpoints[m.From].Name != "" || targetEndpoints[m.To] {
			return result, fmt.Errorf("invalid or conflicting endpoint mapping")
		}
		endpoints[m.From], targetEndpoints[m.To] = m.To, true
	}
	required := map[dependencyKey]bool{}
	for _, path := range o.Required {
		if !validWorkload(path.Workload) || !validEndpoint(path.Destination) {
			return result, fmt.Errorf("invalid required dependency")
		}
		required[dependencyKey{path.Workload, path.Destination}] = true
	}
	toKey := func(key dependencyKey) dependencyKey {
		if w, ok := workloads[key.Workload]; ok {
			key.Workload = w
		}
		if e, ok := endpoints[key.Destination]; ok {
			key.Destination = e
		}
		return key
	}
	targets := map[dependencyKey]*EvaluatedDependency{}
	for i := range after.Dependencies {
		dep := &after.Dependencies[i]
		targets[dep.key()] = dep
	}
	counts := map[dependencyKey]int{}
	for _, dep := range before.Dependencies {
		counts[toKey(dep.key())]++
	}
	seen := map[dependencyKey]bool{}
	missingRequired := maps.Clone(required)
	for i := range before.Dependencies {
		dep := &before.Dependencies[i]
		from, to := dep.key(), toKey(dep.key())
		row := ComparedPath{Before: dep, After: targets[to], Required: required[from] || required[to]}
		seen[to] = true
		if counts[to] > 1 {
			row.After = nil
			row.Status, row.NextCheck = "cannot_compare", "resolve_mapping_collision"
		}
		addComparisonRow(&result, row, before.Scope, after.Scope)
		delete(missingRequired, from)
		delete(missingRequired, to)
	}
	for i := range after.Dependencies {
		dep := &after.Dependencies[i]
		key := dep.key()
		if !seen[key] {
			addComparisonRow(&result, ComparedPath{After: dep, Required: required[key]}, before.Scope, after.Scope)
		}
		delete(missingRequired, key)
	}
	missing := make([]dependencyKey, 0, len(missingRequired))
	for key := range missingRequired {
		missing = append(missing, key)
	}
	slices.SortFunc(missing, dependencyOrder)
	for _, key := range missing {
		dep := &EvaluatedDependency{
			Dependency: Dependency{Workload: key.Workload, Destination: key.Destination, Evidence: []Evidence{}, Observations: []Flow{}},
			Policy:     PolicyAssessment{Result: PolicyUnknown, Backends: []BackendPolicy{}},
		}
		addComparisonRow(&result, ComparedPath{Before: dep, Required: true, Status: "required_missing", NextCheck: "supply_required_dependency"}, before.Scope, after.Scope)
	}
	return result, nil
}

func validWorkload(w Workload) bool { return w.Name != "" && w.Namespace != "" && w.Kind != "" }

func validEndpoint(e Endpoint) bool {
	if e.Name == "" || e.Port < 1 || e.Port > 65535 || (e.Protocol != "TCP" && e.Protocol != "UDP" && e.Protocol != "SCTP") {
		return false
	}
	switch e.Kind {
	case ServiceEndpoint, PodEndpoint:
		return e.Namespace != ""
	case HostEndpoint, IPEndpoint:
		return e.Namespace == ""
	default:
		return false
	}
}

func addComparisonRow(result *Comparison, row ComparedPath, before, after InputScope) {
	row.BeforeObservation = observationState(before, row.Before)
	row.AfterObservation = observationState(after, row.After)
	if row.Status == "" {
		row.Status, row.NextCheck = transition(row.Before, row.After)
	}
	result.Rows = append(result.Rows, row)
	result.Counts[row.Status]++
}

func transition(before, after *EvaluatedDependency) (string, string) {
	if before == nil {
		return "target_only", "verify_new_dependency"
	}
	if after == nil {
		return "current_only", "confirm_target_identity_and_dependency"
	}
	old, next := before.Policy.Result, after.Policy.Result
	switch {
	case next == PolicyUnknown:
		return "needs_target_evidence", "supply_target_policy_or_runtime_evidence"
	case next == PolicyMixed:
		return "partial_backend_block", "review_backend_policy"
	case old == PolicyUnknown:
		return "cannot_compare", "supply_current_policy_evidence"
	case next == PolicyDenied && old != PolicyDenied:
		return "new_policy_block", "review_target_network_policy"
	case next == PolicyDenied:
		return "policy_block_remains", "review_target_network_policy"
	case old == PolicyDenied || old == PolicyMixed:
		return "policy_block_resolved", "verify_target_connectivity"
	default:
		return "policy_allow_unchanged", "verify_target_connectivity"
	}
}

func observationState(scope InputScope, dep *EvaluatedDependency) string {
	if dep == nil {
		return ""
	}
	if !scope.FlowSupplied {
		return "no_flow_input"
	}
	var forwarded, dropped bool
	for _, f := range dep.Observations {
		forwarded = forwarded || f.Verdict == "FORWARDED"
		dropped = dropped || f.Verdict == "DROPPED"
	}
	switch {
	case forwarded && dropped:
		return "observed_mixed"
	case forwarded:
		return "observed_forwarded"
	case dropped:
		return "observed_dropped"
	case len(dep.Observations) > 0:
		return "observed_other"
	default:
		return "no_matching_flow"
	}
}
