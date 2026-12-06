package network

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/uknowpro/kubewiser/internal/manifest"
)

func TestAttachObservationsUsesOwnerAndServicePort(t *testing.T) {
	const source = `
apiVersion: apps/v1
kind: Deployment
metadata: {name: demo, namespace: team, uid: demo-id}
spec:
  template:
    spec:
      containers: [{name: app, env: [{name: API_URL, value: 'http://api:80'}]}]
---
apiVersion: v1
kind: Pod
metadata:
  name: client
  namespace: team
  ownerReferences: [{apiVersion: apps/v1, kind: Deployment, name: demo, uid: demo-id, controller: true}]
---
apiVersion: v1
kind: Pod
metadata: {name: server, namespace: team, labels: {app: api}}
spec:
  containers: [{name: app, ports: [{name: http, containerPort: 8080}]}]
---
apiVersion: v1
kind: Service
metadata: {name: api, namespace: team}
spec:
  selector: {app: api}
  ports: [{port: 80, targetPort: http}]
`
	const flow = `{"flow":{"time":"2026-11-20T01:00:00Z","source":{"namespace":"team","pod_name":"client"},"destination":{"namespace":"team","pod_name":"server"},"verdict":"FORWARDED","l4":{"TCP":{"destination_port":8080}}}}
{"flow":{"is_reply":true,"source":{"namespace":"team","pod_name":"server"},"destination":{"namespace":"team","pod_name":"client"},"verdict":"FORWARDED","l4":{"TCP":{"destination_port":50000}}}}`
	ctx := context.Background()
	set, err := manifest.Decode(ctx, []byte(source), "demo.yaml")
	if err != nil || len(set.Issues) > 0 {
		t.Fatalf("decode: %v, %v", err, set.Issues)
	}
	report, err := Discover(ctx, set, InputScope{Environment: "before", Namespace: "team"})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "flows.jsonl")
	if err := os.WriteFile(path, []byte(flow), 0600); err != nil {
		t.Fatal(err)
	}
	if err := AttachObservations(ctx, &report, set, path); err != nil {
		t.Fatal(err)
	}
	if len(report.Dependencies) != 1 || len(report.Dependencies[0].Observations) != 1 || report.Scope.LastObserved != "2026-11-20T01:00:00Z" {
		t.Fatalf("unexpected report: %+v", report)
	}
}
