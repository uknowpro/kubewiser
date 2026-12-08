package reviewbundle

import (
	"reflect"
	"testing"

	"github.com/uknowpro/kubewiser/internal/network"
)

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
