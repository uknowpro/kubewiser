package network

import (
	"context"
	"fmt"
	"slices"
	"strings"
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

func TestExternalEgressUsesSuppliedIPAndPortEvidence(t *testing.T) {
	const app = `apiVersion: v1
kind: Pod
metadata: {name: client, namespace: demo}
spec:
  containers: [{name: app, env: [{name: API_URL, value: "DESTINATION"}]}]
`
	const policy = `---
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata: {name: selective, namespace: demo}
spec:
  podSelector: {}
  policyTypes: [Egress]
`
	const rules = `  egress:
  - to: [{ipBlock: {cidr: 192.0.2.0/24, except: [192.0.2.64/26]}}]
    ports: [{port: 443, endPort: 445}]
`
	const additional = `---
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata: {name: additional, namespace: demo}
spec:
  podSelector: {}
  policyTypes: [Egress]
  egress:
  - to: [{ipBlock: {cidr: 192.0.2.66/32}}]
`
	const clusterService = `---
apiVersion: v1
kind: Service
metadata: {name: api, namespace: demo}
spec: {clusterIP: 192.0.2.42, ports: [{port: 443}]}
`
	for _, tc := range []struct {
		name, destination, resources, result, egress, issue string
		complete                                            bool
	}{
		{"CIDR with port range", "https://192.0.2.42:444", policy + rules, PolicyAllowed, PolicyAllowed, "", true},
		{"CIDR exception", "https://192.0.2.66", policy + rules, PolicyDenied, PolicyDenied, "", true},
		{"additive policies", "https://192.0.2.66", policy + rules + additional, PolicyAllowed, PolicyAllowed, "", true},
		{"outside port range", "https://192.0.2.42:446", policy + rules, PolicyDenied, PolicyDenied, "", true},
		{"outside protocol", "udp://192.0.2.42:443", policy + rules, PolicyDenied, PolicyDenied, "", true},
		{"hostname with CIDR allow", "https://api.example", policy + rules, PolicyUnknown, PolicyUnknown, "external_egress_destination_or_port_unresolved", true},
		{"hostname port denied regardless of DNS", "https://api.example:8443", policy + rules, PolicyDenied, PolicyDenied, "", true},
		{"unrestricted hostname egress", "https://api.example", policy + "  egress: [{ports: [{protocol: TCP}]}]\n", PolicyUnknown, PolicyAllowed, "", true},
		{"unresolved port name", "https://192.0.2.42", policy + "  egress: [{ports: [{port: https}]}]\n", PolicyUnknown, PolicyUnknown, "external_egress_destination_or_port_unresolved", true},
		{"unresolved selector peer", "https://192.0.2.42", policy + "  egress: [{to: [{podSelector: {}}]}]\n", PolicyUnknown, PolicyUnknown, "external_egress_destination_or_port_unresolved", true},
		{"outside snapshot", "https://192.0.2.66", policy + rules, PolicyUnknown, PolicyDenied, "policy_inventory_incomplete", false},
		{"literal cluster address", "https://192.0.2.42", policy + rules + clusterService, PolicyUnknown, "", "literal_ip_matches_supplied_cluster_address", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			set, err := manifest.Decode(ctx, []byte(strings.ReplaceAll(app, "DESTINATION", tc.destination)+tc.resources), "egress.yaml")
			if err != nil || len(set.Issues) != 0 {
				t.Fatalf("decode: %v %v", err, set.Issues)
			}
			report, err := Inspect(ctx, EnvironmentInput{Set: set, Scope: InputScope{Namespace: "demo", PoliciesKnown: tc.complete}})
			if err != nil || len(report.Dependencies) != 1 || report.Dependencies[0].Policy.Result != tc.result {
				t.Fatalf("egress review: %+v %v", report, err)
			}
			assessment := report.Dependencies[0].Policy
			issues := slices.Clone(assessment.Issues)
			if tc.egress != "" {
				if len(assessment.Backends) != 1 || assessment.Backends[0].Scope != PolicySourceEgress || assessment.Backends[0].Egress != tc.egress ||
					assessment.Backends[0].Ingress != PolicyUnknown || !slices.Contains(assessment.Backends[0].Policies, "demo/selective") {
					t.Fatalf("egress evidence: %+v", assessment)
				}
				issues = append(issues, assessment.Backends[0].Issues...)
				dep := report.Dependencies[0]
				comparison := Comparison{Rows: []ComparedPath{{After: &dep}}}
				RedactExternalAddresses(&comparison)
				redacted := comparison.Rows[0].After
				if redacted.Destination.Name != "[redacted]" || redacted.Policy.Backends[0].Backend != "[redacted]" ||
					dep.Policy.Backends[0].Backend != dep.Destination.Name {
					t.Fatalf("redaction omitted external egress evidence: %+v", redacted)
				}
			} else if len(assessment.Backends) != 0 {
				t.Fatalf("cluster address was evaluated as external: %+v", assessment)
			}
			if tc.issue != "" && !slices.Contains(issues, tc.issue) {
				t.Fatalf("missing issue %s: %v", tc.issue, issues)
			}
		})
	}
}

