package network

import (
	"slices"
	"testing"
	"time"
)

func TestComparisonMappingAndIndependentObservation(t *testing.T) {
	from := Workload{Group: "apps", Kind: "Deployment", Namespace: "old", Name: "demo"}
	to := Workload{Group: "apps", Kind: "Deployment", Namespace: "new", Name: "demo"}
	e := Endpoint{Kind: HostEndpoint, Name: "api.example", Port: 443, Protocol: "TCP"}
	old := EvaluatedDependency{Dependency: Dependency{Workload: from, Destination: e, Observations: []Flow{{Verdict: "FORWARDED"}}}, Policy: PolicyAssessment{Result: PolicyAllowed}}
	target := EvaluatedDependency{Dependency: Dependency{Workload: to, Destination: e}, Policy: PolicyAssessment{Result: PolicyDenied}}
	opts := CompareOptions{Workloads: []WorkloadMapping{{from, to}}, Required: []DependencyRef{{to, e}}}
	b := EvaluatedEnvironment{Scope: InputScope{FlowSupplied: true}, Dependencies: []EvaluatedDependency{old}}
	a := EvaluatedEnvironment{Dependencies: []EvaluatedDependency{target}}
	result, err := compareEvaluated(b, a, opts)
	if err != nil || len(result.Rows) != 1 {
		t.Fatalf("comparison %+v: %v", result, err)
	}
	row := result.Rows[0]
	if row.Status != "new_policy_block" || row.BeforeObservation != "observed_forwarded" || row.AfterObservation != "no_flow_input" || !row.Required {
		t.Fatalf("unexpected row: %+v", row)
	}
	b.Dependencies = append(b.Dependencies, target)
	result, err = compareEvaluated(b, a, opts)
	if err != nil || result.Counts["cannot_compare"] != 2 {
		t.Fatalf("expected collision, got %+v: %v", result, err)
	}
}

func TestMappedRequirementUsesExistingTargetWhenSourcePathIsAbsent(t *testing.T) {
	source := DependencyRef{Workload: Workload{Kind: "Pod", Namespace: "old", Name: "app"},
		Destination: Endpoint{Kind: ServiceEndpoint, Namespace: "old", Name: "api", Port: 80, Protocol: "TCP"}}
	target := DependencyRef{Workload: Workload{Kind: "Pod", Namespace: "new", Name: "app"},
		Destination: Endpoint{Kind: ServiceEndpoint, Namespace: "new", Name: "api-new", Port: 80, Protocol: "TCP"}}
	options := CompareOptions{
		Workloads: []WorkloadMapping{{source.Workload, target.Workload}},
		Endpoints: []EndpointMapping{{source.Destination, target.Destination}},
		Required:  []DependencyRef{source, target},
	}
	newPath := EvaluatedDependency{Dependency: Dependency{Workload: target.Workload, Destination: target.Destination},
		Policy: PolicyAssessment{Result: PolicyAllowed}}
	report, err := compareEvaluated(EvaluatedEnvironment{}, EvaluatedEnvironment{Dependencies: []EvaluatedDependency{newPath}}, options)
	if err != nil || len(report.Rows) != 1 || report.Counts["required_missing"] != 0 {
		t.Fatalf("duplicated or missing requirement: %+v %v", report, err)
	}
	row := report.Rows[0]
	if row.Status != "cannot_compare" || row.NextCheck != "resolve_missing_mapping_source" ||
		row.Before != nil || row.After == nil || !row.Required || !slices.Equal(row.RequiredPaths, []DependencyRef{target, source}) {
		t.Fatalf("undisclosed mapped requirement or invented before evidence: %+v", row)
	}
	policy := GatePolicy{Required: []DependencyRef{source}, Exceptions: []GateException{{
		Path: source, Condition: gateIncomparable, Owner: "team", Reason: "source evidence is being collected", ExpiresOn: "2026-12-06",
	}}}
	if err := policy.Validate(); err != nil {
		t.Fatal(err)
	}
	ApplyGate(&report, policy, time.Date(2026, 12, 6, 23, 59, 0, 0, time.UTC))
	if report.Gate.RequiredRows != 1 || report.Gate.Blocking != 0 || len(report.Gate.Decisions) != 1 ||
		report.Gate.Decisions[0].Decision != "accepted_exception" {
		t.Fatalf("exception did not follow its exact mapped requirement: %+v", report.Gate)
	}
	ApplyGate(&report, policy, time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC))
	if report.Gate.Blocking != 1 || report.Gate.Decisions[0].Decision != "expired_exception" {
		t.Fatalf("mapping changed expiration enforcement: %+v", report.Gate)
	}
	RedactComparisonAddresses(&report)
	redacted := report.Rows[0]
	if redacted.RequiredPaths[0].Destination != redacted.After.Destination ||
		redacted.RequiredPaths[1].Destination.Name == source.Destination.Name ||
		redacted.RequiredPaths[1].Destination.Namespace != "" || row.RequiredPaths[1] != source {
		t.Fatalf("address redaction omitted or mutated required references: %+v", redacted)
	}
}

