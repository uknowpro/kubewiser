package reviewbundle

import (
	"reflect"
	"testing"

	"github.com/uknowpro/kubewiser/internal/network"
)

func TestComparePreviewReference(t *testing.T) {
	policy := network.GatePolicy{Required: []network.DependencyRef{
		{Workload: network.Workload{Kind: "Pod", Namespace: "demo", Name: "a"}},
		{Workload: network.Workload{Kind: "Pod", Namespace: "demo", Name: "b"}},
	}}
	gate := &network.GateReport{Status: "failed", RequiredRows: 2, Blocking: 1,
		Decisions: []network.GateDecision{{Row: 1, Condition: "target_policy_block", Decision: "blocking"}}}
	current := network.Comparison{Gate: gate, Rows: []network.ComparedPath{
		{RequiredPaths: policy.Required[:1]}, {RequiredPaths: policy.Required[1:]}},
	}
	for _, tc := range []struct {
		name     string
		rows     []verifiedPath
		archived network.GateReport
		want     string
	}{
		{"decisions on the same logical path", []verifiedPath{{row: 8}, {row: 4}}, network.GateReport{
			Status: "failed", RequiredRows: 2, Blocking: 1, Decisions: []network.GateDecision{
				{Row: 8, Condition: "target_policy_block", Decision: "blocking"}}}, "matches"},
		{"same count but different logical path", []verifiedPath{{row: 8}, {row: 4}}, network.GateReport{
			Status: "failed", RequiredRows: 2, Blocking: 1, Decisions: []network.GateDecision{
				{Row: 4, Condition: "target_policy_block", Decision: "blocking"}}}, "decisions_changed"},
		{"same count but different condition", []verifiedPath{{row: 8}, {row: 4}}, network.GateReport{
			Status: "failed", RequiredRows: 2, Blocking: 1, Decisions: []network.GateDecision{
				{Row: 8, Condition: "target_observed_drop", Decision: "blocking"}}}, "decisions_changed"},
		{"previous report without a required path index", nil, *gate, "outcome_only"},
		{"different blocking count", nil, network.GateReport{Status: "passed", RequiredRows: 2}, "outcome_changed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ref := verifiedReview{Metadata: Metadata{Candidate: outcome(&tc.archived)}, paths: tc.rows,
				gates: [2]*network.GateReport{nil, &tc.archived}}
			if got := comparePreviewReference(ref, policy, current); got != tc.want {
				t.Fatalf("reference comparison %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCompareGatePaths(t *testing.T) {
	path := func(host string) network.DependencyRef {
		return network.DependencyRef{
			Workload:    network.Workload{Kind: "Pod", Namespace: "demo", Name: "app"},
			Destination: network.Endpoint{Kind: "host", Name: host, Port: 443, Protocol: "TCP"},
		}
	}
	unchanged, removedBlock := path("unchanged"), path("removed-block")
	notes, stillBlocked, newlyBlocked := path("notes"), path("still-blocked"), path("newly-blocked")
	removedAllowed, addedAllowed := path("removed-allowed"), path("added-allowed")
	current := network.GatePolicy{Required: []network.DependencyRef{unchanged, removedBlock, notes, stillBlocked, newlyBlocked, removedAllowed}}
	proposed := network.GatePolicy{Required: []network.DependencyRef{stillBlocked, unchanged, notes, newlyBlocked, addedAllowed}}

	blocked := network.GateDecision{Condition: "target_policy_block", Decision: "blocking"}
	missing := network.GateDecision{Condition: "target_evidence_missing", Decision: "blocking"}
	accepted := network.GateDecision{Condition: blocked.Condition, Decision: "accepted_exception",
		ExceptionStartsOn: "2026-01-01", ExceptionExpiresOn: "2026-12-31", ExceptionOwner: "reviewer", ExceptionReason: "first note"}
	updated := accepted
	updated.ExceptionReason = "second note"
	report := func(policy network.GatePolicy, decisions map[network.DependencyRef]network.GateDecision) network.Comparison {
		result := network.Comparison{Gate: &network.GateReport{}}
		for i, required := range policy.Required {
			result.Rows = append(result.Rows, network.ComparedPath{Required: true, RequiredPaths: []network.DependencyRef{required}})
			if decision, exists := decisions[required]; exists {
				decision.Row = i + 1
				result.Gate.Decisions = append(result.Gate.Decisions, decision)
			}
		}
		return result
	}
	before := report(current, map[network.DependencyRef]network.GateDecision{
		unchanged: blocked, removedBlock: blocked, notes: accepted, stillBlocked: blocked,
	})
	after := report(proposed, map[network.DependencyRef]network.GateDecision{
		unchanged: blocked, notes: updated, stillBlocked: missing, newlyBlocked: missing,
	})
	policyBlock := GatePreviewDecision{Condition: blocked.Condition, Decision: blocked.Decision}
	evidenceMissing := GatePreviewDecision{Condition: missing.Condition, Decision: missing.Decision}
	exception := GatePreviewDecision{Condition: accepted.Condition, Decision: accepted.Decision,
		ExceptionStartsOn: accepted.ExceptionStartsOn, ExceptionExpiresOn: accepted.ExceptionExpiresOn}
	noDecisions := []GatePreviewDecision{}
	want := []GatePathChange{
		{CurrentRequiredIndex: 2, BlockingTransition: "resolved", Current: []GatePreviewDecision{policyBlock}, Proposed: noDecisions},
		{CurrentRequiredIndex: 3, ProposedRequiredIndex: 3, BlockingTransition: "none",
			Current: []GatePreviewDecision{exception}, Proposed: []GatePreviewDecision{exception}, ExceptionNotesChanged: true},
		{CurrentRequiredIndex: 4, ProposedRequiredIndex: 1, BlockingTransition: "remaining",
			Current: []GatePreviewDecision{policyBlock}, Proposed: []GatePreviewDecision{evidenceMissing}},
		{CurrentRequiredIndex: 5, ProposedRequiredIndex: 4, BlockingTransition: "new",
			Current: noDecisions, Proposed: []GatePreviewDecision{evidenceMissing}},
		{CurrentRequiredIndex: 6, BlockingTransition: "none", Current: noDecisions, Proposed: noDecisions},
		{ProposedRequiredIndex: 5, BlockingTransition: "none", Current: noDecisions, Proposed: noDecisions},
	}
	if got := compareGatePaths(current, proposed, before, after); !reflect.DeepEqual(got, want) {
		t.Fatalf("gate path changes:\n got %+v\nwant %+v", got, want)
	}
}
