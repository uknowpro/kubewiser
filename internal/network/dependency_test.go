package network

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDependencyReportIdentity(t *testing.T) {
	app := Workload{Group: "apps", Kind: "Deployment", Namespace: "demo", Name: "client"}
	a := Dependency{Workload: app, Destination: Endpoint{Kind: ServiceEndpoint, Namespace: "demo", Name: "api", Port: 443, Protocol: "TCP"}}
	b := a
	b.Destination.Protocol = "UDP"
	a.Evidence = []Evidence{{Kind: "env", Key: "Z"}, {Kind: "env", Key: "A"}, {Kind: "env", Key: "A"}}
	results := sortedDependencies(map[dependencyKey]*Dependency{b.key(): &b, a.key(): &a})
	if len(results) != 2 || results[0].Destination.Protocol != "TCP" || len(results[0].Evidence) != 2 || results[0].Evidence[0].Key != "A" {
		t.Fatalf("unexpected identity or ordering: %+v", results)
	}
	encoded, err := json.Marshal(newDiscovery(InputScope{Environment: "before"}))
	if err != nil || !strings.Contains(string(encoded), `"schema_version":"v1"`) || !strings.Contains(string(encoded), `"dependencies":[]`) {
		t.Fatalf("unexpected empty report: %s, %v", encoded, err)
	}
}