func TestRequiredMappingDoesNotConflateSeveralMissingSources(t *testing.T) {
	oldApp := Workload{Kind: "Pod", Namespace: "old", Name: "app"}
	newApp := Workload{Kind: "Pod", Namespace: "new", Name: "app"}
	oldService := Endpoint{Kind: ServiceEndpoint, Namespace: "old", Name: "api", Port: 80, Protocol: "TCP"}
	newService := Endpoint{Kind: ServiceEndpoint, Namespace: "new", Name: "api", Port: 80, Protocol: "TCP"}
	target := EvaluatedEnvironment{Dependencies: []EvaluatedDependency{{
		Dependency: Dependency{Workload: newApp, Destination: newService}, Policy: PolicyAssessment{Result: PolicyAllowed},
	}}}
	result, err := compareEvaluated(EvaluatedEnvironment{}, target, CompareOptions{
		Workloads: []WorkloadMapping{{oldApp, newApp}}, Endpoints: []EndpointMapping{{oldService, newService}},
		Required: []DependencyRef{{oldApp, newService}, {newApp, oldService}},
	})
	if err != nil || len(result.Rows) != 3 || result.Counts["required_missing"] != 2 ||
		result.Rows[0].Required || result.Rows[0].Status != "cannot_compare" {
		t.Fatalf("ambiguous source grouped with a single target: %+v %v", result, err)
	}
}

