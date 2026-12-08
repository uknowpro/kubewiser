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
