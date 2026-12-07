package network

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"strings"

	"github.com/uknowpro/kubewiser/internal/manifest"
	"github.com/uknowpro/kubewiser/internal/tristate"
	core "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/intstr"
)

type NamespaceSelectorEvidence struct {
	Namespace string `json:"namespace"`
	Status    string `json:"status"`
}

type PathReview struct {
	Flows            []Flow                    `json:"matching_observed_flows,omitempty"`
	Source           string                    `json:"source"`
	Destination      string                    `json:"destination"`
	Protocol         string                    `json:"protocol"`
	Port             int                       `json:"port"`
	Ingress          string                    `json:"ingress"`
	Egress           string                    `json:"egress"`
	Result           string                    `json:"policy_intent"`
	Unchecked        []string                  `json:"unchecked"`
	IngressNamespace NamespaceSelectorEvidence `json:"ingress_namespace_selector,omitzero"`
	EgressNamespace  NamespaceSelectorEvidence `json:"egress_namespace_selector,omitzero"`
}

func state(t tristate.Value) string {
	if t == tristate.Yes {
		return "allowed_by_policy"
	}
	if t == tristate.No {
		return "denied_by_policy"
	}
	return "unknown"
}
func matchSelector(s *meta.LabelSelector, ls map[string]string) tristate.Value {
	selector, e := meta.LabelSelectorAsSelector(s)
	if e != nil {
		return tristate.Unknown
	}
	if selector.Matches(labels.Set(ls)) {
		return tristate.Yes
	}
	return tristate.No
}
func decodeObject(obj map[string]any, v any) error {
	b, _ := json.Marshal(obj)
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	return d.Decode(v)
}
func NetworkPath(ctx context.Context, set manifest.Set, src, dst, protocol string, port int) (PathReview, error) {
	result := PathReview{Source: src, Destination: dst, Protocol: protocol, Port: port, Unchecked: []string{"Static NetworkPolicy intent for explicit Pod endpoints only. CNI enforcement, Service/NAT translation, DNS, routing, cloud firewalls and application listeners are not tested.", "Labels and Pod IPs reflect supplied files only; a complete namespace policy inventory is required. No probes or network calls are made."}}
	if len(set.Issues) > 0 {
		return result, fmt.Errorf("input parsing incomplete")
	}
	if port < 1 || port > 65535 || (protocol != "TCP" && protocol != "UDP" && protocol != "SCTP") {
		return result, fmt.Errorf("valid port and TCP/UDP/SCTP protocol required")
	}
	if len(strings.Split(src, "/")) != 2 || len(strings.Split(dst, "/")) != 2 {
		return result, fmt.Errorf("endpoints must be namespace/pod")
	}
	pods := map[string]core.Pod{}
	namespaces := map[string]map[string]string{}
	policies := []netv1.NetworkPolicy{}
	customPolicies := false
	for _, r := range set.Resources {
		if e := ctx.Err(); e != nil {
			return result, e
		}
		kind, api := manifest.String(r.Object, "kind"), manifest.String(r.Object, "apiVersion")
		customPolicies = customPolicies || unsupportedNetworkPolicy(kind, api)
		switch kind {
		case "Pod":
			var p core.Pod
			if e := decodeObject(r.Object, &p); e != nil {
				return result, fmt.Errorf("invalid Pod input: %w", e)
			}
			if p.Namespace == "" {
				p.Namespace = "default"
			}
			key := p.Namespace + "/" + p.Name
			if _, ok := pods[key]; ok {
				return result, fmt.Errorf("duplicate Pod identity")
			}
			pods[key] = p
		case "Namespace":
			var n core.Namespace
			if e := decodeObject(r.Object, &n); e != nil {
				return result, e
			}
			if _, ok := namespaces[n.Name]; ok {
				return result, fmt.Errorf("duplicate Namespace identity")
			}
			ls := n.Labels
			if ls == nil {
				ls = map[string]string{}
			}
			ls["kubernetes.io/metadata.name"] = n.Name
			namespaces[n.Name] = ls
		case "NetworkPolicy":
			if api != "networking.k8s.io/v1" {
				continue
			}
			if manifest.At(r.Object, "spec", "podSelector") == nil {
				return result, fmt.Errorf("NetworkPolicy podSelector required")
			}
			var p netv1.NetworkPolicy
			if e := decodeObject(r.Object, &p); e != nil {
				return result, fmt.Errorf("invalid NetworkPolicy input: %w", e)
			}
			if p.Namespace == "" {
				p.Namespace = "default"
			}
			policies = append(policies, p)
		}
	}
	a, aok := pods[src]
	b, bok := pods[dst]
	if !aok || !bok {
		return result, fmt.Errorf("both explicit Pod endpoints must exist in inputs")
	}
	if a.Spec.HostNetwork || b.Spec.HostNetwork {
		result.Ingress = "unknown"
		result.Egress = "unknown"
		result.Result = "unknown"
		result.Unchecked = append(result.Unchecked, "hostNetwork behavior is CNI-specific")
		return result, nil
	}
	ingress := direction(policies, b, a, b, true, namespaces, protocol, port, &result.IngressNamespace)
	egress := direction(policies, a, b, b, false, namespaces, protocol, port, &result.EgressNamespace)
	result.Ingress = state(ingress)
	result.Egress = state(egress)
	result.Result = state(tristate.And(ingress, egress))
	if customPolicies {
		result.Result = "unknown"
		result.Unchecked = append(result.Unchecked, "CNI-specific policy resources are present; their combined precedence and behavior are not evaluated")
	}
	return result, nil
}

