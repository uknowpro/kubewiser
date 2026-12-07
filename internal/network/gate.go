package network

import (
	"fmt"
	"slices"
	"strings"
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
	Row                      int            `json:"row"`
	Condition                string         `json:"condition"`
	Decision                 string         `json:"decision"`
	ExceptionExpiresOn       string         `json:"exception_expires_on,omitempty"`
	ExceptionPath            *DependencyRef `json:"exception_path,omitempty"`
	ExceptionOwner           string         `json:"exception_owner,omitempty"`
	ExceptionReason          string         `json:"exception_reason,omitempty"`
	ExceptionDetailsRedacted bool           `json:"exception_details_redacted,omitempty"`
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

type gateExceptionKey struct {
	path      DependencyRef
	condition string
}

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
	seen := map[gateExceptionKey]bool{}
	for _, e := range p.Exceptions {
		id := gateExceptionKey{e.Path, e.Condition}
		_, err := time.Parse(time.DateOnly, e.ExpiresOn)
		if !required[e.Path] || !slices.Contains(validGateConditions, e.Condition) ||
			strings.TrimSpace(e.Owner) == "" || strings.TrimSpace(e.Reason) == "" || err != nil || seen[id] {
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
	exceptions := make(map[gateExceptionKey]GateException, len(policy.Exceptions))
	for _, exception := range policy.Exceptions {
		exceptions[gateExceptionKey{exception.Path, exception.Condition}] = exception
	}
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
			if exception := matchingGateException(row, condition, exceptions); exception.ExpiresOn != "" {
				decision.ExceptionPath = &exception.Path
				decision.ExceptionOwner = exception.Owner
				decision.ExceptionReason = exception.Reason
				decision.ExceptionExpiresOn = exception.ExpiresOn
				if exception.ExpiresOn >= today {
					decision.Decision = "accepted_exception"
				} else {
					decision.Decision = "expired_exception"
				}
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

func matchingGateException(row ComparedPath, condition string, exceptions map[gateExceptionKey]GateException) GateException {
	paths := row.RequiredPaths
	if len(paths) == 0 {
		for _, side := range []*EvaluatedDependency{row.Before, row.After} {
			if side != nil {
				paths = append(paths, DependencyRef{side.Workload, side.Destination})
			}
		}
	}
	var selected GateException
	for _, path := range paths {
		if exception, ok := exceptions[gateExceptionKey{path, condition}]; ok &&
			(exception.ExpiresOn > selected.ExpiresOn || exception.ExpiresOn == selected.ExpiresOn &&
				dependencyOrder(dependencyKey(exception.Path), dependencyKey(selected.Path)) < 0) {
			selected = exception
		}
	}
	return selected
}
