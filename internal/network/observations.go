package network

import (
	"context"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/uknowpro/kubewiser/internal/manifest"
)

// AttachObservations connects saved request-side flows to declared or observed paths.
func AttachObservations(ctx context.Context, report *Discovery, set manifest.Set, file string) error {
	if file == "" {
		return nil
	}
	flows, err := readFlows(ctx, file, true)
	if err != nil {
		return err
	}
	return attachFlows(ctx, report, set, flows)
}

func attachFlows(ctx context.Context, report *Discovery, set manifest.Set, capture flowCapture) error {
	report.Scope.FlowSupplied = true
	report.Scope.FlowCoverage = capture.coverage
	report.Scope.FlowRecords = &capture.counts
	if capture.coverage != nil {
		report.Scope.CoverageIssues = append(report.Scope.CoverageIssues, capture.coverage.notice())
	}
	pods := buildPodInventory(set, report.Scope.Namespace)
	deps := map[dependencyKey]*Dependency{}
	servicesBySource := map[Workload][]dependencyKey{}
	for _, dep := range report.Dependencies {
		copy := dep
		key := copy.key()
		deps[key] = &copy
		if key.Destination.Kind == ServiceEndpoint {
			servicesBySource[key.Workload] = append(servicesBySource[key.Workload], key)
		}
	}
	effective := 0
	unknownDirection := 0
	for _, flow := range capture.flows {
		if err := ctx.Err(); err != nil {
			return err
		}
		updateObservationRange(&report.Scope, flow)
		if flow.Direction == "" {
			unknownDirection += flow.Count
		}
		source, known := pods.workloads[flow.Source]
		if !known || (report.Scope.Namespace != "" && source.Namespace != report.Scope.Namespace) || flow.Protocol == "" || flow.DestinationPort == 0 {
			report.UnassignedFlows++
			continue
		}
		target, ok := flowEndpoint(flow)
		if !ok {
			report.UnassignedFlows++
			continue
		}
		key := dependencyKey{source, target}
		flow.Association = "direct_destination"
		if _, exists := deps[key]; !exists && target.Kind == PodEndpoint {
			var matching []dependencyKey
			for _, candidate := range servicesBySource[source] {
				effective++
				if effective > maxEnvironmentEntries {
					return fmt.Errorf("flow-to-Service comparison limit exceeded")
				}
				if observedThroughService(pods, candidate.Destination, flow) {
					matching = append(matching, candidate)
				}
			}
			if len(matching) == 1 {
				key = matching[0]
				flow.Association = "service_selector_and_target_port"
			} else if len(matching) > 1 {
				report.UnassignedFlows++
				continue
			}
		}
		if deps[key] == nil {
			if len(deps) == maxDependencies {
				return fmt.Errorf("dependency inventory exceeds %d unique paths", maxDependencies)
			}
			deps[key] = &Dependency{Workload: key.Workload, Destination: key.Destination}
		}
		deps[key].Observations = append(deps[key].Observations, flow)
	}
	if unknownDirection > 0 {
		report.Unchecked = append(report.Unchecked, fmt.Sprintf("flow_direction_unknown: %d", unknownDirection))
	}
	report.Dependencies = sortedDependencies(deps)
	return nil
}

func observedThroughService(pods podInventory, e Endpoint, flow Flow) bool {
	pod, ok := pods.pods[flow.Destination]
	if !ok || e.Protocol != flow.Protocol {
		return false
	}
	service, ok := pods.services[namespaceName(e.Namespace, e.Name)]
	if !ok || !serviceSelects(service, pod) {
		return false
	}
	port, ok := serviceTargetPort(service, pod, e.Port, e.Protocol)
	return ok && port == flow.DestinationPort
}

func flowEndpoint(f Flow) (Endpoint, bool) {
	if ip, err := netip.ParseAddr(f.Destination); err == nil && ip.Zone() == "" {
		return Endpoint{Kind: IPEndpoint, Name: ip.Unmap().String(), Port: f.DestinationPort, Protocol: f.Protocol}, true
	}
	ns, name, ok := strings.Cut(f.Destination, "/")
	if ok && ns != "" && name != "" && !strings.Contains(name, "/") {
		return Endpoint{Kind: PodEndpoint, Namespace: ns, Name: name, Port: f.DestinationPort, Protocol: f.Protocol}, true
	}
	return Endpoint{}, false
}

func updateObservationRange(scope *InputScope, f Flow) {
	if first, err := time.Parse(time.RFC3339Nano, f.First); err == nil {
		if current, err := time.Parse(time.RFC3339Nano, scope.FirstObserved); err != nil || first.Before(current) {
			scope.FirstObserved = f.First
		}
	}
	if last, err := time.Parse(time.RFC3339Nano, f.Last); err == nil {
		if current, err := time.Parse(time.RFC3339Nano, scope.LastObserved); err != nil || last.After(current) {
			scope.LastObserved = f.Last
		}
	}
}
