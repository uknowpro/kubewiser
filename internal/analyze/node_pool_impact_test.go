package analyze

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/uknowpro/kubewiser/internal/network"
)

func TestChangedNodePoolLinksPlacementCgroupAndSelectedPDB(t *testing.T) {
	const base = `apiVersion: v1
kind: Node
metadata: {name: node-blue, labels: {agentpool: blue}}
status: {nodeInfo: {kernelVersion: KERNEL}}
---
apiVersion: v1
kind: Node
metadata: {name: node-green, labels: {agentpool: green}}
status: {nodeInfo: {kernelVersion: "5.15"}}
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: checkout, namespace: demo}
spec:
  replicas: 2
  template:
    metadata: {labels: {app: checkout}}
    spec: {nodeSelector: {agentpool: blue}, containers: [{name: app, image: example.invalid/app:1}]}
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: other, namespace: demo}
spec:
  replicas: 2
  template:
    metadata: {labels: {app: other}}
    spec: {nodeSelector: {agentpool: green}, containers: [{name: app, image: example.invalid/app:1}]}
---
apiVersion: policy/v1
kind: PodDisruptionBudget
metadata: {name: checkout-budget, namespace: demo}
spec: {maxUnavailable: 0, selector: {matchLabels: {app: checkout}}}
---
apiVersion: policy/v1
kind: PodDisruptionBudget
metadata: {name: other-budget, namespace: demo}
spec: {maxUnavailable: 0, selector: {matchLabels: {app: other}}}
`
	before := decode(t, strings.ReplaceAll(base, "KERNEL", "\"5.15\""))
	after := decode(t, strings.ReplaceAll(base, "KERNEL", "\"6.12\""))
	pools := NodePoolImpactContext{Cgroups: &CgroupReport{Pools: []CgroupComparison{{Pool: "blue", Current: "v1", Target: "v2", Status: "mode_change"}}}}
	report, err := ReviewImpact(context.Background(), before, after, "demo", network.Comparison{}, ImpactEvidence{}, pools)
	if err != nil || len(report.NodePools) != 1 {
		t.Fatalf("report = %+v, %v", report, err)
	}
	pool := report.NodePools[0]
	if pool.Pool != "blue" || pool.Cgroup == nil || pool.Cgroup.Target != "v2" ||
		!reflect.DeepEqual(pool.Changes, []string{"cgroup_mode_change", "supplied_node_inventory_changed"}) || len(pool.Paths) != 1 {
		t.Fatalf("pool = %+v", pool)
	}
	path := pool.Paths[0]
	if !strings.Contains(path.Workload, "/checkout") || len(path.CurrentPlacement) != 1 || len(path.TargetPlacement) != 1 ||
		len(path.CurrentDrain) != 1 || len(path.TargetDrain) != 1 || !strings.Contains(path.TargetDrain[0].Resource, "/checkout-budget") ||
		path.TargetDrain[0].Status != "action_required" || report.Matrix[0].Status != "action_required" {
		t.Fatalf("path = %+v, matrix = %+v", path, report.Matrix)
	}
}

func TestDeclaredNodePoolChangeWithNoNodesReportsInputGap(t *testing.T) {
	set := decode(t, "apiVersion: v1\nkind: Pod\nmetadata: {name: demo, namespace: demo}")
	report, err := ReviewImpact(context.Background(), set, set, "demo", network.Comparison{}, ImpactEvidence{NodePools: []string{"blue"}}, NodePoolImpactContext{})
	if err != nil || len(report.NodePools) != 1 || len(report.NodePools[0].Paths) != 0 || report.Matrix[0].Status != "input_missing" {
		t.Fatalf("report = %+v, %v", report, err)
	}
}
