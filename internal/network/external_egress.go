package network

import (
	"net/netip"
	"slices"

	"github.com/uknowpro/kubewiser/internal/tristate"
	netv1 "k8s.io/api/networking/v1"
)

func egressPolicyWork(policy netv1.NetworkPolicy) int {
	work := 1
	for _, rule := range policy.Spec.Egress {
		work += 1 + len(rule.Ports) + len(rule.To)
		for _, peer := range rule.To {
			if peer.IPBlock != nil {
				work += len(peer.IPBlock.Except)
			}
		}
	}
	return work
}

func assessExternalEgress(inventory evaluationInventory, scope InputScope, destination Endpoint, sources []evaluationPod,
	result PolicyAssessment, budget *evaluationBudget) PolicyAssessment {
	var ip netip.Addr
	if destination.Kind == IPEndpoint {
		ip, _ = netip.ParseAddr(destination.Name)
		ip = ip.Unmap()
		if !ip.IsGlobalUnicast() {
			result.Issues = append(result.Issues, "literal_ip_local_or_special_scope")
			return result
		}
		if inventory.clusterIPs[ip] {
			result.Issues = append(result.Issues, "literal_ip_matches_supplied_cluster_address")
			return result
		}
	}
	if len(sources) > 200 {
		result.CandidatePairs = len(sources)
		result.Issues = append(result.Issues, pathCombinationLimit)
		return result
	}
	for _, src := range sources {
		if !budget.consume(1 + inventory.egressWork[src.pod.Namespace]) {
			result.CandidatePairs = len(sources)
			result.Issues = append(result.Issues, policyEvaluationLimit)
			return result
		}
		row := BackendPolicy{Scope: PolicySourceEgress, Source: src.ref, Backend: destination.Name, Port: destination.Port,
			Ingress: PolicyUnknown, Egress: PolicyUnknown, Result: PolicyUnknown, UsesTemplate: src.template}
		if src.pod.Spec.HostNetwork {
			row.Issues = append(row.Issues, "source_host_network_cni_specific")
		} else {
			matchRule := func(ports []netv1.NetworkPolicyPort, peers []netv1.NetworkPolicyPeer, _ string) tristate.Value {
				port := matchPorts(ports, nil, destination.Protocol, destination.Port)
				if port == tristate.No {
					return port
				}
				return tristate.And(port, matchAddressPeers(peers, ip))
			}
			egress := evaluateDirection(inventory.policies[src.pod.Namespace], src.pod, false, matchRule, func(p netv1.NetworkPolicy) {
				row.Policies = append(row.Policies, namespaceName(p.Namespace, p.Name))
			})
			slices.Sort(row.Policies)
			row.Egress = state(egress)
			if egress == tristate.Unknown {
				row.Issues = append(row.Issues, "external_egress_destination_or_port_unresolved")
			}
			if scope.PoliciesKnown && !inventory.invalid && !inventory.unsupportedPolicy &&
				(scope.InputKind != "snapshot" || scope.Namespace == "" || scope.Namespace == src.pod.Namespace) {
				row.Result = row.Egress
			}
		}
		result.Backends = append(result.Backends, row)
	}
	result.summarizeBackends()
	if destination.Kind == HostEndpoint && result.Result == PolicyAllowed {
		result.Result = PolicyUnknown
	}
	return result
}

func matchAddressPeers(peers []netv1.NetworkPolicyPeer, ip netip.Addr) tristate.Value {
	if len(peers) == 0 {
		return tristate.Yes
	}
	result := tristate.No
	for _, peer := range peers {
		match := tristate.Unknown
		if peer.IPBlock != nil && peer.PodSelector == nil && peer.NamespaceSelector == nil {
			match = matchIPBlock(peer.IPBlock, ip)
		}
		result = tristate.Or(result, match)
		if result == tristate.Yes {
			break
		}
	}
	return result
}
