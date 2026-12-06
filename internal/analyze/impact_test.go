package analyze

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uknowpro/kubewiser/internal/network"
)

func TestImpactReportsChangesWithoutConfigValues(t *testing.T) {
	before := decode(t, "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: config, namespace: demo}\ndata: {KEY: old-value}")
	after := decode(t, `apiVersion: v1
kind: ConfigMap
metadata: {name: config, namespace: demo}
data: {KEY: new-value}
---
apiVersion: v1
kind: Pod
metadata: {name: client, namespace: demo}
spec: {containers: [{name: app, envFrom: [{configMapRef: {name: config}}]}]}
`)
	result, err := ReviewImpact(context.Background(), before, after, "demo", network.Comparison{}, ImpactEvidence{}, NodePoolImpactContext{})
	if err != nil || len(result.Matrix) != 1 || result.Matrix[0].Target != "1 supplied workload links" ||
		result.Matrix[0].Resource != "config/demo/config" {
		t.Fatalf("unexpected impact: %+v %v", result, err)
	}
}

func TestImpactSavedTerraformDoesNotExposeValues(t *testing.T) {
	set := decode(t, "apiVersion: v1\nkind: Service\nmetadata: {name: api, namespace: demo}")
	file := filepath.Join(t.TempDir(), "plan.json")
	const payload = `{"format_version":"1.2","resource_changes":[{"address":"kubernetes_service_v1.api","mode":"managed","type":"kubernetes_service_v1","change":{"actions":["update"],"after":{"secret":"example-private-value"}}}]}`
	if err := os.WriteFile(file, []byte(payload), 0600); err != nil {
		t.Fatal(err)
	}
	result, err := ReviewImpact(context.Background(), set, set, "demo", network.Comparison{}, ImpactEvidence{
		TerraformPlan: file, Services: []TerraformServiceMapping{{"kubernetes_service_v1.api", "demo/api"}},
	}, NodePoolImpactContext{})
	if err != nil || len(result.Matrix) != 1 || !strings.Contains(result.Matrix[0].Evidence, "update") ||
		strings.Contains(result.Matrix[0].Evidence, "example-private-value") {
		t.Fatalf("impact report: %+v, %v", result, err)
	}
}

func TestSelectorImpactTracksBackendAndClientWorkloads(t *testing.T) {
	const manifest = `apiVersion: v1
kind: Pod
metadata: {name: demo-app, namespace: demo}
spec:
  containers:
  - name: app
    image: example.invalid/demo:1
    env: [{name: API_URL, value: "http://internal-api:80"}]
---
apiVersion: v1
kind: Pod
metadata: {name: stable-api, namespace: demo, labels: {track: stable}}
spec: {containers: [{name: api, image: example.invalid/api:1}]}
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: canary-api, namespace: demo}
spec:
  template:
    metadata: {labels: {track: canary}}
    spec: {containers: [{name: api, image: example.invalid/api:2}]}
---
apiVersion: v1
kind: Service
metadata: {name: internal-api, namespace: demo}
spec: {selector: {track: SELECTOR}, ports: [{port: 80}]}
`
	ctx := context.Background()
	before := decode(t, strings.ReplaceAll(manifest, "SELECTOR", "stable"))
	after := decode(t, strings.ReplaceAll(manifest, "SELECTOR", "canary"))
	options := network.InputScope{Namespace: "demo", PoliciesKnown: true}
	comparison, err := network.CompareEnvironments(ctx,
		network.EnvironmentInput{Set: before, Scope: options}, network.EnvironmentInput{Set: after, Scope: options}, network.CompareOptions{})
	if err != nil {
		t.Fatal(err)
	}
	result, err := ReviewImpact(ctx, before, after, "demo", comparison, ImpactEvidence{}, NodePoolImpactContext{})
	if err != nil || len(result.ServiceSelectors) != 1 || len(result.Matrix) != 1 {
		t.Fatalf("selector impact %+v, %v", result, err)
	}
	impact := result.ServiceSelectors[0]
	if impact.Service != "demo/internal-api" || impact.ComparisonStatus != "supplied_matches_compared" ||
		len(impact.Clients) != 1 || impact.Clients[0] != "/Pod/demo/demo-app" ||
		len(impact.Added) != 1 || !strings.HasSuffix(impact.Added[0], "/canary-api") ||
		len(impact.Removed) != 1 || impact.Removed[0] != "demo/stable-api" ||
		len(impact.After.Candidates) != 1 || !impact.After.Candidates[0].UsesTemplate ||
		!strings.Contains(result.Matrix[0].Evidence, "1 added, 1 removed") {
		t.Fatalf("selector impact = %+v", impact)
	}
}
