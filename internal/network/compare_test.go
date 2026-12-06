package network

import "testing"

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
