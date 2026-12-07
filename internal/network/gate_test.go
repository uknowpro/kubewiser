package network

import (
	"slices"
	"testing"
	"time"
)

func TestGateExpiredExceptionAndRedaction(t *testing.T) {
	ref := DependencyRef{Workload: Workload{Kind: "Pod", Namespace: "demo", Name: "app"},
		Destination: Endpoint{Kind: HostEndpoint, Name: "remote.example", Port: 443, Protocol: "TCP"}}
	policy := GatePolicy{Required: []DependencyRef{ref}, Exceptions: []GateException{{Path: ref, Condition: gateMissing, Owner: "team", Reason: "staging", ExpiresOn: "2026-12-06"}}}
	if err := policy.Validate(); err != nil {
		t.Fatal(err)
	}
	dep := &EvaluatedDependency{Dependency: Dependency{Workload: ref.Workload, Destination: ref.Destination}, Policy: PolicyAssessment{Result: PolicyUnknown}}
	result := Comparison{Rows: []ComparedPath{{After: dep, Required: true, Status: "needs_target_evidence"}}}
	ApplyGate(&result, policy, time.Date(2026, 12, 6, 23, 59, 0, 0, time.UTC))
	decision := result.Gate.Decisions[0]
	if result.Gate.Blocking != 0 || decision.Decision != "accepted_exception" || decision.ExceptionPath == nil ||
		*decision.ExceptionPath != ref || decision.ExceptionOwner != "team" || decision.ExceptionReason != "staging" {
		t.Fatalf("unexpected gate %+v", result.Gate)
	}
	ApplyGate(&result, policy, time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC))
	if result.Gate.Blocking != 1 || result.Gate.Decisions[0].Decision != "expired_exception" {
		t.Fatalf("unexpected gate %+v", result.Gate)
	}
	outOfScope := policy.Exceptions[0]
	outOfScope.Path.Destination.Port = 8443
	if err := (GatePolicy{Required: []DependencyRef{ref}, Exceptions: []GateException{outOfScope}}).Validate(); err == nil {
		t.Fatal("exception for another port was accepted")
	}
	RedactExternalAddresses(&result)
	shared := result.Gate.Decisions[0]
	if result.Rows[0].After.Destination.Name != "[redacted]" || dep.Destination.Name != "remote.example" ||
		shared.ExceptionPath == nil || shared.ExceptionPath.Destination.Name != "[redacted]" ||
		!shared.ExceptionDetailsRedacted || shared.ExceptionOwner != "" || shared.ExceptionReason != "" ||
		shared.ExceptionExpiresOn != "2026-12-06" || decision.ExceptionPath.Destination.Name != "remote.example" {
		t.Fatal("redaction leaked or mutated the input dependency")
	}
}

func TestMappedAliasExceptionsUseLatestExpiry(t *testing.T) {
	source := DependencyRef{Workload: Workload{Kind: "Pod", Namespace: "legacy", Name: "app"},
		Destination: Endpoint{Kind: HostEndpoint, Name: "old.example", Port: 443, Protocol: "TCP"}}
	target := DependencyRef{Workload: Workload{Kind: "Pod", Namespace: "demo", Name: "app"},
		Destination: Endpoint{Kind: HostEndpoint, Name: "new.example", Port: 443, Protocol: "TCP"}}
	row := ComparedPath{After: &EvaluatedDependency{Policy: PolicyAssessment{Result: PolicyAllowed}},
		Required: true, RequiredPaths: []DependencyRef{source, target}, Status: "cannot_compare"}
	policy := GatePolicy{Required: []DependencyRef{source, target}, Exceptions: []GateException{
		{Path: source, Condition: gateIncomparable, Owner: "old-team", Reason: "old approval", ExpiresOn: "2026-12-06"},
		{Path: target, Condition: gateIncomparable, Owner: "new-team", Reason: "current approval", ExpiresOn: "2026-12-08"},
	}}
	if err := policy.Validate(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		report := Comparison{Rows: []ComparedPath{row}}
		ApplyGate(&report, policy, time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC))
		first := report.Gate.Decisions[0]
		if report.Gate.Blocking != 0 || first.ExceptionPath == nil || *first.ExceptionPath != target || first.ExceptionOwner != "new-team" {
			t.Fatalf("exception chosen by input order: %+v", report.Gate)
		}
		slices.Reverse(policy.Exceptions)
	}
	policy.Exceptions[0].Owner = "  "
	if err := policy.Validate(); err == nil {
		t.Fatal("whitespace-only exception owner accepted")
	}
}

func TestAddressAliasesPreserveEvidenceLinks(t *testing.T) {
	const pod = "demo/backend"
	service := &EvaluatedDependency{
		Dependency: Dependency{
			Destination:  Endpoint{Kind: ServiceEndpoint, Namespace: "demo", Name: "backend", Port: 80, Protocol: "TCP"},
			Observations: []Flow{{Source: "demo/client", Destination: pod, DestinationPort: 8080, Count: 7}},
		},
		Policy: PolicyAssessment{Result: PolicyDenied, Backends: []BackendPolicy{{Source: "demo/client", Backend: pod, Port: 8080, Result: PolicyDenied}}},
	}
	ip := &EvaluatedDependency{Dependency: Dependency{
		Destination:  Endpoint{Kind: IPEndpoint, Name: "10.0.0.20", Port: 80, Protocol: "TCP"},
		Observations: []Flow{{Source: "demo/client", Destination: "::ffff:10.0.0.20"}},
	}}
	report := Comparison{Rows: []ComparedPath{{Before: service, After: service}, {After: ip}}}
	RedactComparisonAddresses(&report)
	first, second := report.Rows[0].Before, report.Rows[0].After
	address := first.Destination.Name
	backend := first.Policy.Backends[0].Backend
	if address == service.Destination.Name || first.Destination.Namespace != "" || address != second.Destination.Name ||
		address == backend || backend == pod || backend != second.Observations[0].Destination ||
		first.Policy.Backends[0].Source != second.Observations[0].Source || first.Observations[0].Count != 7 ||
		first.Policy.Result != PolicyDenied || first.Policy.Backends[0].Port != 8080 {
		t.Fatalf("redaction changed evidence links or results: %+v %+v", first, second)
	}
	if redacted := report.Rows[1].After; redacted.Destination.Name == ip.Destination.Name ||
		redacted.Destination.Name != redacted.Observations[0].Destination || redacted.Observations[0].Source != first.Observations[0].Source {
		t.Fatalf("redaction did not link normalized IP and source: %+v", redacted)
	}
	if service.Destination.Namespace != "demo" || service.Policy.Backends[0].Backend != pod || service.Observations[0].Destination != pod {
		t.Fatal("redaction mutated input dependency")
	}
}
