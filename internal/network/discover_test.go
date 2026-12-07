package network

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/uknowpro/kubewiser/internal/manifest"
)

func TestDiscoverConfigurationAndSensitiveValues(t *testing.T) {
	const input = "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: endpoints}\ndata: {API_URL: 'https://wrong.example', CACHE_ADDR: 'cache:6379', EXTERNAL_URL: 'https://alice:secret@remote.example/path?token=private'}\n---\napiVersion: apps/v1\nkind: Deployment\nmetadata: {name: client}\nspec:\n  template:\n    spec:\n      containers:\n      - name: app\n        envFrom: [{configMapRef: {name: endpoints}}]\n        env:\n        - {name: API_URL, value: 'https://api.demo.svc.cluster.local'}\n        - {name: BACKUP_URL, valueFrom: {configMapKeyRef: {name: endpoints, key: EXTERNAL_URL}}}\n        - {name: TOKEN_URL, value: 'https://sensitive.example'}\n        - {name: DYNAMIC_URL, value: 'https://$(HOST)'}\n      initContainers:\n      - name: init\n        env: [{name: TASK_ADDR, value: '[2001:db8::1]:8080'}]\n---\napiVersion: v1\nkind: Service\nmetadata: {name: cache}\n"
	set, err := manifest.Decode(context.Background(), []byte(input), "C:/private/demo.yaml")
	if err != nil {
		t.Fatal(err)
	}
	report, err := Discover(context.Background(), set, InputScope{Environment: "before", Namespace: "demo"})
	if err != nil || len(report.Dependencies) != 4 {
		t.Fatalf("discover %+v: %v", report, err)
	}
	encoded, _ := json.Marshal(report)
	for _, secret := range []string{"alice", "secret@", "token=private", "wrong.example", "sensitive.example", "C:/private"} {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("unexpected value %q in report", secret)
		}
	}
	if !strings.Contains(string(encoded), "unresolved_endpoint_value: 1") {
		t.Fatalf("unresolved value missing: %s", encoded)
	}
	if len(report.Unresolved) != 1 || report.Unresolved[0].Workload.ID() != "apps/Deployment/demo/client" ||
		report.Unresolved[0].Evidence.Key != "DYNAMIC_URL" || report.Unresolved[0].Evidence.Container != "app" ||
		report.Unresolved[0].Evidence.File != "demo.yaml" || report.Unresolved[0].Evidence.Line == 0 {
		t.Fatalf("unresolved destination omitted source evidence: %+v", report.Unresolved)
	}
}

func TestUnresolvedDestinationEvidenceLimitAndAmbiguousService(t *testing.T) {
	const input = `
apiVersion: v1
kind: Service
metadata: {name: api, namespace: demo}
---
apiVersion: v1
kind: Service
metadata: {name: api, namespace: demo}
---
apiVersion: v1
kind: Pod
metadata: {name: client, namespace: demo}
spec:
  containers:
  - name: app
    env:
    - {name: A_URL, value: "https://api.demo"}
    - {name: B_URL, value: "https://external.example"}
`
	var yaml strings.Builder
	yaml.WriteString(input)
	for i := range maxUnresolvedDestinations {
		fmt.Fprintf(&yaml, "    - {name: INPUT_%04d_URL, value: unavailable}\n", i)
	}
	ctx := context.Background()
	set, err := manifest.Decode(ctx, []byte(yaml.String()), "demo.yaml")
	if err != nil {
		t.Fatal(err)
	}
	report, err := Discover(ctx, set, InputScope{Namespace: "demo"})
	if err != nil || len(report.Dependencies) != 1 || report.Dependencies[0].Destination.Name != "external.example" ||
		len(report.Unresolved) != maxUnresolvedDestinations || report.Unresolved[0].Evidence.Key != "A_URL" ||
		!slices.Equal(report.Unchecked, []string{"unresolved_destination_details_omitted: 1",
			fmt.Sprintf("unresolved_endpoint_value: %d", maxUnresolvedDestinations+1)}) {
		t.Fatalf("unresolved coverage = %d details, %v summaries, %d resolved (%v)",
			len(report.Unresolved), report.Unchecked, len(report.Dependencies), err)
	}
}

func TestPrefixedImportsRetainEvidenceAndMaskUnknownOverrides(t *testing.T) {
	const input = `apiVersion: v1
kind: ConfigMap
metadata: {name: endpoints}
data: {CACHE_URL: 'https://cache.example', STATUS_URL: 'https://status.example'}
---
apiVersion: v1
kind: Pod
metadata: {name: demo-app}
spec:
  containers:
  - name: client
    envFrom:
    - configMapRef: {name: endpoints}
    - prefix: REGION_
      configMapRef: {name: endpoints}
    - prefix: OVERRIDE_
      configMapRef: {name: endpoints}
    - prefix: OVERRIDE_
      secretRef: {name: secret}
    - prefix: REGION_STATUS_
      configMapRef: {name: missing}
    env:
    - {name: OVERRIDE_CACHE_URL, value: 'https://override.example'}
    - {name: ALT_URL, value: 'https://override.example'}
    - {name: NOTE_URL, value: ordinary-value}
`
	ctx := context.Background()
	set, err := manifest.Decode(ctx, []byte(input), "demo.yaml")
	if err != nil {
		t.Fatal(err)
	}
	report, err := Discover(ctx, set, InputScope{Namespace: "demo"})
	if err != nil || len(report.Dependencies) != 3 {
		t.Fatalf("unexpected inventory: %+v, %v", report, err)
	}
	wanted := map[string][]string{
		"cache.example":    {"CACHE_URL", "REGION_CACHE_URL"},
		"override.example": {"ALT_URL", "OVERRIDE_CACHE_URL"},
		"status.example":   {"STATUS_URL"},
	}
	for _, dep := range report.Dependencies {
		var keys []string
		for _, ev := range dep.Evidence {
			key := ev.EnvironmentKey
			if key == "" {
				key = ev.Key
			}
			keys = append(keys, key)
		}
		if !slices.Equal(keys, wanted[dep.Destination.Name]) || dep.Destination.Port != 443 {
			t.Fatalf("unexpected provenance for %s: %+v", dep.Destination.Name, dep)
		}
		delete(wanted, dep.Destination.Name)
	}
	if len(wanted) != 0 || !slices.Equal(report.Unchecked, []string{"missing_or_ambiguous_config_map: 1", "secret_reference: 1", "unresolved_endpoint_value: 1"}) {
		t.Fatalf("missing dependencies or coverage: %v, %v", wanted, report.Unchecked)
	}
	if len(report.Unresolved) != 3 || report.Unresolved[0].Evidence.Key != "NOTE_URL" ||
		report.Unresolved[1].Evidence.Field != "/spec/containers/0/envFrom/3/secretRef" ||
		report.Unresolved[2].Evidence.Field != "/spec/containers/0/envFrom/4/configMapRef" {
		t.Fatalf("unresolved effective value and import locations: %+v", report.Unresolved)
	}
}
