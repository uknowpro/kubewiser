package analyze

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRuntimeReviewUsesNodeSpecificCgroupEvidence(t *testing.T) {
	before := decode(t, "apiVersion: v1\nkind: Node\nmetadata: {name: source}\nstatus: {nodeInfo: {operatingSystem: linux, architecture: amd64, containerRuntimeVersion: 'containerd://2.0'}}")
	after := decode(t, "apiVersion: v1\nkind: Node\nmetadata: {name: target}\nstatus: {nodeInfo: {operatingSystem: linux, architecture: amd64, containerRuntimeVersion: 'cri-o://1.37'}}")
	report, err := ReviewRuntime(context.Background(), before, after, RuntimeEvidence{TargetCgroups: []NodeCgroupEvidence{{"target", "v2"}}}, nil)
	if err != nil || len(report.Before) != 1 || len(report.After) != 1 ||
		report.Before[0].Runtime != "containerd" || report.Before[0].Cgroup != "unknown" || report.After[0].Runtime != "cri-o" || report.After[0].Cgroup != "v2" {
		t.Fatalf("unexpected review: %+v, %v", report, err)
	}
}

func TestRuntimeImageEvidenceDistinguishesTagAndDigest(t *testing.T) {
	const index = `{"schemaVersion":2,"manifests":[{"platform":{"os":"linux","architecture":"arm64"}}]}`
	const tag = "example.invalid/demo:1"
	matching := fmt.Sprintf("example.invalid/demo@sha256:%x", sha256.Sum256([]byte(index)))
	different := "example.invalid/demo@sha256:" + strings.Repeat("0", 64)
	for _, example := range []struct{ image, requirement, message string }{
		{tag, "conditional", "tag-only evidence is not immutable"},
		{matching, "conditional", "supplied index advertises the requested platform"},
		{different, "required", "index bytes do not match the referenced image digest"},
	} {
		set := decode(t, fmt.Sprintf("apiVersion: v1\nkind: Pod\nmetadata: {name: client}\nspec: {containers: [{name: client, image: '%s'}]}\n", example.image))
		report, err := ReviewRuntime(context.Background(), set, set, RuntimeEvidence{
			TargetPlatform: &Platform{OS: "linux", Architecture: "arm64"}, Images: []ImageEvidence{{Image: example.image, Index: []byte(index)}},
		}, nil)
		if err != nil || len(report.Actions) != 1 || report.Actions[0].Requirement != example.requirement || !strings.Contains(report.Actions[0].Message, example.message) {
			t.Fatalf("unexpected %s evidence: %+v, %v", example.image, report.Actions, err)
		}
	}
}

func TestDockerfileRuntimeBindingShowsCandidateBoundAndMissingPlacement(t *testing.T) {
	const fixture = `apiVersion: v1
kind: Node
metadata: {name: worker, labels: {tier: compute}}
---
apiVersion: v1
kind: Node
metadata: {name: second-worker, labels: {tier: compute}}
---
apiVersion: v1
kind: Pod
metadata: {name: bound, namespace: demo}
spec: {nodeName: worker, containers: [{name: app, image: 'example.invalid/demo:1'}]}
---
apiVersion: v1
kind: Pod
metadata: {name: candidate, namespace: demo}
spec: {nodeSelector: {tier: compute}, containers: [{name: app, image: 'example.invalid/demo:1'}]}
---
apiVersion: v1
kind: Pod
metadata: {name: missing, namespace: demo}
spec: {nodeSelector: {tier: unavailable}, containers: [{name: app, image: 'example.invalid/demo:1'}]}
`
	set := decode(t, fixture)
	file := filepath.Join(t.TempDir(), "Dockerfile")
	if err := os.WriteFile(file, []byte("FROM eclipse-temurin:17-jre AS runtime\n"), 0600); err != nil {
		t.Fatal(err)
	}
	report, err := ReviewRuntime(context.Background(), set, set, RuntimeEvidence{
		Dockerfiles:   []ImageDockerfile{{"example.invalid/demo:1", file, "runtime"}},
		TargetCgroups: []NodeCgroupEvidence{{"worker", "v2"}},
	}, []CgroupPool{{Name: "compute-pool", NodeSelector: map[string]string{"tier": "compute"}}})
	if err != nil || len(report.DockerfileBindings) != 3 {
		t.Fatalf("expected three bindings: %+v, %v", report, err)
	}
	bound, candidate, missing := report.DockerfileBindings[0], report.DockerfileBindings[1], report.DockerfileBindings[2]
	if bound.Workload != "v1/Pod/demo/bound" || len(bound.Placements) != 1 || bound.Placements[0].Kind != "supplied_node_binding" ||
		bound.Placements[0].Pool != "compute-pool" || !slices.Equal(bound.Placements[0].CgroupModes, []string{"v2"}) {
		t.Fatalf("bad bound workload evidence: %+v", bound)
	}
	if candidate.Workload != "v1/Pod/demo/candidate" || len(candidate.Placements) != 1 || candidate.Placements[0].Kind != "candidate" ||
		!slices.Equal(candidate.Placements[0].CgroupModes, []string{"unknown", "v2"}) || len(candidate.Placements[0].Nodes) != 2 {
		t.Fatalf("bad candidate workload evidence: %+v", candidate)
	}
	if missing.Workload != "v1/Pod/demo/missing" || len(missing.Placements) != 0 {
		t.Fatalf("missing Node match should remain unresolved: %+v", missing)
	}
}
