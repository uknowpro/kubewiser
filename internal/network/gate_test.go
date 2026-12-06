package network

import (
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
	if result.Gate.Blocking != 0 || result.Gate.Decisions[0].Decision != "accepted_exception" {
		t.Fatalf("unexpected gate %+v", result.Gate)
	}
	ApplyGate(&result, policy, time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC))
	if result.Gate.Blocking != 1 || result.Gate.Decisions[0].Decision != "expired_exception" {
		t.Fatalf("unexpected gate %+v", result.Gate)
	}
	RedactExternalAddresses(&result)
	if result.Rows[0].After.Destination.Name != "[redacted]" || dep.Destination.Name != "remote.example" {
		t.Fatal("redaction leaked or mutated the input dependency")
	}
}
