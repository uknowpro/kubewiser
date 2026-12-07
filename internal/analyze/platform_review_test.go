package analyze

import (
	"context"
	"strings"
	"testing"
)

func TestReviewPlatformRouteAndSCC(t *testing.T) {
	before := decode(t, "apiVersion: route.openshift.io/v1\nkind: Route\nmetadata: {name: api, namespace: demo}\nspec: {to: {kind: Service, name: api}, tls: {termination: edge}}")
	after := decode(t, `apiVersion: v1
kind: Service
metadata: {namespace: demo, name: api}
---
apiVersion: v1
kind: Pod
metadata: {namespace: demo, name: app}
spec: {containers: [{name: app, securityContext: {runAsUser: 0, privileged: true}}]}
---
apiVersion: security.openshift.io/v1
kind: SecurityContextConstraints
metadata: {name: candidate}
runAsUser: {type: MustRunAsNonRoot}
`)
	binding := after.Resources[1].ID()
	result, err := ReviewPlatform(context.Background(), before, after, "demo", PlatformEvidence{
		Current: PlatformEnvironment{Distribution: "openshift", Version: "4.22"}, Target: PlatformEnvironment{Distribution: "openshift", Version: "4.22"},
		Routes: []RouteMapping{{"demo/api", "demo/api"}}, SCCBindings: []SCCReviewBinding{{binding, "candidate"}},
	})
	if err != nil || len(result.Matrix) != 2 || !strings.Contains(result.Matrix[0].Current, "TLS edge") ||
		!strings.Contains(result.Matrix[0].Action, "Gateway HTTPS listener") ||
		result.Matrix[1].Status != "action_required" || !strings.Contains(result.Matrix[1].Evidence, "root UID") {
		t.Fatalf("review %+v: %v", result, err)
	}
}

func TestReviewPlatformNamespaceAndRouteMappingCoverage(t *testing.T) {
	const original = `apiVersion: v1
kind: Namespace
metadata: {name: legacy}
---
apiVersion: v1
kind: Service
metadata: {namespace: legacy, name: api}
spec: {selector: {app: api}, ports: [{name: http, port: 80}]}
---
apiVersion: route.openshift.io/v1
kind: Route
metadata: {name: api, namespace: legacy}
spec: {to: {name: api}, tls: {termination: edge}}
`
	const targetNS = "apiVersion: v1\nkind: Namespace\nmetadata: {name: target}\n---\n"
	const targetSvc = "apiVersion: v1\nkind: Service\nmetadata: {namespace: target, name: mapped}\n"
	const targetRoute = `---
apiVersion: v1
kind: Service
metadata: {namespace: target, name: actual}
spec: {selector: {app: api}, ports: [{name: https, port: 443, targetPort: app-tls}]}
---
apiVersion: route.openshift.io/v1
kind: Route
metadata: {name: api, namespace: target}
spec: {to: {kind: Service, name: actual}, port: {targetPort: https}, tls: {termination: reencrypt}}
`
	current := decode(t, original)
	for _, tc := range []struct {
		name, inputs, mapped, routeStatus, namespaceStatus, detail string
	}{
		{"namespace rename with explicit conflict", targetNS + targetSvc + targetRoute, "target/mapped", "action_required", "review_required", "target Route declares target/actual instead"},
		{"matching Route and Service", targetNS + targetSvc + targetRoute, "target/actual", "review_required", "review_required", "target Route target/api"},
		{"no target mapping", targetNS + targetSvc, "", "input_missing", "review_required", "target Route or explicit target Service mapping missing"},
		{"duplicate target Service and absent Namespace", targetSvc + "---\n" + targetSvc, "target/mapped", "input_missing", "input_missing", "mapped Service target/mapped has duplicate declarations"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			evidence := PlatformEvidence{
				Current: PlatformEnvironment{Distribution: "openshift", Version: "4.22"}, Target: PlatformEnvironment{Distribution: "openshift", Version: "4.22"},
				Namespaces: []NamespaceMapping{{"legacy", "target"}},
			}
			if tc.mapped != "" {
				evidence.Routes = []RouteMapping{{"legacy/api", tc.mapped}}
			}
			result, err := ReviewPlatform(context.Background(), current, decode(t, tc.inputs), "default", evidence)
			if err != nil || len(result.Matrix) != 2 {
				t.Fatalf("unexpected platform review: %+v, %v", result, err)
			}
			route, ns := result.Matrix[0], result.Matrix[1]
			if route.Topic != "openshift-route" || route.Resource != "legacy/api" || route.Status != tc.routeStatus || !strings.Contains(route.Evidence, tc.detail) ||
				ns.Topic != "namespace-mapping" || ns.Current != "legacy" || ns.Target != "target" || ns.Status != tc.namespaceStatus {
				t.Fatalf("unexpected Route or Namespace row: %+v %+v", route, ns)
			}
		})
	}
	evidence := PlatformEvidence{Current: PlatformEnvironment{Distribution: "openshift", Version: "4.22"}, Target: PlatformEnvironment{Distribution: "openshift", Version: "4.22"},
		Namespaces: []NamespaceMapping{{"legacy", "target"}, {"other", "target"}}}
	merged := decode(t, original+"---\n"+strings.ReplaceAll(original, "legacy", "other"))
	result, err := ReviewPlatform(context.Background(), merged, decode(t, targetNS+targetSvc+targetRoute), "default", evidence)
	if err != nil || len(result.Matrix) != 4 {
		t.Fatalf("merging namespace review failed: %+v %v", result, err)
	}
	for _, route := range result.Matrix[:2] {
		if route.Topic != "openshift-route" || route.Status != "action_required" || !strings.Contains(route.Evidence, "multiple source Routes correspond to target Route target/api") {
			t.Fatalf("ambiguous target Route match: %+v", route)
		}
	}
}

