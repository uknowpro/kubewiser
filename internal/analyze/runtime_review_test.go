package analyze

import (
	"context"
	"testing"
)

func TestRuntimeReviewUsesNodeSpecificCgroupEvidence(t *testing.T) {
	before := decode(t, "apiVersion: v1\nkind: Node\nmetadata: {name: source}\nstatus: {nodeInfo: {operatingSystem: linux, architecture: amd64, containerRuntimeVersion: 'containerd://2.0'}}")
	after := decode(t, "apiVersion: v1\nkind: Node\nmetadata: {name: target}\nstatus: {nodeInfo: {operatingSystem: linux, architecture: amd64, containerRuntimeVersion: 'cri-o://1.37'}}")
	report, err := ReviewRuntime(context.Background(), before, after, RuntimeEvidence{TargetCgroups: []NodeCgroupEvidence{{"target", "v2"}}})
	if err != nil || len(report.Before) != 1 || len(report.After) != 1 ||
		report.Before[0].Runtime != "containerd" || report.Before[0].Cgroup != "unknown" || report.After[0].Runtime != "cri-o" || report.After[0].Cgroup != "v2" {
		t.Fatalf("unexpected review: %+v, %v", report, err)
	}
}