func TestLimitedPolicyEvaluationPreservesBackendEvidence(t *testing.T) {
	const fixture = `
apiVersion: v1
kind: Pod
metadata: {name: client, namespace: demo}
spec: {containers: [{name: app, env: [{name: API_URL, value: 'http://api:80'}]}]}
---
apiVersion: v1
kind: Pod
metadata: {name: backend-z, namespace: demo, labels: {app: api}}
spec: {containers: [{name: app}]}
---
apiVersion: v1
kind: Pod
metadata: {name: backend-a, namespace: demo, labels: {app: api}}
spec: {containers: [{name: app}]}
---
apiVersion: v1
kind: Service
metadata: {name: api, namespace: demo}
spec: {selector: {app: api}, ports: [{port: 80}]}
`
	ctx := context.Background()
	set, err := manifest.Decode(ctx, []byte(fixture), "backend.yaml")
	if err != nil || len(set.Issues) != 0 {
		t.Fatalf("decode: %v, %v", err, set.Issues)
	}
	discovery, err := Discover(ctx, set, InputScope{PoliciesKnown: true})
	if err != nil || len(discovery.Dependencies) != 1 {
		t.Fatalf("discover: %+v, %v", discovery, err)
	}
	other := discovery.Dependencies[0]
	other.Destination.Port = 81
	discovery.Dependencies = append(discovery.Dependencies, other)
	for range 12 {
		result, err := evaluatePolicies(ctx, set, discovery, 4)
		if err != nil || result.Scope.PolicyCoverage == nil {
			t.Fatalf("missing coverage: %+v, %v", result, err)
		}
		want := PolicyEvaluationCoverage{TotalPaths: 2, LimitedPaths: 2, PathsWithBackendResults: 1, AssessedBackendPairs: 1, WorkBudgetUsed: 4, WorkBudgetLimit: 4}
		if *result.Scope.PolicyCoverage != want || len(result.Dependencies) != 2 {
			t.Fatalf("coverage: %+v", result.Scope.PolicyCoverage)
		}
		partial, skipped := result.Dependencies[0].Policy, result.Dependencies[1].Policy
		if partial.Result != PolicyUnknown || partial.CandidatePairs != 2 || len(partial.Backends) != 1 ||
			partial.Backends[0].Backend != "demo/backend-a" || partial.Backends[0].Result != PolicyAllowed || !slices.Contains(partial.Issues, policyEvaluationLimit) {
			t.Fatalf("unstable or missing partial backend results: %+v", partial)
		}
		if skipped.Result != PolicyUnknown || skipped.CandidatePairs != 0 || len(skipped.Backends) != 0 || !slices.Contains(skipped.Issues, backendSelectionLimit) {
			t.Fatalf("skipped selection should have unknown candidates: %+v", skipped)
		}
	}
	var extra strings.Builder
	for n := range 199 {
		fmt.Fprintf(&extra, "---\napiVersion: v1\nkind: Pod\nmetadata: {name: extra-%d, namespace: demo, labels: {app: api}}\nspec: {containers: [{name: app}]}\n", n)
	}
	set, err = manifest.Decode(ctx, []byte(fixture+extra.String()), "oversized.yaml")
	if err != nil || len(set.Issues) != 0 {
		t.Fatalf("decode with many backends: %v, %v", err, set.Issues)
	}
	result, err := Evaluate(ctx, set, discovery)
	if err != nil || result.Scope.PolicyCoverage == nil || result.Scope.PolicyCoverage.LimitedPaths != 2 || result.Scope.PolicyCoverage.AssessedBackendPairs != 0 {
		t.Fatalf("missing combination-limit coverage: %+v, %v", result.Scope.PolicyCoverage, err)
	}
	if policy := result.Dependencies[0].Policy; policy.CandidatePairs != 201 || policy.Result != PolicyUnknown || !slices.Contains(policy.Issues, pathCombinationLimit) {
		t.Fatalf("combination limit lost the full candidate count: %+v", policy)
	}
}