func TestReviewPlatformRouteBackendPorts(t *testing.T) {
	const route = `apiVersion: route.openshift.io/v1
kind: Route
metadata: {name: route, namespace: demo}
spec:
  to: {kind: Service, name: api}
  tls: {termination: reencrypt}
`
	const service = `---
apiVersion: v1
kind: Service
metadata: {name: api, namespace: demo}
spec:
`
	const slice = `---
apiVersion: discovery.k8s.io/v1
kind: EndpointSlice
metadata: {name: api-abc, namespace: demo, labels: {kubernetes.io/service-name: api}}
addressType: IPv4
ports: [{name: https, port: 8443, protocol: TCP}]
endpoints: [{addresses: [192.0.2.1], conditions: {ready: false}}]
`
	const endpoints = `---
apiVersion: v1
kind: Endpoints
metadata: {name: api, namespace: demo}
subsets: [{ports: [{name: https, port: 8443, protocol: TCP}]}]
`
	const selected = "  selector: {app: api}\n"
	const numeric = "  ports: [{name: https, port: 443, targetPort: 8443}]\n"
	const named = "  ports: [{name: https, port: 443, targetPort: app-tls}]\n"
	evidence := PlatformEvidence{Current: PlatformEnvironment{Distribution: "openshift", Version: "4.22"}, Target: PlatformEnvironment{Distribution: "openshift", Version: "4.22"}}
	for _, tc := range []struct{ name, port, service, extra, status, detail string }{
		{"named Service port", "https", selected + named, "", "review_required", "Service port 443 → backend app-tls"},
		{"container port name differs", "app-tls", selected + named, "", "action_required", "does not match"},
		{"numeric backend port", "8443", selected + numeric, "", "review_required", "Service port 443 → backend 8443"},
		{"numeric Service port differs", "443", selected + numeric, "", "action_required", "does not match"},
		{"numeric port defaults", "443", selected + "  ports: [{port: 443}]\n", "", "review_required", "Service port 443 → backend 443"},
		{"numeric route with named Service target", "8443", selected + named, "", "input_missing", "needs endpoint evidence"},
		{"numeric route resolved by EndpointSlice port", "8443", selected + named, slice, "review_required", "matching TCP port in supplied endpoint declarations"},
		{"selectorless with v1 Endpoints", "https", numeric, endpoints, "review_required", "matching TCP port in supplied endpoint declarations"},
		{"selectorless endpoint belongs to another namespace", "https", numeric, strings.ReplaceAll(slice, "namespace: demo", "namespace: other"), "input_missing", "supply endpoint port evidence"},
		{"UDP-only Service", "443", selected + "  ports: [{port: 443, protocol: UDP}]\n", "", "action_required", "no usable TCP port"},
		{"omitted target with multiple ports", "", selected + "  ports: [{name: http, port: 80}, {name: https, port: 443}]\n", "", "review_required", "select a Route targetPort"},
		{"invalid numeric targetPort", "0", selected + numeric, "", "action_required", "invalid Route targetPort"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := route
			if tc.port != "" {
				input += "  port: {targetPort: " + tc.port + "}\n"
			}
			after := decode(t, input+service+tc.service+tc.extra)
			result, err := ReviewPlatform(context.Background(), decode(t, ""), after, "demo", evidence)
			if err != nil || len(result.Matrix) != 1 {
				t.Fatalf("route review: %+v %v", result, err)
			}
			row := result.Matrix[0]
			if row.Status != tc.status || !strings.Contains(row.Target, tc.detail) || strings.Contains(row.Target, "192.0.2.1") ||
				!strings.Contains(row.Action, "Gateway BackendTLSPolicy") {
				t.Fatalf("unexpected route row: %+v", row)
			}
		})
	}

	t.Run("weighted alternate backend", func(t *testing.T) {
		for _, weight := range []struct{ value, status, detail string }{
			{"10", "action_required", "does not match"},
			{"0", "review_required", "weight 0"},
		} {
			input := route + "  port: {targetPort: https}\n  alternateBackends: [{kind: Service, name: canary, weight: " + weight.value + "}]\n"
			after := decode(t, input+service+selected+numeric+
				strings.ReplaceAll(service, "name: api", "name: canary")+selected+"  ports: [{name: http, port: 80}]\n")
			result, err := ReviewPlatform(context.Background(), decode(t, ""), after, "demo", evidence)
			if err != nil || len(result.Matrix) != 1 || result.Matrix[0].Status != weight.status ||
				!strings.Contains(result.Matrix[0].Target, "demo/canary") || !strings.Contains(result.Matrix[0].Target, weight.detail) {
				t.Fatalf("weighted route: %+v %v", result, err)
			}
		}
	})
}

