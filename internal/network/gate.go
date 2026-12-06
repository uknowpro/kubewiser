package network

import (
	"fmt"
	"net/netip"
	"slices"
	"time"
)

type GatePolicy struct {
	Required   []DependencyRef `json:"required"`
	FailOn     []string        `json:"fail_on,omitempty"`
	Exceptions []GateException `json:"exceptions,omitempty"`
}

type GateException struct {
	Path      DependencyRef `json:"path"`
	Condition string        `json:"condition"`
	Owner     string        `json:"owner"`
	Reason    string        `json:"reason"`
	ExpiresOn string        `json:"expires_on"`
}

type GateDecision struct {
	Row                int    `json:"row"`
	Condition          string `json:"condition"`
	Decision           string `json:"decision"`
	ExceptionExpiresOn string `json:"exception_expires_on,omitempty"`
}

type GateReport struct {
	Status       string         `json:"status"`
	RequiredRows int            `json:"required_rows"`
	Blocking     int            `json:"blocking"`
	Decisions    []GateDecision `json:"decisions"`
}

const (
	gateBlocked      = "target_policy_block"
	gatePartial      = "partial_backend_block"
	gateMissing      = "target_evidence_missing"
	gateIncomparable = "cannot_compare"
	gateObservedDrop = "target_observed_drop"
)

var validGateConditions = []string{gateBlocked, gatePartial, gateMissing, gateIncomparable, gateObservedDrop}

func (p GatePolicy) Validate() error {
	if len(p.Required) == 0 {
		return fmt.Errorf("CI gate requires at least one declared required dependency")
	}
	required := map[DependencyRef]bool{}
	for _, ref := range p.Required {
		if !validWorkload(ref.Workload) || !validEndpoint(ref.Destination) || required[ref] {
			return fmt.Errorf("invalid or duplicate required CI dependency")
		}
		required[ref] = true
	}
	conditions := map[string]bool{}
	for _, c := range p.FailOn {
		if !slices.Contains(validGateConditions, c) || conditions[c] {
			return fmt.Errorf("invalid or duplicate CI gate condition")
		}
		conditions[c] = true
	}
	type key struct {
		path      DependencyRef
		condition string
	}
	seen := map[key]bool{}
	for _, e := range p.Exceptions {
		id := key{e.Path, e.Condition}
		_, err := time.Parse(time.DateOnly, e.ExpiresOn)
		if !required[e.Path] || !slices.Contains(validGateConditions, e.Condition) || e.Owner == "" || e.Reason == "" || err != nil || seen[id] {
			return fmt.Errorf("invalid, duplicate or out-of-scope CI exception")
		}
		seen[id] = true
	}
	return nil
}

func ApplyGate(report *Comparison, policy GatePolicy, now time.Time) {
	failOn := policy.FailOn
	if len(failOn) == 0 {
		failOn = validGateConditions[:4]
	}
	gate := GateReport{Status: "passed", Decisions: []GateDecision{}}
	today := now.UTC().Format(time.DateOnly)
	for i, row := range report.Rows {
		if !row.Required {
			continue
		}
		gate.RequiredRows++
		for _, condition := range gateConditions(row) {
			if !slices.Contains(failOn, condition) {
				continue
			}
			decision := GateDecision{Row: i + 1, Condition: condition, Decision: "blocking"}
			for _, exception := range policy.Exceptions {
				if exception.Condition != condition || !pathMatches(row, exception.Path) {
					continue
				}
				decision.ExceptionExpiresOn = exception.ExpiresOn
				if exception.ExpiresOn >= today {
					decision.Decision = "accepted_exception"
				} else {
					decision.Decision = "expired_exception"
				}
				break
			}
			if decision.Decision != "accepted_exception" {
				gate.Blocking++
			}
			gate.Decisions = append(gate.Decisions, decision)
		}
	}
	if gate.Blocking > 0 {
		gate.Status = "failed"
	}
	report.Gate = &gate
}

func gateConditions(row ComparedPath) []string {
	var result []string
	if row.Status == "cannot_compare" {
		result = append(result, gateIncomparable)
	}
	switch {
	case row.After == nil || row.After.Policy.Result == PolicyUnknown:
		result = append(result, gateMissing)
	case row.After.Policy.Result == PolicyDenied:
		result = append(result, gateBlocked)
	case row.After.Policy.Result == PolicyMixed:
		result = append(result, gatePartial)
	}
	if row.AfterObservation == "observed_dropped" || row.AfterObservation == "observed_mixed" {
		result = append(result, gateObservedDrop)
	}
	return result
}

func pathMatches(row ComparedPath, path DependencyRef) bool {
	for _, side := range []*EvaluatedDependency{row.Before, row.After} {
		if side != nil && side.Workload == path.Workload && side.Destination == path.Destination {
			return true
		}
	}
	return false
}

// RedactExternalAddresses is applied to a copy after evaluation and matching.
func RedactExternalAddresses(report *Comparison) {
	for i := range report.Rows {
		row := &report.Rows[i]
		row.Before = redactSide(row.Before)
		row.After = redactSide(row.After)
	}
}

func redactSide(side *EvaluatedDependency) *EvaluatedDependency {
	if side == nil {
		return nil
	}
	copy := *side
	if side.Destination.Kind == HostEndpoint || side.Destination.Kind == IPEndpoint {
		copy.Destination.Name = "[redacted]"
	}
	copy.Observations = slices.Clone(side.Observations)
	for i := range copy.Observations {
		flow := &copy.Observations[i]
		if _, err := netip.ParseAddr(flow.Source); err == nil {
			flow.Source = "[redacted]"
		}
		if _, err := netip.ParseAddr(flow.Destination); err == nil {
			flow.Destination = "[redacted]"
		}
	}
	return &copy
}
