package reviewbundle

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/uknowpro/kubewiser/internal/buildinfo"
	"github.com/uknowpro/kubewiser/internal/manifest"
	"github.com/uknowpro/kubewiser/internal/network"
)

type GatePreview struct {
	SchemaVersion          string                `json:"schema_version"`
	EvaluatedAt            time.Time             `json:"evaluated_at"`
	Project                string                `json:"project"`
	Namespace              string                `json:"namespace"`
	ToolVersion            string                `json:"tool_version"`
	ToolCommit             string                `json:"tool_commit"`
	AnalysisRuleset        string                `json:"analysis_ruleset"`
	InputSetSHA256         string                `json:"input_set_sha256"`
	Inputs                 []InputDigest         `json:"inputs"`
	Reference              *GatePreviewReference `json:"reference,omitempty"`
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

type GatePreviewReference struct {
	Review                ReviewSnapshot `json:"review"`
	ExpectationVerified   bool           `json:"expectation_verified"`
	CurrentGateComparison string         `json:"current_gate_comparison"`
}

type GatePreviewOptions struct {
	Now         time.Time
	Review      string
	Expectation string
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
func (run Prepared) PreviewGate(ctx context.Context, filename string, options GatePreviewOptions) (GatePreview, error) {
	var result GatePreview
	if err := CheckContext(ctx); err != nil {
		return result, err
	}
	now := options.Now
	inputSHA := inputSetDigest(run.inputs)
	var reference *verifiedReview
	if options.Review != "" {
		ref, err := run.previewReference(ctx, options, inputSHA)
		if err != nil {
			return result, err
		}
		reference = &ref
		now = ref.EvaluatedAt
	} else if options.Expectation != "" {
		return result, fmt.Errorf("review preview-gate --expect requires --review with a ZIP archive")
	}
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
		if err := CheckContext(ctx); err != nil {
			return network.Comparison{}, err
		}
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
	result = GatePreview{
		SchemaVersion: SchemaVersion, Project: run.profile.Project, Namespace: run.profile.Namespace, EvaluatedAt: now.UTC(),
		ToolVersion: buildinfo.Version, ToolCommit: buildinfo.Commit, AnalysisRuleset: network.ReviewRuleset,
		InputSetSHA256: inputSHA, Inputs: slices.Clone(run.inputs),
		CurrentGateSHA256: currentSHA, ProposedGateSHA256: digest(proposedRaw),
		Current: outcome(current.Gate), Proposed: outcome(proposed.Gate),
		CurrentFailOn: run.gate.EffectiveFailOn(), ProposedFailOn: proposedPolicy.EffectiveFailOn(),
		Changes:          compareGatePaths(run.gate, proposedPolicy, current, proposed),
		ExceptionChanges: compareGateExceptions(run.gate, proposedPolicy, now),
		NewBlockingPaths: change.new, RemainingBlockingPaths: change.remaining, ResolvedBlockingPaths: change.resolved,
	}
	if reference != nil {
		result.Reference = &GatePreviewReference{
			Review: reference.reviewSnapshot(), ExpectationVerified: options.Expectation != "",
			CurrentGateComparison: comparePreviewReference(*reference, run.gate, current),
		}
	}
	return result, CheckContext(ctx)
}

func (run Prepared) previewReference(ctx context.Context, options GatePreviewOptions, inputSHA string) (verifiedReview, error) {
	var review verifiedReview
	var err error
	if options.Expectation != "" {
		review, err = openExpectedArchive(ctx, options.Review, options.Expectation)
	} else {
		review, err = openReview(ctx, options.Review)
	}
	if err != nil {
		return verifiedReview{}, fmt.Errorf("verify policy preview reference: %w", err)
	}
	if run.profile.Project != review.Project || run.profile.Namespace != review.Namespace ||
		inputSHA != inputSetDigest(review.Inputs) {
		return verifiedReview{}, fmt.Errorf("policy preview inputs differ from the saved review")
	}
	return review, nil
}

func comparePreviewReference(reference verifiedReview, policy network.GatePolicy, current network.Comparison) string {
	if reference.Candidate != outcome(current.Gate) {
		return "outcome_changed"
	}
	currentRows := policyPathRows(policy.Required, current.Rows)
	if currentRows == nil || reference.paths == nil {
		return "outcome_only"
	}
	if len(reference.paths) != len(currentRows) {
		return "decisions_changed"
	}
	referenceRows := make([]int, len(reference.paths))
	for i, path := range reference.paths {
		referenceRows[i] = path.row
	}
	if !maps.Equal(previewDecisionCounts(reference.gates[1], referenceRows), previewDecisionCounts(current.Gate, currentRows)) {
		return "decisions_changed"
	}
	return "matches"
}
