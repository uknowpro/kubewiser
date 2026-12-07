package analyze

import (
	"fmt"
	"strings"

	"github.com/uknowpro/kubewiser/internal/manifest"
	core "k8s.io/api/core/v1"
	discovery "k8s.io/api/discovery/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
)

func routeEndpointPorts(set manifest.Set, namespace string) map[string]map[string]bool {
	ports := map[string]map[string]bool{}
	add := func(id string, raw any) {
		var port core.EndpointPort
		if !typed(raw, &port) || !validTCPPort(port.Protocol, port.Port) {
			return
		}
		if ports[id] == nil {
			ports[id] = map[string]bool{}
		}
		ports[id][fmt.Sprint(port.Port)] = true
		if port.Name != "" {
			ports[id][port.Name] = true
		}
	}
	for _, resource := range set.Resources {
		obj := resource.Object
		ns := resourceNamespace(resource, namespace)
		switch {
		case manifest.String(obj, "apiVersion") == "discovery.k8s.io/v1" && manifest.String(obj, "kind") == "EndpointSlice":
			label := manifest.At(obj, "metadata", "labels", discovery.LabelServiceName)
			service, _ := label.(string)
			if service == "" {
				continue
			}
			for _, port := range manifest.Slice(obj["ports"]) {
				add(ns+"/"+service, port)
			}
		case manifest.String(obj, "apiVersion") == "v1" && manifest.String(obj, "kind") == "Endpoints":
			name := manifest.String(manifest.Map(obj["metadata"]), "name")
			for _, subset := range manifest.Slice(obj["subsets"]) {
				for _, port := range manifest.Slice(manifest.Map(subset)["ports"]) {
					add(ns+"/"+name, port)
				}
			}
		}
	}
	return ports
}

func routeState(route map[string]any, id string, inventory routeInventory) (state, backend, issue, status string) {
	if route == nil {
		return "no matching Route supplied", "", "", ""
	}
	ns, _, _ := strings.Cut(id, "/")
	spec := manifest.Map(route["spec"])
	tlsConfig := manifest.Map(spec["tls"])
	tls := manifest.String(tlsConfig, "termination")
	if tls == "" {
		tls = "undeclared"
	}
	var port intstr.IntOrString
	selected := spec["port"] != nil
	if selected && (!typed(manifest.At(spec, "port", "targetPort"), &port) ||
		port.Type == intstr.Int && !validTCPPort(core.ProtocolTCP, port.IntVal) ||
		port.Type == intstr.String && len(validation.IsValidPortName(port.StrVal)) != 0) {
		return "invalid Route targetPort · TLS " + tls, "", "", "action_required"
	}
	portText := "undeclared"
	if selected {
		portText = port.String()
	}
	details := []string{"port " + portText, "TLS " + tls}
	if insecure := manifest.String(tlsConfig, "insecureEdgeTerminationPolicy"); insecure != "" {
		details = append(details, "HTTP policy "+insecure)
	}
	var issues []string
	targets := append([]any{spec["to"]}, manifest.Slice(spec["alternateBackends"])...)
	for i, raw := range targets {
		ref := manifest.Map(raw)
		target := ns + "/" + manifest.String(ref, "name")
		if kind := manifest.String(ref, "kind"); kind != "" && kind != "Service" {
			issues = append(issues, "unsupported Route backend kind")
			continue
		}
		if !validNamespacedRef(target) {
			issues = append(issues, "invalid or missing Route backend Service name")
			continue
		}
		if i == 0 {
			backend = target
		}
		var weight *int32
		if typed(ref["weight"], &weight) && weight != nil && *weight == 0 {
			details = append(details, target+" (weight 0)")
			continue
		}
		if missing := mappingResourceIssue(inventory.services, target, "Service"); missing != "" {
			details = append(details, target)
			issues = append(issues, missing)
			continue
		}
		detail, state := reviewRouteServicePort(inventory.services[target], inventory.endpointPorts[target], port, selected)
		details = append(details, target+": "+detail)
		switch state {
		case "action_required":
			status = state
		case "input_missing":
			issues = append(issues, "port evidence incomplete for "+target)
		}
	}
	return strings.Join(details, " · "), backend, strings.Join(issues, " · "), status
}

func routeTLSAction(route map[string]any) string {
	tls := manifest.Map(manifest.At(route, "spec", "tls"))
	const check = "Verify target routing, backend port and Service reachability. "
	switch manifest.String(tls, "termination") {
	case "edge":
		return check + "Check the Ingress TLS configuration or Gateway HTTPS listener, certificate hostname and HTTP backend."
	case "reencrypt":
		return check + "Check the frontend certificate, backend TLS identity and trusted CA. Verify Ingress controller support or Gateway BackendTLSPolicy."
	case "passthrough":
		return check + "Check SNI and the backend certificate. Verify Ingress controller passthrough or a Gateway TLS listener and TLSRoute."
	default:
		return check + "Confirm the target Ingress or Gateway listener and TLS policy."
	}
}

func reviewRouteServicePort(service map[string]any, saved map[string]bool, routePort intstr.IntOrString, explicit bool) (string, string) {
	var spec core.ServiceSpec
	if !typed(service["spec"], &spec) {
		return "Service port declarations are invalid", "input_missing"
	}
	if explicit && saved[routePort.String()] && (len(spec.Selector) == 0 || spec.Type == core.ServiceTypeExternalName) {
		return "matching TCP port in supplied endpoint declarations", ""
	}
	if len(spec.Selector) == 0 || spec.Type == core.ServiceTypeExternalName {
		return "supply endpoint port evidence for this Service", "input_missing"
	}
	valid, unresolved, matching := 0, false, []string{}
	for _, svc := range spec.Ports {
		if !validTCPPort(svc.Protocol, svc.Port) {
			continue
		}
		valid++
		target := svc.TargetPort.String()
		if svc.TargetPort.Type == intstr.Int && svc.TargetPort.IntVal == 0 {
			target = fmt.Sprint(svc.Port)
		}
		if !explicit || routePort.Type == intstr.String && routePort.StrVal == svc.Name ||
			routePort.Type == intstr.Int && svc.TargetPort.Type == intstr.Int && routePort.String() == target {
			matching = append(matching, fmt.Sprintf("Service port %d → backend %s", svc.Port, target))
		}
		unresolved = unresolved || svc.TargetPort.Type == intstr.String
	}
	if !explicit && valid > 1 {
		return "multiple declared TCP ports; select a Route targetPort", "review_required"
	}
	if len(matching) == 1 {
		detail := matching[0]
		if explicit && saved[routePort.String()] {
			detail += " (matching supplied endpoint port)"
		}
		return detail, ""
	}
	if len(matching) > 1 {
		return "multiple declared Service ports match the Route targetPort; verify backend selection", "review_required"
	}
	if valid == 0 {
		if len(spec.Ports) > 0 {
			return "Service has no usable TCP port declaration", "action_required"
		}
		return "Service ports missing from supplied inputs", "input_missing"
	}
	if routePort.Type == intstr.Int && unresolved {
		if saved[routePort.String()] {
			return "matching TCP port in supplied endpoint declarations for a named Service target", ""
		}
		return "numeric Route targetPort needs endpoint evidence for a named Service target", "input_missing"
	}
	detail := "Route targetPort does not match the declared Service ports"
	if explicit && saved[routePort.String()] {
		detail += " despite a match in supplied endpoint declarations"
	}
	return detail, "action_required"
}

func validTCPPort(protocol core.Protocol, port int32) bool {
	return (protocol == "" || protocol == core.ProtocolTCP) && port >= 1 && port <= 65535
}