func unsupportedNetworkPolicy(kind, api string) bool {
	switch kind {
	case "NetworkPolicy":
		return api != "networking.k8s.io/v1"
	case "CiliumNetworkPolicy", "CiliumClusterwideNetworkPolicy", "GlobalNetworkPolicy", "AdminNetworkPolicy", "BaselineAdminNetworkPolicy":
		return true
	}
	return false
}

func direction(policies []netv1.NetworkPolicy, selected, peer, dest core.Pod, ingress bool, namespaces map[string]map[string]string, protocol string, port int, evidence *NamespaceSelectorEvidence) tristate.Value {
	matchRule := func(ports []netv1.NetworkPolicyPort, peers []netv1.NetworkPolicyPeer, policyNamespace string) tristate.Value {
		portMatch := matchPorts(ports, &dest, protocol, port)
		if portMatch == tristate.No {
			return portMatch
		}
		return tristate.And(portMatch, matchPeers(peers, policyNamespace, peer, namespaces, evidence))
	}
	return evaluateDirection(policies, selected, ingress, matchRule, nil)
}

func evaluateDirection(policies []netv1.NetworkPolicy, selected core.Pod, ingress bool,
	matchRule func([]netv1.NetworkPolicyPort, []netv1.NetworkPolicyPeer, string) tristate.Value,
	recordPolicy func(netv1.NetworkPolicy)) tristate.Value {
	isolated := false
	allow := tristate.No
	for _, p := range policies {
		if p.Namespace != selected.Namespace {
			continue
		}
		applies := false
		if len(p.Spec.PolicyTypes) == 0 {
			applies = ingress || len(p.Spec.Egress) > 0
		} else {
			for _, t := range p.Spec.PolicyTypes {
				if t != netv1.PolicyTypeIngress && t != netv1.PolicyTypeEgress {
					return tristate.Unknown
				}
				if (ingress && t == netv1.PolicyTypeIngress) || (!ingress && t == netv1.PolicyTypeEgress) {
					applies = true
				}
			}
		}
		if !applies {
			continue
		}
		matches := matchSelector(&p.Spec.PodSelector, selected.Labels)
		if matches == tristate.Unknown {
			return tristate.Unknown
		}
		if matches == tristate.No {
			continue
		}
		isolated = true
		if recordPolicy != nil {
			recordPolicy(p)
		}
		if ingress {
			for _, r := range p.Spec.Ingress {
				allow = tristate.Or(allow, matchRule(r.Ports, r.From, p.Namespace))
			}
		} else {
			for _, r := range p.Spec.Egress {
				allow = tristate.Or(allow, matchRule(r.Ports, r.To, p.Namespace))
			}
		}
	}
	if !isolated {
		return tristate.Yes
	}
	return allow
}
func matchPorts(ports []netv1.NetworkPolicyPort, dest *core.Pod, protocol string, port int) tristate.Value {
	if len(ports) == 0 {
		return tristate.Yes
	}
	result := tristate.No
	for _, p := range ports {
		proto := core.ProtocolTCP
		if p.Protocol != nil {
			proto = *p.Protocol
		}
		if string(proto) != protocol {
			continue
		}
		if p.Port == nil {
			if p.EndPort != nil {
				result = tristate.Or(result, tristate.Unknown)
			} else {
				return tristate.Yes
			}
			continue
		}
		if p.Port.Type == intstr.String {
			if p.EndPort != nil || dest == nil {
				result = tristate.Or(result, tristate.Unknown)
				continue
			}
			for _, c := range dest.Spec.Containers {
				for _, cp := range c.Ports {
					cpProto := cp.Protocol
					if cpProto == "" {
						cpProto = core.ProtocolTCP
					}
					if cp.Name == p.Port.StrVal && string(cpProto) == protocol && int(cp.ContainerPort) == port {
						return tristate.Yes
					}
				}
			}
		} else {
			start := int(p.Port.IntVal)
			end := start
			if p.EndPort != nil {
				end = int(*p.EndPort)
			}
			if start < 1 || end > 65535 || end < start {
				result = tristate.Or(result, tristate.Unknown)
				continue
			}
			if port >= start && port <= end {
				return tristate.Yes
			}
		}
	}
	return result
}
func matchPeers(peers []netv1.NetworkPolicyPeer, ns string, pod core.Pod, namespaces map[string]map[string]string, evidence *NamespaceSelectorEvidence) tristate.Value {
	if len(peers) == 0 {
		return tristate.Yes
	}
	result := tristate.No
	for _, p := range peers {
		m := tristate.Yes
		if p.IPBlock != nil {
			if p.PodSelector != nil || p.NamespaceSelector != nil {
				result = tristate.Or(result, tristate.Unknown)
				continue
			}
			ip, _ := netip.ParseAddr(pod.Status.PodIP)
			m = matchIPBlock(p.IPBlock, ip)
		} else {
			if p.NamespaceSelector != nil {
				if len(p.NamespaceSelector.MatchLabels) == 0 && len(p.NamespaceSelector.MatchExpressions) == 0 {
					m = tristate.Yes
				} else if ls, ok := namespaces[pod.Namespace]; ok {
					*evidence = NamespaceSelectorEvidence{Namespace: pod.Namespace, Status: "namespace_labels_supplied"}
					m = matchSelector(p.NamespaceSelector, ls)
				} else {
					*evidence = NamespaceSelectorEvidence{Namespace: pod.Namespace, Status: "namespace_labels_missing"}
					m = tristate.Unknown
				}
			} else if p.PodSelector != nil && pod.Namespace != ns {
				m = tristate.No
			}
			if p.PodSelector != nil {
				m = tristate.And(m, matchSelector(p.PodSelector, pod.Labels))
			}
		}
		result = tristate.Or(result, m)
	}
	return result
}

func matchIPBlock(block *netv1.IPBlock, ip netip.Addr) tristate.Value {
	prefix, err := netip.ParsePrefix(block.CIDR)
	if err != nil || !ip.IsValid() {
		return tristate.Unknown
	}
	if !prefix.Contains(ip) {
		return tristate.No
	}
	match := tristate.Yes
	for _, except := range block.Except {
		x, err := netip.ParsePrefix(except)
		if err != nil || x.Bits() <= prefix.Bits() || !prefix.Contains(x.Addr()) {
			match = tristate.Unknown
		} else if x.Contains(ip) {
			return tristate.No
		}
	}
	return match
}

func AttachFlowEvidence(path *PathReview, flows []Flow) {
	for _, flow := range flows {
		if flow.Source == path.Source && flow.Destination == path.Destination && flow.Protocol == path.Protocol && flow.DestinationPort == path.Port {
			path.Flows = append(path.Flows, flow)
		}
	}
	path.Unchecked = append(path.Unchecked, "Flow observations are matched by endpoint, protocol and destination port. Their timestamps and capture coverage must be reviewed; they do not establish current or future reachability")
}
