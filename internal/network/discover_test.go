package network

import (
	"context"
	"encoding/json"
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
}