func TestPolicyEvidenceIdentifiesMissingNamespacesAndHostNetwork(t *testing.T) {
	const fixture = `
apiVersion: v1
kind: Pod
metadata: {name: client, namespace: frontend, labels: {role: client}}
spec: {containers: [{name: client, env: [{name: API_URL, value: 'http://api.backend.svc:80'}]}]}
---
apiVersion: v1
kind: Pod
metadata: {name: server, namespace: backend, labels: {role: server}}
spec: {containers: [{name: backend}]}
---
apiVersion: v1
kind: Service
metadata: {name: api, namespace: backend}
spec: {selector: {role: server}, ports: [{port: 80}]}
---
apiVersion: v1
kind: Namespace
metadata: {name: backend, labels: {team: data}}
---
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata: {name: from-app, namespace: backend}
spec:
  podSelector: {matchLabels: {role: server}}
  ingress:
  - from:
    - namespaceSelector: {matchLabels: {team: app}}
      podSelector: {matchLabels: {role: client}}
    ports: [{port: 80}]
---
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata: {name: to-data, namespace: frontend}
spec:
  podSelector: {matchLabels: {role: client}}
  policyTypes: [Egress]
  egress:
  - to:
    - namespaceSelector: {matchLabels: {team: data}}
`
	const frontend = "---\napiVersion: v1\nkind: Namespace\nmetadata: {name: frontend, labels: {team: app}}\n"
	const cni = "---\napiVersion: cilium.io/v2\nkind: CiliumNetworkPolicy\nmetadata: {name: extra, namespace: backend}\n"
	ctx := context.Background()
	for _, tc := range []struct {
		name, source, wantPolicy, wantIngress, wantEgress, pairIssue, pathIssue string
	}{
		{"missing Namespace", fixture, PolicyUnknown, "namespace_labels_missing", "namespace_labels_supplied", "", ""},
		{"supplied Namespace", fixture + frontend, PolicyAllowed, "namespace_labels_supplied", "namespace_labels_supplied", "", ""},
		{"host-network backend", strings.Replace(fixture, "spec: {containers: [{name: backend}]}", "spec: {hostNetwork: true, containers: [{name: backend}]}", 1),
			PolicyUnknown, "", "", "backend_host_network_cni_specific", ""},
		{"CNI-specific policy", fixture + frontend + cni, PolicyUnknown, "namespace_labels_supplied", "namespace_labels_supplied", "", "unsupported_policy_resources"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			set, err := manifest.Decode(ctx, []byte(tc.source), "selector.yaml")
			if err != nil || len(set.Issues) > 0 {
				t.Fatalf("decode: %v, %v", err, set.Issues)
			}
			report, err := Inspect(ctx, EnvironmentInput{Set: set, Scope: InputScope{PoliciesKnown: true}})
			if err != nil || len(report.Dependencies) != 1 {
				t.Fatalf("inspect: %+v, %v", report, err)
			}
			p := report.Dependencies[0].Policy
			if p.Result != tc.wantPolicy || len(p.Backends) != 1 || (tc.pathIssue != "" && !slices.Contains(p.Issues, tc.pathIssue)) {
				t.Fatalf("policy: %+v", p)
			}
			pair := p.Backends[0]
			if pair.IngressNamespace.Status != tc.wantIngress || pair.EgressNamespace.Status != tc.wantEgress ||
				(tc.wantIngress != "" && pair.IngressNamespace.Namespace != "frontend") || (tc.wantEgress != "" && pair.EgressNamespace.Namespace != "backend") ||
				(tc.pairIssue != "" && !slices.Contains(pair.Issues, tc.pairIssue)) {
				t.Fatalf("backend evidence: %+v", pair)
			}
			if tc.wantIngress != "" && !slices.Equal(pair.Policies, []string{"backend/from-app", "frontend/to-data"}) {
				t.Fatalf("expected policy resource references, got %v", pair.Policies)
			}
		})
	}
}

func TestServicePolicyScopeAndUnsupportedBackends(t *testing.T) {
	const fixture = `apiVersion: v1
kind: Pod
metadata: {name: client, namespace: demo}
spec: {containers: [{name: client, env: [{name: API_URL, value: 'http://api:80'}]}]}
---
apiVersion: v1
kind: Pod
metadata: {name: api, namespace: demo, labels: {app: api}}
spec: {containers: [{name: api}]}
---
apiVersion: v1
kind: Service
metadata: {name: api, namespace: demo}
`
	for _, tc := range []struct {
		name, service, want, issue string
		known                      bool
	}{
		{"no policies in full inventory", "spec: {selector: {app: api}, ports: [{port: 80}]}", PolicyAllowed, "", true},
		{"empty partial inventory", "spec: {selector: {app: api}, ports: [{port: 80}]}", PolicyUnknown, "policy_inventory_incomplete", false},
		{"selectorless Service", "spec: {ports: [{port: 80}]}", PolicyUnknown, "service_has_no_local_selector", true},
		{"ExternalName", "spec: {type: ExternalName, externalName: api.example, ports: [{port: 80}]}", PolicyUnknown, "service_has_no_local_selector", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			set, err := manifest.Decode(ctx, []byte(fixture+tc.service), "service.yaml")
			if err != nil || len(set.Issues) != 0 {
				t.Fatalf("decode: %v, %v", err, set.Issues)
			}
			report, err := Inspect(ctx, EnvironmentInput{Set: set, Scope: InputScope{PoliciesKnown: tc.known}})
			if err != nil || len(report.Dependencies) != 1 {
				t.Fatalf("inspect: %+v, %v", report, err)
			}
			assessment := report.Dependencies[0].Policy
			if assessment.Result != tc.want || (tc.issue != "" && !slices.Contains(assessment.Issues, tc.issue)) {
				t.Fatalf("policy assessment: %+v", assessment)
			}
		})
	}
}
