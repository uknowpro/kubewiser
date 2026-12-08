package reviewbundle

import (
	"testing"

	"github.com/uknowpro/kubewiser/internal/network"
)

func TestCompareBlockingPaths(t *testing.T) {
	path := func(name string) network.DependencyRef {
		return network.DependencyRef{Destination: network.Endpoint{Name: name}}
	}
	still, resolved, added, excepted := path("still"), path("resolved"), path("added"), path("excepted")
	base := network.Comparison{
		Rows: []network.ComparedPath{{RequiredPaths: []network.DependencyRef{still}}, {RequiredPaths: []network.DependencyRef{resolved}}},
		Gate: &network.GateReport{Decisions: []network.GateDecision{
			{Row: 1, Decision: "blocking"},
			{Row: 1, Decision: "expired_exception"},
			{Row: 2, Decision: "blocking"},
		}},
	}
	candidate := network.Comparison{
		Rows: []network.ComparedPath{
			{RequiredPaths: []network.DependencyRef{added}},
			{RequiredPaths: []network.DependencyRef{excepted}},
			{RequiredPaths: []network.DependencyRef{still}},
		},
		Gate: &network.GateReport{Decisions: []network.GateDecision{
			{Row: 1, Decision: "blocking"},
			{Row: 2, Decision: "accepted_exception"},
			{Row: 3, Decision: "expired_exception"},
		}},
	}
	if got := compareBlockingPaths(base, candidate); got != (blockingPathChanges{new: 1, remaining: 1, resolved: 1}) {
		t.Fatalf("unexpected required path counts: %+v", got)
	}
}

func TestReviewPathChangesKeepsPolicyOrderAndLimitsRows(t *testing.T) {
	path := func(name string) network.DependencyRef {
		return network.DependencyRef{Destination: network.Endpoint{Name: name}}
	}
	unchanged, remains, cleared, fresh := path("unchanged"), path("remains"), path("cleared"), path("fresh")
	required := []network.DependencyRef{unchanged, remains, cleared, fresh}
	before, after := []int{1, 5, 2, 6}, []int{2, 6, 7, 3}
	old := map[network.DependencyRef]bool{remains: true, cleared: true}
	new := map[network.DependencyRef]bool{remains: true, fresh: true}
	got := reviewPathChanges(required, before, after, old, new, 2)
	if len(got) != 2 || got[0] != (PathChange{PolicyPath: 2, BeforeRow: 5, AfterRow: 6, State: "remaining"}) ||
		got[1] != (PathChange{PolicyPath: 3, BeforeRow: 2, AfterRow: 7, State: "resolved"}) {
		t.Fatalf("unexpected bounded path changes: %+v", got)
	}
	if rows := reviewPathChanges(required, nil, after, old, new, 2); len(rows) != 0 {
		t.Fatalf("summary invented row locations without a complete index: %+v", rows)
	}
}
