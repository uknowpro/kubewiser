package reviewbundle

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/uknowpro/kubewiser/internal/manifest"
	"github.com/uknowpro/kubewiser/internal/network"
)

type GatePreview struct {
	SchemaVersion          string                `json:"schema_version"`
	EvaluatedAt            time.Time             `json:"evaluated_at"`
	Project                string                `json:"project"`
	CurrentGateSHA256      string                `json:"current_gate_sha256"`
	ProposedGateSHA256     string                `json:"proposed_gate_sha256"`
	Current                Outcome               `json:"current"`
	Proposed               Outcome               `json:"proposed"`
	CurrentFailOn          []string              `json:"current_fail_on"`
	ProposedFailOn         []string              `json:"proposed_fail_on"`
	Changes                []GatePathChange      `json:"changes"`
	ExceptionChanges       []GateExceptionChange `json:"exception_changes,omitempty"`
	NewBlockingPaths       int                   `json:"new_blocking_paths"`
	RemainingBlockingPaths int                   `json:"remaining_blocking_paths"`
	ResolvedBlockingPaths  int                   `json:"resolved_blocking_paths"`
}

func readGate(raw []byte, namespace string) (network.GatePolicy, error) {
	var policy network.GatePolicy
	if err := strictJSON(raw, &policy); err != nil {
		return policy, fmt.Errorf("invalid gate JSON: %w", err)
	}
	if err := policy.Validate(); err != nil {
		return policy, err
	}
	for i, required := range policy.Required {
		if required.Workload.Namespace != namespace {
			return policy, fmt.Errorf("required[%d].workload.namespace must match the review namespace", i)
		}
	}
	return policy, nil
}

// PreviewGate evaluates both policies against the same prepared candidate.
func (run Prepared) PreviewGate(filename string, now time.Time) (GatePreview, error) {
	var result GatePreview
	root, err := os.OpenRoot(filepath.Dir(filename))
	if err != nil {
		return result, fmt.Errorf("open proposed gate directory")
	}
	defer root.Close()
	proposedRaw, err := readRegular(root, filepath.Base(filename), manifest.MaxFile)
	if err != nil {
		return result, fmt.Errorf("read proposed gate file")
	}
	proposedPolicy, err := readGate(proposedRaw, run.profile.Namespace)
	if err != nil {
		return result, err
	}
	compare := func(policy network.GatePolicy) (network.Comparison, error) {
		report, err := network.CompareInventory(run.before, run.after, network.CompareOptions{Required: policy.Required})
		if err == nil {
			network.ApplyGate(&report, policy, now)
		}
		return report, err
	}
	current, err := compare(run.gate)
	if err != nil {
		return result, err
	}
	proposed, err := compare(proposedPolicy)
	if err != nil {
		return result, err
	}
	var currentSHA string
	for _, input := range run.inputs {
		if input.Role == "gate" {
			currentSHA = input.SHA256
			break
		}
	}
	change := compareBlockingPaths(current, proposed)
	return GatePreview{
		SchemaVersion: SchemaVersion, Project: run.profile.Project, EvaluatedAt: now.UTC(),
		CurrentGateSHA256: currentSHA, ProposedGateSHA256: digest(proposedRaw),
		Current: outcome(current.Gate), Proposed: outcome(proposed.Gate),
		CurrentFailOn: run.gate.EffectiveFailOn(), ProposedFailOn: proposedPolicy.EffectiveFailOn(),
		Changes:          compareGatePaths(run.gate, proposedPolicy, current, proposed),
		ExceptionChanges: compareGateExceptions(run.gate, proposedPolicy, now),
		NewBlockingPaths: change.new, RemainingBlockingPaths: change.remaining, ResolvedBlockingPaths: change.resolved,
	}, nil
}
