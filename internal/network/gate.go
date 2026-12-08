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
	StartsOn  string        `json:"starts_on,omitempty"`
	ExpiresOn string        `json:"expires_on"`
}

type GateDecision struct {
	Row                      int            `json:"row"`
	Condition                string         `json:"condition"`
	Decision                 string         `json:"decision"`
	ExceptionStartsOn        string         `json:"exception_starts_on,omitempty"`
	ExceptionExpiresOn       string         `json:"exception_expires_on,omitempty"`
	ExceptionPending         bool           `json:"exception_pending,omitempty"`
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
		return fmt.Errorf("required must contain at least one dependency")
	}
	required := map[DependencyRef]bool{}
	for i, ref := range p.Required {
		switch {
		case !validWorkload(ref.Workload):
			return fmt.Errorf("required[%d].workload is invalid", i)
		case !validEndpoint(ref.Destination):
			return fmt.Errorf("required[%d].destination is invalid", i)
		case required[ref]:
			return fmt.Errorf("required[%d] duplicates a required dependency", i)
		}
		required[ref] = true
	}
	conditions := map[string]bool{}
	for i, c := range p.FailOn {
		if !slices.Contains(validGateConditions, c) {
			return fmt.Errorf("fail_on[%d] is not a supported gate condition", i)
		}
		if conditions[c] {
			return fmt.Errorf("fail_on[%d] duplicates a gate condition", i)
		}
		conditions[c] = true
	}
	seen := map[gateExceptionKey]bool{}
	for i, e := range p.Exceptions {
		id := gateExceptionKey{e.Path, e.Condition}
		switch {
		case !required[e.Path]:
			return fmt.Errorf("exceptions[%d].path must be a required dependency", i)
		case !slices.Contains(validGateConditions, e.Condition):
			return fmt.Errorf("exceptions[%d].condition is not a supported gate condition", i)
		case strings.TrimSpace(e.Owner) == "":
			return fmt.Errorf("exceptions[%d].owner is required", i)
		case strings.TrimSpace(e.Reason) == "":
			return fmt.Errorf("exceptions[%d].reason is required", i)
		case seen[id]:
			return fmt.Errorf("exceptions[%d] duplicates an exception for the same dependency and condition", i)
		}
		if _, err := time.Parse(time.DateOnly, e.ExpiresOn); err != nil {
			return fmt.Errorf("exceptions[%d].expires_on must be a UTC date in YYYY-MM-DD format", i)
		}
		if e.StartsOn != "" {
			if _, err := time.Parse(time.DateOnly, e.StartsOn); err != nil {
				return fmt.Errorf("exceptions[%d].starts_on must be a UTC date in YYYY-MM-DD format", i)
			}
			if e.StartsOn > e.ExpiresOn {
				return fmt.Errorf("exceptions[%d].starts_on must be on or before expires_on", i)
			}
		}
		seen[id] = true
	}
	return nil
}

// EffectiveFailOn returns the configured blocking conditions or the defaults.
func (p GatePolicy) EffectiveFailOn() []string {
	if len(p.FailOn) == 0 {
		return slices.Clone(validGateConditions[:4])
	}
	return slices.Clone(p.FailOn)
}

func ApplyGate(report *Comparison, policy GatePolicy, now time.Time) {
	failOn := policy.EffectiveFailOn()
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
			if exception := matchingGateException(row, condition, today, exceptions); exception.ExpiresOn != "" {
				decision.ExceptionPath = &exception.Path
				decision.ExceptionOwner = exception.Owner
				decision.ExceptionReason = exception.Reason
				decision.ExceptionStartsOn = exception.StartsOn
				decision.ExceptionExpiresOn = exception.ExpiresOn
				switch exception.state(today) {
				case exceptionActive:
					decision.Decision = "accepted_exception"
				case exceptionPending:
					decision.ExceptionPending = true
				case exceptionExpired:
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

type exceptionState int

const (
	exceptionAbsent exceptionState = iota
	exceptionExpired
	exceptionPending
	exceptionActive
)

// StatusAt reports the exception's state on the given UTC date.
func (e GateException) StatusAt(now time.Time) string {
	switch e.state(now.UTC().Format(time.DateOnly)) {
	case exceptionActive:
		return "active"
	case exceptionPending:
		return "pending"
	case exceptionExpired:
		return "expired"
	default:
		return ""
	}
}

func (e GateException) state(today string) exceptionState {
	switch {
	case e.ExpiresOn == "":
		return exceptionAbsent
	case e.ExpiresOn < today:
		return exceptionExpired
	case e.StartsOn > today:
		return exceptionPending
	default:
		return exceptionActive
	}
}

func matchingGateException(row ComparedPath, condition, today string, exceptions map[gateExceptionKey]GateException) GateException {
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
		exception, ok := exceptions[gateExceptionKey{path, condition}]
		if !ok {
			continue
		}
		state, selectedState := exception.state(today), selected.state(today)
		if state > selectedState || state == selectedState &&
			(exception.ExpiresOn > selected.ExpiresOn || exception.ExpiresOn == selected.ExpiresOn &&
				dependencyOrder(dependencyKey(exception.Path), dependencyKey(selected.Path)) < 0) {
			selected = exception
		}
	}
	return selected
}
