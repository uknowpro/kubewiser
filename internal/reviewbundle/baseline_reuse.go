package reviewbundle

import (
	"maps"
	"slices"
	"strings"
	"time"
)

// BaselineReuse compares recorded prerequisites for reusing a verified baseline.
type BaselineReuse struct {
	Status        string   `json:"status"`
	Reasons       []string `json:"reasons"`
	ChangedInputs []string `json:"changed_inputs"`
}

func assessBaselineReuse(before, after Metadata) BaselineReuse {
	result := BaselineReuse{Status: "compatible", Reasons: []string{}, ChangedInputs: []string{}}
	if before.Project != after.Project || before.Namespace != after.Namespace {
		result.Reasons = append(result.Reasons, "review_scope_changed")
	}
	if before.GitHub == nil || after.GitHub == nil {
		result.Reasons = append(result.Reasons, "checkout_source_unverified")
	} else if !strings.EqualFold(before.GitHub.Repository, after.GitHub.Repository) {
		result.Reasons = append(result.Reasons, "repository_changed")
	}
	if before.BeforeRef != after.BeforeRef {
		result.Reasons = append(result.Reasons, "baseline_commit_changed")
	}
	if before.ToolCommit == "unknown" || after.ToolCommit == "unknown" {
		result.Reasons = append(result.Reasons, "analysis_build_unidentified")
	}
	if before.ToolCommit != after.ToolCommit || before.ToolVersion != after.ToolVersion {
		result.Reasons = append(result.Reasons, "analysis_tool_changed")
	}
	if before.EvaluatedAt.UTC().Format(time.DateOnly) != after.EvaluatedAt.UTC().Format(time.DateOnly) {
		result.Reasons = append(result.Reasons, "gate_date_changed")
	}

	left, right := baselineDigests(before), baselineDigests(after)
	roles := maps.Clone(left)
	maps.Copy(roles, right)
	for role := range roles {
		if left[role] != right[role] {
			result.ChangedInputs = append(result.ChangedInputs, role)
		}
	}
	slices.Sort(result.ChangedInputs)
	if len(result.ChangedInputs) != 0 {
		result.Reasons = append(result.Reasons, "baseline_inputs_changed")
	}
	if baselineRendering(before) != baselineRendering(after) {
		result.Reasons = append(result.Reasons, "baseline_rendering_changed")
	}
	if baselineReportDigest(before) != baselineReportDigest(after) {
		result.Reasons = append(result.Reasons, "baseline_report_changed")
	}
	if len(result.Reasons) != 0 {
		result.Status = "recheck"
	}
	return result
}

func baselineDigests(metadata Metadata) map[string]string {
	digests := make(map[string]string)
	for _, input := range metadata.Inputs {
		if input.Role == "profile" || input.Role == "gate" || strings.HasPrefix(input.Role, "before.") {
			digests[input.Role] = input.SHA256
		}
	}
	return digests
}

type baselineRenderer struct {
	helm     HelmEvidence
	external ExternalRenderEvidence
}

func baselineRendering(metadata Metadata) baselineRenderer {
	var renderer baselineRenderer
	for _, item := range metadata.Helm {
		if item.Environment == "before" {
			renderer.helm = item
		}
	}
	for _, item := range metadata.ExternalRenders {
		if item.Environment == "before" {
			renderer.external = item
		}
	}
	return renderer
}

func baselineReportDigest(metadata Metadata) string {
	for _, artifact := range metadata.Artifacts {
		if artifact.Name == "baseline.json" {
			return artifact.SHA256
		}
	}
	return ""
}
