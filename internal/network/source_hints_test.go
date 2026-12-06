package network

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uknowpro/kubewiser/internal/manifest"
)

func TestLiteralGoSourceHintsUseDeclaredWorkload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "main.go")
	contents := "package app\nimport web \"net/http\"\nfunc send(url string) { web.Get(url); web.Get(\"https://example.org/path\") }"
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	set, err := manifest.Decode(ctx, []byte("apiVersion: v1\nkind: Pod\nmetadata: {name: demo, namespace: example}"), "demo.yaml")
	if err != nil {
		t.Fatal(err)
	}
	report, err := Inspect(ctx, EnvironmentInput{Set: set, SourceCode: &GoSourceInput{Path: path, WorkloadID: "/Pod/example/demo"}})
	if err != nil || len(report.Dependencies) != 1 || report.Dependencies[0].Destination.Name != "example.org" ||
		report.Dependencies[0].Evidence[0].Line != 3 || len(report.Unchecked) != 1 {
		t.Fatalf("source hints %+v: %v", report, err)
	}
}

func TestGoEnvironmentHintsBindDeclaredConfigMapAndContainer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.go")
	const source = `package app
import h "net/http"
import env "os"
func send() {
	address := env.Getenv("APP_TARGET")
	h.Get(address)
	h.Get(env.Getenv("MASKED_TARGET"))
	mutable := env.Getenv("REASSIGNED")
	mutable = "https://other.invalid"
	h.Get(mutable)
}
`
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APP_TARGET", "https://host-env.example")
	const resources = `apiVersion: v1
kind: ConfigMap
metadata: {name: endpoints, namespace: example}
data:
  value: https://declared.example/path?ignored=raw-config-token
  MASKED_TARGET: https://masked.example
---
apiVersion: v1
kind: Pod
metadata: {name: demo, namespace: example}
spec:
  containers:
  - name: client
    image: example.invalid/demo:1
    envFrom:
    - configMapRef: {name: endpoints}
    - secretRef: {name: overrides}
    env:
    - name: APP_TARGET
      valueFrom: {configMapKeyRef: {name: endpoints, key: value}}
    - name: REASSIGNED
      value: https://initial.example
  - name: sibling
    image: example.invalid/demo:1
    env:
    - name: APP_TARGET
      value: https://sibling.example
`
	ctx := context.Background()
	set, err := manifest.Decode(ctx, []byte(resources), "demo.yaml")
	if err != nil {
		t.Fatal(err)
	}
	opts := &GoSourceInput{Path: path, WorkloadID: "/Pod/example/demo"}
	unbound, err := Inspect(ctx, EnvironmentInput{Set: set, SourceCode: opts})
	if err != nil || len(unbound.Dependencies) != 0 {
		t.Fatalf("multi-container lookup without binding should be unresolved: %+v, %v", unbound, err)
	}
	opts.Container = "client"
	bound, err := Inspect(ctx, EnvironmentInput{Set: set, SourceCode: opts})
	if err != nil || len(bound.Dependencies) != 1 || bound.Dependencies[0].Destination.Name != "declared.example" {
		t.Fatalf("bound dependency: %+v, %v", bound, err)
	}
	evidence := bound.Dependencies[0].Evidence
	if len(evidence) != 2 || evidence[0].Kind != "config_map_key" || evidence[0].Key != "value" ||
		evidence[1].Kind != "go_http_environment" || evidence[1].Key != "APP_TARGET" || evidence[1].Container != "client" {
		t.Fatalf("want ConfigMap and source locations, got %+v", evidence)
	}
	jsonReport, err := json.Marshal(bound)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"raw-config-token", "masked.example", "initial.example", "host-env.example", "sibling.example"} {
		if strings.Contains(string(jsonReport), value) {
			t.Errorf("unresolved or raw input leaked: %s", value)
		}
	}
}
