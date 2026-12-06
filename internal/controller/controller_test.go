package controller

import (
	"context"
	"testing"

	"github.com/uknowpro/kubewiser/internal/network"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestConfigMapInputUsesSharedEvaluator(t *testing.T) {
	const demo = "apiVersion: v1\nkind: Pod\nmetadata: {name: demo-app}\nspec: {containers: [{name: app, env: [{name: API_URL, value: 'https://external.example'}]}]}"
	cm := &unstructured.Unstructured{Object: map[string]any{"data": map[string]any{"manifest.yaml": demo, "flows.jsonl": ""}}}
	ctx := context.Background()
	in, err := configMapInput(ctx, "current", "example", cm, true)
	if err != nil {
		t.Fatal(err)
	}
	report, err := network.Inspect(ctx, in)
	if err != nil || !report.Scope.FlowSupplied || len(report.Dependencies) != 1 || report.Dependencies[0].Workload.Namespace != "example" {
		t.Fatalf("report %+v: %v", report, err)
	}
}
