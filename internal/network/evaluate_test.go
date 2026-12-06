package network

import (
	"context"
	"testing"

	"github.com/uknowpro/kubewiser/internal/manifest"
)

func TestPolicyEvaluationCompletenessAndBackends(t *testing.T) {
	const yaml = `
apiVersion: v1
kind: Pod
metadata: {name: client, namespace: demo}
spec: {containers: [{name: app, env: [{name: API_URL, value: 'http://api:80'}]}]}
---
apiVersion: v1
kind: Pod
metadata: {name: allowed, namespace: demo, labels: {app: api}}
spec: {containers: [{name: app, ports: [{name: http, containerPort: 8080}]}]}
---
apiVersion: v1
kind: Pod
metadata: {name: denied, namespace: demo, labels: {app: api, isolation: enabled}}
spec: {containers: [{name: app, ports: [{name: http, containerPort: 8080}]}]}
---
apiVersion: v1
kind: Service
metadata: {name: api, namespace: demo}
spec: {selector: {app: api}, ports: [{port: 80, targetPort: http}]}
---
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata: {name: isolate, namespace: demo}
spec: {podSelector: {matchLabels: {isolation: enabled}}, policyTypes: [Ingress]}
`
	ctx := context.Background()
	set, err := manifest.Decode(ctx, []byte(yaml), "matrix.yaml")
	if err != nil || len(set.Issues) != 0 {
		t.Fatalf("decode: %v, %v", err, set.Issues)
	}
	for _, tt := range []struct {
		complete bool
		want     string
	}{{true, PolicyMixed}, {false, PolicyUnknown}} {
		discovery, err := Discover(ctx, set, InputScope{PoliciesKnown: tt.complete})
		if err != nil {
			t.Fatal(err)
		}
		result, err := Evaluate(ctx, set, discovery)
		if err != nil || len(result.Dependencies) != 1 {
			t.Fatalf("evaluate %+v: %v", result, err)
		}
		policy := result.Dependencies[0].Policy
		if policy.Result != tt.want || len(policy.Backends) != 2 || policy.Backends[0].Port != 8080 || len(policy.Backends[1].Policies) != 1 {
			t.Fatalf("policy: %+v", policy)
		}
	}
}