func TestReviewPlatformSCCExplicitIDsAndVolumeTypes(t *testing.T) {
	const workload = `apiVersion: v1
kind: Pod
metadata: {name: app, namespace: demo}
spec:
  securityContext: {runAsUser: 1000, fsGroup: 2200, supplementalGroups: [3000, 3500]}
  containers:
  - name: web
    securityContext: {capabilities: {add: [NET_BIND_SERVICE]}}
  initContainers:
  - name: init
    securityContext: {runAsUser: 2000}
  volumes:
  - {name: config, configMap: {name: app}}
  - {name: scratch, emptyDir: {}}
  - {name: host-data, hostPath: {path: /example}}
  - name: account
    projected:
      sources: [{serviceAccountToken: {path: token}}]
`
	const scc = `---
apiVersion: security.openshift.io/v1
kind: SecurityContextConstraints
metadata: {name: candidate}
runAsUser: {type: MustRunAs, uid: 1000}
fsGroup: {type: MustRunAs, ranges: [{min: 2000, max: 2100}]}
supplementalGroups: {type: MustRunAs, ranges: [{min: 3000, max: 3000}, {min: 3200, max: 3300}]}
allowedCapabilities: [NET_BIND_SERVICE]
allowHostDirVolumePlugin: false
volumes: [configMap, secret]
`
	before := decode(t, workload)
	for _, tc := range []struct {
		name, inputs, status string
		wanted               []string
	}{
		{"mixed conflicts and missing evidence", workload + scc, "action_required", []string{
			"runAsUser 2000 differs from required SCC UID 1000", "fsGroup 2200 is outside", "supplementalGroups 3500 is outside",
			`emptyDir volume "scratch" outside`, `hostPath volume "host-data" prohibited`, `projected volume "account" requires`,
		}},
		{"namespace group allocation required", strings.NewReplacer("runAsUser: 2000", "runAsUser: 1000", "supplementalGroups: [3000, 3500]", "supplementalGroups: [3000, 3300]",
			"fsGroup: {type: MustRunAs, ranges: [{min: 2000, max: 2100}]}", "fsGroup: {type: MustRunAs}", "[configMap, secret]", "['*']",
			"allowHostDirVolumePlugin: false", "allowHostDirVolumePlugin: true").Replace(workload + scc), "input_missing", []string{"fsGroup SCC ranges unavailable"}},
		{"compatible declared fields", strings.NewReplacer("runAsUser: 2000", "runAsUser: 1000", "fsGroup: 2200", "fsGroup: 2100",
			"supplementalGroups: [3000, 3500]", "supplementalGroups: [3000, 3300]", "[configMap, secret]", "['*']",
			"allowHostDirVolumePlugin: false", "allowHostDirVolumePlugin: true").Replace(workload + scc), "review_required", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := ReviewPlatform(context.Background(), before, decode(t, tc.inputs), "demo", PlatformEvidence{
				Current: PlatformEnvironment{Distribution: "kubernetes", Version: "1.32"}, Target: PlatformEnvironment{Distribution: "openshift", Version: "4.22"},
				SCCBindings: []SCCReviewBinding{{before.Resources[0].ID(), "candidate"}},
			})
			if err != nil || len(result.Matrix) != 1 || result.Matrix[0].Status != tc.status {
				t.Fatalf("unexpected SCC report: %+v, %v", result, err)
			}
			for _, want := range tc.wanted {
				if !strings.Contains(result.Matrix[0].Evidence, want) {
					t.Errorf("missing %s in %s", want, result.Matrix[0].Evidence)
				}
			}
			for _, falseConflict := range []string{"supplementalGroups 3000 is outside", "NET_BIND_SERVICE outside", `configMap volume "config" outside`} {
				if strings.Contains(result.Matrix[0].Evidence, falseConflict) {
					t.Errorf("false conflict: %s", result.Matrix[0].Evidence)
				}
			}
		})
	}
}
