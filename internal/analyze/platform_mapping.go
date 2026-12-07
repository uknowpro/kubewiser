package analyze

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/uknowpro/kubewiser/internal/manifest"
	"k8s.io/apimachinery/pkg/util/validation"
)

func mappingResourceIssue(index map[string]map[string]any, id, kind string) string {
	resource, exists := index[id]
	if !exists {
		return kind + " " + id + " missing from supplied inputs"
	}
	if resource == nil {
		return kind + " " + id + " has duplicate declarations"
	}
	return ""
}

func platformNamespaces(before, after manifest.Set, mappings []NamespaceMapping) (map[string]string, []MatrixRow, error) {
	mapped := make(map[string]string, len(mappings))
	if len(mappings) == 0 {
		return mapped, nil, nil
	}
	for _, entry := range mappings {
		if len(validation.IsDNS1123Label(entry.From)) != 0 || len(validation.IsDNS1123Label(entry.To)) != 0 {
			return nil, nil, fmt.Errorf("namespace mapping requires valid Kubernetes namespace names")
		}
		if _, exists := mapped[entry.From]; exists {
			return nil, nil, fmt.Errorf("duplicate namespace mapping for %q", entry.From)
		}
		mapped[entry.From] = entry.To
	}
	old, next := clusterResourceIndex(before, "v1", "Namespace"), clusterResourceIndex(after, "v1", "Namespace")
	var rows []MatrixRow
	for _, from := range slices.Sorted(maps.Keys(mapped)) {
		to := mapped[from]
		row := MatrixRow{Topic: "namespace-mapping", Resource: from, Current: from, Target: to, Status: "review_required",
			Evidence: "explicit namespace mapping and supplied Namespace declarations", Action: "Verify namespace labels, access and policies in the target environment"}
		for _, issue := range []string{mappingResourceIssue(old, from, "source Namespace"), mappingResourceIssue(next, to, "target Namespace")} {
			if issue != "" {
				row.Status = "input_missing"
				row.Evidence += " · " + issue
			}
		}
		rows = append(rows, row)
	}
	return mapped, rows, nil
}

type routeInventory struct {
	routes        map[string]map[string]any
	services      map[string]map[string]any
	endpointPorts map[string]map[string]bool
}

func platformRoutes(ctx context.Context, before, after manifest.Set, ns string, namespaces map[string]string, mappings []RouteMapping) ([]MatrixRow, error) {
	current := routeInventory{
		routes: platformIndex(before, "Route", "route.openshift.io/v1", ns), services: platformIndex(before, "Service", "v1", ns),
		endpointPorts: routeEndpointPorts(before, ns),
	}
	target := routeInventory{
		routes: platformIndex(after, "Route", "route.openshift.io/v1", ns), services: platformIndex(after, "Service", "v1", ns),
		endpointPorts: routeEndpointPorts(after, ns),
	}
	explicit := map[string]string{}
	for _, m := range mappings {
		if !validNamespacedRef(m.Route) || !validNamespacedRef(m.TargetService) {
			return nil, fmt.Errorf("Route mapping requires namespace/name for Route and target Service")
		}
		if explicit[m.Route] != "" {
			return nil, fmt.Errorf("duplicate Route mapping for %q", m.Route)
		}
		explicit[m.Route] = m.TargetService
	}
	targetFor := map[string]string{}
	targetCounts := map[string]int{}
	for _, id := range sortedPlatformIDs(current.routes) {
		sourceNS, name, _ := strings.Cut(id, "/")
		target := id
		if targetNS := namespaces[sourceNS]; targetNS != "" {
			target = targetNS + "/" + name
		}
		targetFor[id] = target
		targetCounts[target]++
	}
	var rows []MatrixRow
	for _, id := range sortedPlatformIDs(current.routes, target.routes) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if targetID, old := targetFor[id]; old {
			row := routeMappingRow(id, targetID, explicit[id], current, target)
			if _, exists := target.routes[targetID]; exists && targetCounts[targetID] > 1 {
				row.Status = "action_required"
				row.Evidence += " · multiple source Routes correspond to target Route " + targetID
			}
			rows = append(rows, row)
		}
		if _, exists := target.routes[id]; exists && targetCounts[id] == 0 {
			rows = append(rows, routeMappingRow("", id, "", current, target))
		}
	}
	for _, id := range slices.Sorted(maps.Keys(explicit)) {
		if _, exists := current.routes[id]; !exists {
			rows = append(rows, routeMappingRow(id, "", explicit[id], current, target))
		}
	}
	return rows, nil
}

func routeMappingRow(oldID, newID, mapped string, before, after routeInventory) MatrixRow {
	old, next := before.routes[oldID], after.routes[newID]
	current, _, oldIssue, oldPortStatus := routeState(old, oldID, before)
	target, backend, newIssue, newPortStatus := routeState(next, newID, after)
	mappedIssue := ""
	row := MatrixRow{Topic: "openshift-route", Resource: oldID, Current: current, Target: target, Status: "review_required",
		Evidence: "declared Service references, backend ports and TLS termination"}
	tlsSource := next
	if tlsSource == nil {
		tlsSource = old
	}
	row.Action = routeTLSAction(tlsSource)
	if oldID == "" {
		row.Resource = newID
	} else if old == nil {
		oldIssue = mappingResourceIssue(before.routes, oldID, "source Route")
	}
	if next != nil && oldID != "" && newID != oldID {
		row.Evidence += " · target Route " + newID
	}
	if _, exists := after.routes[newID]; exists && next == nil {
		newIssue = mappingResourceIssue(after.routes, newID, "target Route")
	}
	if mapped != "" {
		if next == nil && newIssue == "" {
			row.Target = "mapped Service " + mapped + " · target ingress and TLS require verification"
		}
		row.Evidence += " · explicit target Service " + mapped
		mappedIssue = mappingResourceIssue(after.services, mapped, "mapped Service")
	} else if old != nil && next == nil && newIssue == "" {
		newIssue = "target Route or explicit target Service mapping missing"
	}
	for _, issue := range []string{oldIssue, newIssue, mappedIssue} {
		if issue != "" {
			row.Status = "input_missing"
			row.Evidence += " · " + issue
		}
	}
	if mapped != "" && backend != "" && backend != mapped {
		row.Status = "action_required"
		row.Evidence += " · target Route declares " + backend + " instead of the mapped Service"
	}
	if oldPortStatus == "action_required" || newPortStatus == "action_required" {
		row.Status = "action_required"
	}
	return row
}
