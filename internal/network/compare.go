package network

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/uknowpro/kubewiser/internal/manifest"
)

// ReviewRuleset identifies the semantics of network comparisons and gate decisions.
const ReviewRuleset = "network-review/v2"

type EnvironmentInput struct {
	Set         manifest.Set
	Scope       InputScope
	FlowFile    string
	FlowData    []byte
	CaptureFile string
	CaptureData []byte
	SourceCode  *GoSourceInput
}

// ReviewInputEvidence identifies the bytes and policy inventory used in a comparison.
type ReviewInputEvidence struct {
	Before     EnvironmentEvidence `json:"before"`
	After      EnvironmentEvidence `json:"after"`
	GateSHA256 string              `json:"gateSHA256,omitempty"`
}

type EnvironmentEvidence struct {
	ManifestSHA256          string `json:"manifestSHA256"`
	FlowsSHA256             string `json:"flowsSHA256,omitempty"`
	FlowCaptureSHA256       string `json:"flowCaptureSHA256,omitempty"`
	PolicyInventoryComplete bool   `json:"policyInventoryComplete"`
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

type mappingGaps struct {
	workloads map[Workload]bool
	endpoints map[Endpoint]bool
}

func (g mappingGaps) affects(key dependencyKey) bool {
	return g.workloads[key.Workload] || g.endpoints[key.Destination]
}

func missingMappingInputs(dependencies []EvaluatedDependency, workloads map[Workload]Workload, endpoints map[Endpoint]Endpoint) mappingGaps {
	var gaps mappingGaps
	if len(workloads)+len(endpoints) == 0 {
		return gaps
	}
	presentWorkloads, presentEndpoints := map[Workload]bool{}, map[Endpoint]bool{}
	for _, dep := range dependencies {
		presentWorkloads[dep.Workload] = true
		presentEndpoints[dep.Destination] = true
	}
	gaps.workloads = map[Workload]bool{}
	for expected, counterpart := range workloads {
		if !presentWorkloads[expected] {
			gaps.workloads[counterpart] = true
		}
	}
	gaps.endpoints = map[Endpoint]bool{}
	for expected, counterpart := range endpoints {
		if !presentEndpoints[expected] {
			gaps.endpoints[counterpart] = true
		}
	}
	return gaps
}

type ComparedPath struct {
	Before                 *EvaluatedDependency `json:"before,omitempty"`
	After                  *EvaluatedDependency `json:"after,omitempty"`
	BeforeObservation      string               `json:"before_observation,omitempty"`
	AfterObservation       string               `json:"after_observation,omitempty"`
	BeforeObservedVerdicts *ObservedVerdicts    `json:"before_observed_verdicts,omitempty"`
	AfterObservedVerdicts  *ObservedVerdicts    `json:"after_observed_verdicts,omitempty"`
	Required               bool                 `json:"required"`
	RequiredPaths          []DependencyRef      `json:"required_paths,omitempty"`
	Status                 string               `json:"status"`
	NextCheck              string               `json:"next_check"`
}

type Comparison struct {
	Gate                    *GateReport              `json:"gate,omitempty"`
	Version                 string                   `json:"schema_version"`
	Before                  InputScope               `json:"before_scope"`
	After                   InputScope               `json:"after_scope"`
	CaptureWindows          CaptureWindowRelation    `json:"flow_capture_window_relation,omitempty"`
	CaptureScopeDifferences []CaptureScopeDifference `json:"flow_capture_scope_differences,omitempty"`
	BeforeUnchecked         []string                 `json:"before_unchecked"`
	AfterUnchecked          []string                 `json:"after_unchecked"`
	BeforeUnresolved        []UnresolvedDestination  `json:"before_unresolved_destinations,omitempty"`
	AfterUnresolved         []UnresolvedDestination  `json:"after_unresolved_destinations,omitempty"`
	BeforeUnassignedFlows   int                      `json:"before_unassigned_flow_groups"`
	AfterUnassignedFlows    int                      `json:"after_unassigned_flow_groups"`
	Rows                    []ComparedPath           `json:"rows"`
	Counts                  map[string]int           `json:"counts"`
}

func Inspect(ctx context.Context, input EnvironmentInput) (EvaluatedEnvironment, error) {
	discovered, err := Discover(ctx, input.Set, input.Scope)
	if err != nil {
		return EvaluatedEnvironment{}, err
	}
	if input.CaptureFile != "" || input.CaptureData != nil {
		if input.FlowFile == "" && input.FlowData == nil {
			return EvaluatedEnvironment{}, fmt.Errorf("Hubble capture scope requires saved flows")
		}
		discovered.Scope.FlowCapture, err = readFlowCaptureScope(input.CaptureFile, input.CaptureData)
		if err != nil {
			return EvaluatedEnvironment{}, err
		}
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
	if discovered.Scope.FlowCapture != nil {
		checkFlowCaptureWindow(&discovered.Scope)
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

// CompareInventory compares environments already evaluated by Inspect.
func CompareInventory(before, after EvaluatedEnvironment, options CompareOptions) (Comparison, error) {
	return compareEvaluated(before, after, options)
}

func compareEvaluated(before, after EvaluatedEnvironment, o CompareOptions) (Comparison, error) {
	result := Comparison{
		Version: DependencyReportVersion, Before: before.Scope, After: after.Scope,
		CaptureWindows:          compareCaptureWindows(before.Scope, after.Scope),
		CaptureScopeDifferences: compareCaptureScopes(before.Scope, after.Scope),
		BeforeUnchecked:         before.Unchecked, AfterUnchecked: after.Unchecked,
		BeforeUnresolved: before.Unresolved, AfterUnresolved: after.Unresolved,
		BeforeUnassignedFlows: before.UnassignedFlows, AfterUnassignedFlows: after.UnassignedFlows,
		Rows: []ComparedPath{}, Counts: map[string]int{},
	}
	workloads := map[Workload]Workload{}
	targetWorkloads := map[Workload]Workload{}
	for _, m := range o.Workloads {
		if !validWorkload(m.From) || !validWorkload(m.To) || workloads[m.From].Name != "" || targetWorkloads[m.To].Name != "" {
			return result, fmt.Errorf("invalid or conflicting workload mapping")
		}
		workloads[m.From], targetWorkloads[m.To] = m.To, m.From
	}
	endpoints := map[Endpoint]Endpoint{}
	targetEndpoints := map[Endpoint]Endpoint{}
	for _, m := range o.Endpoints {
		if !validEndpoint(m.From) || !validEndpoint(m.To) || endpoints[m.From].Name != "" || targetEndpoints[m.To].Name != "" {
			return result, fmt.Errorf("invalid or conflicting endpoint mapping")
		}
		endpoints[m.From], targetEndpoints[m.To] = m.To, m.From
	}
	beforeMissing := missingMappingInputs(before.Dependencies, workloads, endpoints)
	afterMissing := missingMappingInputs(after.Dependencies, targetWorkloads, targetEndpoints)
	if n := len(beforeMissing.workloads) + len(beforeMissing.endpoints); n > 0 {
		result.BeforeUnchecked = append(slices.Clone(result.BeforeUnchecked), fmt.Sprintf("mapping_source_not_in_dependency_inventory: %d", n))
	}
	if n := len(afterMissing.workloads) + len(afterMissing.endpoints); n > 0 {
		result.AfterUnchecked = append(slices.Clone(result.AfterUnchecked), fmt.Sprintf("mapping_target_not_in_dependency_inventory: %d", n))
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
	markRequired := func(row *ComparedPath, keys ...dependencyKey) {
		for _, key := range keys {
			ref := DependencyRef(key)
			if required[key] && !slices.Contains(row.RequiredPaths, ref) {
				row.RequiredPaths = append(row.RequiredPaths, ref)
				delete(missingRequired, key)
			}
		}
		row.Required = len(row.RequiredPaths) != 0
	}
	for i := range before.Dependencies {
		dep := &before.Dependencies[i]
		from, to := dep.key(), toKey(dep.key())
		row := ComparedPath{Before: dep, After: targets[to]}
		markRequired(&row, from, to)
		seen[to] = true
		if counts[to] > 1 {
			row.After = nil
			row.Status, row.NextCheck = "cannot_compare", "resolve_mapping_collision"
		} else if row.After == nil && afterMissing.affects(from) {
			row.Status, row.NextCheck = "cannot_compare", "resolve_missing_mapping_target"
		}
		addComparisonRow(&result, row, before.Scope, after.Scope)
	}
	orphanedSources := map[dependencyKey][]dependencyKey{}
	for key := range missingRequired {
		mapped := toKey(key)
		if mapped != key && targets[key] == nil && targets[mapped] != nil && !seen[mapped] {
			orphanedSources[mapped] = append(orphanedSources[mapped], key)
		}
	}
	for i := range after.Dependencies {
		dep := &after.Dependencies[i]
		key := dep.key()
		if !seen[key] {
			row := ComparedPath{After: dep}
			sources := orphanedSources[key]
			markRequired(&row, key)
			// One absent source may refer to this target. Several sources need
			// independent evidence to disambiguate their required paths.
			if len(sources) == 1 {
				markRequired(&row, sources[0])
			}
			if len(sources) > 0 || beforeMissing.affects(key) {
				row.Status, row.NextCheck = "cannot_compare", "resolve_missing_mapping_source"
			}
			addComparisonRow(&result, row, before.Scope, after.Scope)
		}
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
		addComparisonRow(&result, ComparedPath{Before: dep, Required: true, RequiredPaths: []DependencyRef{DependencyRef(key)},
			Status: "required_missing", NextCheck: "supply_required_dependency"}, before.Scope, after.Scope)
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
	row.BeforeObservation, row.BeforeObservedVerdicts = observationState(before, row.Before)
	row.AfterObservation, row.AfterObservedVerdicts = observationState(after, row.After)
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

func observationState(scope InputScope, dep *EvaluatedDependency) (string, *ObservedVerdicts) {
	if scope.FlowSupplied && scope.FlowScopeMismatch() {
		return "flow_source_scope_mismatch", nil
	}
	if dep == nil {
		return "", nil
	}
	if !scope.FlowSupplied {
		return "no_flow_input", nil
	}
	verdicts := SummarizeObservedVerdicts(dep.Observations)
	if verdicts != nil {
		switch {
		case verdicts.Forwarded != nil && verdicts.Dropped != nil:
			return "observed_mixed", verdicts
		case verdicts.Forwarded != nil:
			return "observed_forwarded", verdicts
		default:
			return "observed_dropped", verdicts
		}
	}
	if len(dep.Observations) > 0 {
		return "observed_other", nil
	}
	if scope.FlowCoverage != nil {
		return "flow_capture_incomplete", nil
	}
	return "no_matching_flow", nil
}
