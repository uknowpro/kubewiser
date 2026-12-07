package network

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

// RedactExternalAddresses hides declared hosts and IPs and observed IPs after evaluation.
func RedactExternalAddresses(report *Comparison) {
	redactComparison(report, nil)
}

// RedactComparisonAddresses replaces address fields with aliases local to the comparison.
func RedactComparisonAddresses(report *Comparison) {
	redactComparison(report, make(addressAliases))
}

// RedactDiscoveryAddresses replaces address fields with aliases local to the inventory.
func RedactDiscoveryAddresses(report *EvaluatedEnvironment) {
	redactCaptureFilters(&report.Scope)
	aliases := make(addressAliases)
	for i := range report.Dependencies {
		report.Dependencies[i] = *redactDependency(&report.Dependencies[i], aliases)
	}
}

type addressAliases map[[2]string]string

func (a addressAliases) alias(kind, identity string) string {
	key := [2]string{kind, identity}
	if a[key] == "" {
		a[key] = fmt.Sprintf("[address %d]", len(a)+1)
	}
	return a[key]
}

func (a addressAliases) observed(ref string) string {
	if ref == "" {
		return ref
	}
	if ip, err := netip.ParseAddr(ref); err == nil {
		if a == nil {
			return "[redacted]"
		}
		return a.alias(IPEndpoint, ip.Unmap().String())
	}
	if a == nil {
		return ref
	}
	if strings.Count(ref, "/") == 1 {
		return a.alias(PodEndpoint, ref)
	}
	return a.alias("backend", ref)
}

func redactComparison(report *Comparison, aliases addressAliases) {
	redactCaptureFilters(&report.Before)
	redactCaptureFilters(&report.After)
	for i := range report.Rows {
		row := &report.Rows[i]
		row.Before = redactDependency(row.Before, aliases)
		row.After = redactDependency(row.After, aliases)
		row.RequiredPaths = slices.Clone(row.RequiredPaths)
		for j := range row.RequiredPaths {
			redactEndpoint(&row.RequiredPaths[j].Destination, aliases)
		}
	}
	if report.Gate != nil {
		gate := *report.Gate
		gate.Decisions = slices.Clone(gate.Decisions)
		for i := range gate.Decisions {
			decision := &gate.Decisions[i]
			if decision.ExceptionPath != nil {
				path := *decision.ExceptionPath
				redactEndpoint(&path.Destination, aliases)
				decision.ExceptionPath = &path
			}
			if decision.ExceptionOwner != "" || decision.ExceptionReason != "" {
				decision.ExceptionDetailsRedacted = true
				decision.ExceptionOwner, decision.ExceptionReason = "", ""
			}
		}
		report.Gate = &gate
	}
}

func redactCaptureFilters(scope *InputScope) {
	capture := scope.FlowCapture
	if capture == nil || len(capture.Allowlist) == 0 && len(capture.Denylist) == 0 {
		return
	}
	copy := *capture
	copy.RedactedFilters = &FlowFilterCounts{Allowlist: len(copy.Allowlist), Denylist: len(copy.Denylist)}
	if len(copy.Allowlist) > 0 {
		copy.Allowlist = nil
	}
	if len(copy.Denylist) > 0 {
		copy.Denylist = nil
	}
	scope.FlowCapture = &copy
}

func redactDependency(side *EvaluatedDependency, aliases addressAliases) *EvaluatedDependency {
	if side == nil {
		return nil
	}
	redacted := *side
	redactEndpoint(&redacted.Destination, aliases)
	if aliases != nil || side.Destination.Kind == HostEndpoint || side.Destination.Kind == IPEndpoint {
		redacted.Policy.Backends = slices.Clone(side.Policy.Backends)
		for i := range redacted.Policy.Backends {
			pair := &redacted.Policy.Backends[i]
			if pair.Scope == PolicySourceEgress {
				pair.Backend = redacted.Destination.Name
			} else if aliases != nil {
				pair.Backend = aliases.observed(pair.Backend)
			}
			if aliases != nil {
				pair.Source = aliases.observed(pair.Source)
			}
		}
	}
	redacted.Observations = slices.Clone(side.Observations)
	for i := range redacted.Observations {
		flow := &redacted.Observations[i]
		flow.Source, flow.Destination = aliases.observed(flow.Source), aliases.observed(flow.Destination)
	}
	return &redacted
}

func redactEndpoint(dest *Endpoint, aliases addressAliases) {
	if aliases != nil {
		identity := dest.Name
		if dest.Namespace != "" {
			identity = namespaceName(dest.Namespace, dest.Name)
		}
		dest.Name, dest.Namespace = aliases.alias(dest.Kind, identity), ""
	} else if dest.Kind == HostEndpoint || dest.Kind == IPEndpoint {
		dest.Name = "[redacted]"
	}
}
