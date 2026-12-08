package reviewbundle

import (
	"slices"
	"testing"

	"github.com/uknowpro/kubewiser/internal/network"
)

func TestPolicyPathRowsUseGateOrder(t *testing.T) {
	first := network.DependencyRef{Destination: network.Endpoint{Name: "first"}}
	second := network.DependencyRef{Destination: network.Endpoint{Name: "second"}}
	gate := []network.DependencyRef{first, second}
	rows := []network.ComparedPath{
		{Required: true, RequiredPaths: []network.DependencyRef{second}},
		{},
		{Required: true, RequiredPaths: []network.DependencyRef{first}},
	}
	if indexes := policyPathRows(gate, rows); !slices.Equal(indexes, []int{3, 1}) {
		t.Fatalf("path map followed report order: %v", indexes)
	}
}
