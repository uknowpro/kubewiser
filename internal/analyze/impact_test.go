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
	result, err := ReviewImpact(context.Background(), before, after, "demo", network.Comparison{}, ImpactEvidence{})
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
	})
	if err != nil || len(result.Matrix) != 1 || !strings.Contains(result.Matrix[0].Evidence, "update") ||
		strings.Contains(result.Matrix[0].Evidence, "example-private-value") {
		t.Fatalf("impact report: %+v, %v", result, err)
	}
}