func TestComparisonReportsMissingMappedIdentities(t *testing.T) {
	oldApp := Workload{Kind: "Pod", Namespace: "old", Name: "app"}
	newApp := Workload{Kind: "Pod", Namespace: "new", Name: "app"}
	oldService := Endpoint{Kind: ServiceEndpoint, Namespace: "old", Name: "service", Port: 443, Protocol: "TCP"}
	newService := Endpoint{Kind: ServiceEndpoint, Namespace: "new", Name: "service-renamed", Port: 443, Protocol: "TCP"}
	removed := EvaluatedDependency{Dependency: Dependency{Workload: oldApp, Destination: oldService}, Policy: PolicyAssessment{Result: PolicyAllowed}}
	added := EvaluatedDependency{Dependency: Dependency{Workload: newApp, Destination: newService}, Policy: PolicyAssessment{Result: PolicyAllowed}}
	current := EvaluatedEnvironment{Dependencies: []EvaluatedDependency{removed}}
	target := EvaluatedEnvironment{Dependencies: []EvaluatedDependency{added}}
	options := CompareOptions{Workloads: []WorkloadMapping{{oldApp, newApp}}, Endpoints: []EndpointMapping{{oldService, newService}}}
	result, err := compareEvaluated(current, target, options)
	if err != nil || len(result.Rows) != 1 || result.Rows[0].Status != "policy_allow_unchanged" || len(result.BeforeUnchecked)+len(result.AfterUnchecked) != 0 {
		t.Fatalf("workload and Service rename did not match: %+v, %v", result, err)
	}
	result, err = compareEvaluated(current, EvaluatedEnvironment{}, options)
	if err != nil || len(result.Rows) != 1 || result.Rows[0].Status != "cannot_compare" || result.Rows[0].NextCheck != "resolve_missing_mapping_target" ||
		!slices.Equal(result.AfterUnchecked, []string{"mapping_target_not_in_dependency_inventory: 2"}) {
		t.Fatalf("missing target mapping not distinguished from ordinary removal: %+v, %v", result, err)
	}
	result, err = compareEvaluated(EvaluatedEnvironment{}, target, options)
	if err != nil || len(result.Rows) != 1 || result.Rows[0].Status != "cannot_compare" || result.Rows[0].NextCheck != "resolve_missing_mapping_source" ||
		!slices.Equal(result.BeforeUnchecked, []string{"mapping_source_not_in_dependency_inventory: 2"}) {
		t.Fatalf("missing source mapping not distinguished from ordinary addition: %+v, %v", result, err)
	}
	result, err = compareEvaluated(current, target, CompareOptions{})
	if err != nil || result.Counts["current_only"] != 1 || result.Counts["target_only"] != 1 {
		t.Fatalf("unmapped inventory did not preserve additions and removals: %+v, %v", result, err)
	}
	options.Endpoints = append(options.Endpoints, EndpointMapping{newService, newService})
	if _, err := compareEvaluated(current, target, options); err == nil || err.Error() != "invalid or conflicting endpoint mapping" {
		t.Fatalf("duplicate target mapping accepted: %v", err)
	}
}

func TestComparisonKeepsObservedVerdictsAndPolicyTransitionsSeparate(t *testing.T) {
	workload := Workload{Kind: "Pod", Namespace: "demo", Name: "client"}
	for _, tc := range []struct{ before, after, want string }{
		{PolicyAllowed, PolicyDenied, "new_policy_block"},
		{PolicyDenied, PolicyAllowed, "policy_block_resolved"},
		{PolicyDenied, PolicyDenied, "policy_block_remains"},
		{PolicyAllowed, PolicyAllowed, "policy_allow_unchanged"},
		{PolicyAllowed, PolicyMixed, "partial_backend_block"},
		{PolicyAllowed, PolicyUnknown, "needs_target_evidence"},
		{PolicyUnknown, PolicyAllowed, "cannot_compare"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			endpoint := Endpoint{Kind: ServiceEndpoint, Namespace: "demo", Name: "api", Port: 80, Protocol: "TCP"}
			old := EvaluatedDependency{Dependency: Dependency{Workload: workload, Destination: endpoint}, Policy: PolicyAssessment{Result: tc.before}}
			next := EvaluatedDependency{Dependency: Dependency{Workload: workload, Destination: endpoint, Observations: []Flow{{Verdict: "FORWARDED"}, {Verdict: "DROPPED"}}},
				Policy: PolicyAssessment{Result: tc.after}}
			result, err := compareEvaluated(EvaluatedEnvironment{Dependencies: []EvaluatedDependency{old}},
				EvaluatedEnvironment{Scope: InputScope{FlowSupplied: true}, Dependencies: []EvaluatedDependency{next}},
				CompareOptions{Required: []DependencyRef{{Workload: workload, Destination: endpoint}}})
			if err != nil || len(result.Rows) != 1 || result.Counts[tc.want] != 1 {
				t.Fatalf("unexpected comparison: %+v, %v", result, err)
			}
			row := result.Rows[0]
			if row.NextCheck == "" || !row.Required || row.AfterObservation != "observed_mixed" || row.BeforeObservation != "no_flow_input" {
				t.Fatalf("coverage and gate metadata lost: %+v", row)
			}
		})
	}
}
