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
		Current: PlatformEnvironment{"openshift", "4.22"}, Target: PlatformEnvironment{"openshift", "4.22"},
		Routes: []RouteMapping{{"demo/api", "demo/api"}}, SCCBindings: []SCCReviewBinding{{binding, "candidate"}},
	})
	if err != nil || len(result.Matrix) != 2 || !strings.Contains(result.Matrix[0].Current, "TLS edge") ||
		result.Matrix[1].Status != "action_required" || !strings.Contains(result.Matrix[1].Evidence, "root UID") {
		t.Fatalf("review %+v: %v", result, err)
	}
}
