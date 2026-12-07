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
{"time":"2026-11-20T02:05:00+01:00","source":{"namespace":"team","pod_name":"client"},"destination":{"namespace":"team","pod_name":"server"},"verdict":"FORWARDED","l4":{"TCP":{"destination_port":8080}}}
{"is_reply":false,"source":{"namespace":"team","pod_name":"client"},"IP":{"destination":"192.0.2.2"},"verdict":"FORWARDED","l4":{"UDP":{"destination_port":53}}}
{"is_reply":false,"source":{"namespace":"team","pod_name":"unavailable"},"IP":{"destination":"192.0.2.2"},"verdict":"DROPPED","l4":{"UDP":{"destination_port":53}}}
{"flow":{"is_reply":true,"source":{"namespace":"team","pod_name":"server"},"destination":{"namespace":"team","pod_name":"client"},"verdict":"FORWARDED","l4":{"TCP":{"destination_port":50000}}}}
{"reply":true,"source":{"namespace":"team","pod_name":"server"},"destination":{"namespace":"team","pod_name":"client"},"verdict":"FORWARDED","l4":{"TCP":{"destination_port":50000}}}`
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
	if len(report.Dependencies) != 2 || report.UnassignedFlows != 1 || report.Scope.FirstObserved != "2026-11-20T01:00:00Z" ||
		report.Scope.LastObserved != "2026-11-20T01:05:00Z" {
		t.Fatalf("unexpected report: %+v", report)
	}
	observed, declared := report.Dependencies[0], report.Dependencies[1]
	if observed.Destination.Kind != IPEndpoint || observed.Destination.Protocol != "UDP" || len(observed.Evidence) != 0 || len(observed.Observations) != 1 ||
		declared.Destination.Kind != ServiceEndpoint || len(declared.Observations) != 1 || declared.Observations[0].Count != 2 ||
		declared.Observations[0].First != "2026-11-20T01:00:00Z" || declared.Observations[0].Last != "2026-11-20T01:05:00Z" {
		t.Fatalf("unexpected endpoint groups: %+v %+v", observed, declared)
	}
	if len(report.Unchecked) != 1 || report.Unchecked[0] != "flow_direction_unknown: 2" {
		t.Fatalf("direction coverage not reported: %v", report.Unchecked)
	}
}
