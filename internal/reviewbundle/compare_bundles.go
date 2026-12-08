package reviewbundle

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/uknowpro/kubewiser/internal/network"
)

// policyPathRows indexes a report by the positions of the paths in the input gate.
// A report can publish the positions without publishing network addresses.
func policyPathRows(required []network.DependencyRef, report []network.ComparedPath) []int {
	positions := make(map[network.DependencyRef]int, len(required))
	for i, path := range required {
		positions[path] = i
	}
	rows := make([]int, len(required))
	for i, row := range report {
		for _, path := range row.RequiredPaths {
			position, found := positions[path]
			if !found || rows[position] != 0 {
				return nil
			}
			rows[position] = i + 1
		}
	}
	for _, row := range rows {
		if row == 0 {
			return nil
		}
	}
	return rows
}

type bundleReport struct {
	AnalysisRuleset string              `json:"analysis_ruleset"`
	Version         string              `json:"schema_version"`
	Before          network.InputScope  `json:"before_scope"`
	After           network.InputScope  `json:"after_scope"`
	Gate            *network.GateReport `json:"gate"`
	Rows            []struct {
		Required  bool   `json:"required"`
		NextCheck string `json:"next_check"`
	} `json:"rows"`
	PathRows []int `json:"review_required_path_rows"`
}

type verifiedPath struct {
	row     int
	blocked bool
}

func (r bundleReport) verifiedPaths() ([]verifiedPath, error) {
	if r.PathRows == nil {
		return nil, nil
	}
	paths := make([]verifiedPath, len(r.PathRows))
	if len(paths) == 0 || len(paths) != r.Gate.RequiredRows {
		return nil, fmt.Errorf("required path count does not match the gate")
	}
	positions := make(map[int]int, len(paths))
	for i, row := range r.PathRows {
		if row < 1 || row > len(r.Rows) || !r.Rows[row-1].Required || positions[row] != 0 {
			return nil, fmt.Errorf("invalid required path row")
		}
		positions[row] = i + 1
		paths[i].row = row
	}
	for i, row := range r.Rows {
		if row.Required && positions[i+1] == 0 {
			return nil, fmt.Errorf("required row absent from the path index")
		}
	}
	blocking := 0
	for _, decision := range r.Gate.Decisions {
		pos := positions[decision.Row]
		if pos == 0 {
			return nil, fmt.Errorf("gate decision references an invalid required row")
		}
		if blocks(decision) {
			blocking++
			paths[pos-1].blocked = true
		} else if decision.Decision != "accepted_exception" {
			return nil, fmt.Errorf("invalid gate decision")
		}
	}
	if blocking != r.Gate.Blocking {
		return nil, fmt.Errorf("gate blocking count does not match the decisions")
	}
	return paths, nil
}

type ReviewSnapshot struct {
	ID              string     `json:"id"`
	Project         string     `json:"project"`
	Namespace       string     `json:"namespace"`
	EvaluatedAt     time.Time  `json:"evaluated_at"`
	BeforeRef       string     `json:"before_ref"`
	AfterRef        string     `json:"after_ref"`
	GateSHA256      string     `json:"gate_sha256"`
	ProfileSHA256   string     `json:"profile_sha256"`
	ToolVersion     string     `json:"tool_version"`
	ToolCommit      string     `json:"tool_commit"`
	AnalysisRuleset string     `json:"analysis_ruleset,omitempty"`
	Candidate       Outcome    `json:"candidate"`
	GitHub          *GitHubRun `json:"github,omitempty"`
}

type PathChange struct {
	PolicyPath int    `json:"policy_path"`
	BeforeRow  int    `json:"before_row"`
	AfterRow   int    `json:"after_row"`
	State      string `json:"state"`
}

type BundleComparison struct {
	SchemaVersion  string         `json:"schema_version"`
	Before         ReviewSnapshot `json:"before"`
	After          ReviewSnapshot `json:"after"`
	PathComparison string         `json:"path_comparison"`
	BaselineReuse  BaselineReuse  `json:"baseline_reuse"`
	Limitations    []string       `json:"limitations"`
	Changes        []PathChange   `json:"changes"`
	New            int            `json:"new"`
	Remaining      int            `json:"remaining"`
	Resolved       int            `json:"resolved"`
}

func DiffBundles(before, after string) (BundleComparison, error) {
	return DiffBundlesContext(context.Background(), before, after)
}

func DiffBundlesContext(ctx context.Context, before, after string) (BundleComparison, error) {
	a, err := openReview(ctx, before)
	if err != nil {
		return BundleComparison{}, fmt.Errorf("before review: %w", err)
	}
	b, err := openReview(ctx, after)
	if err != nil {
		return BundleComparison{}, fmt.Errorf("after review: %w", err)
	}
	result := BundleComparison{
		SchemaVersion: SchemaVersion, Before: a.reviewSnapshot(), After: b.reviewSnapshot(),
		PathComparison: "aggregate_only", BaselineReuse: assessBaselineReuse(a.Metadata, b.Metadata),
		Limitations: []string{}, Changes: []PathChange{},
	}
	switch {
	case a.Project != b.Project || a.Namespace != b.Namespace:
		result.Limitations = append(result.Limitations, "review_scope_changed")
	case a.GitHub != nil && b.GitHub != nil && !strings.EqualFold(a.GitHub.Repository, b.GitHub.Repository):
		result.Limitations = append(result.Limitations, "repository_changed")
	case result.Before.GateSHA256 != result.After.GateSHA256:
		result.Limitations = append(result.Limitations, "gate_changed")
	case a.paths == nil || b.paths == nil:
		result.Limitations = append(result.Limitations, "required_path_rows_unavailable")
	case len(a.paths) != len(b.paths):
		result.Limitations = append(result.Limitations, "required_path_count_changed")
	default:
		result.PathComparison = "same_gate"
		for i, path := range a.paths {
			other := b.paths[i]
			state := blockingPathState(path.blocked, other.blocked)
			switch state {
			case "remaining":
				result.Remaining++
			case "new":
				result.New++
			case "resolved":
				result.Resolved++
			default:
				continue
			}
			result.Changes = append(result.Changes, PathChange{
				PolicyPath: i + 1, BeforeRow: path.row, AfterRow: other.row, State: state,
			})
		}
	}
	if result.Before.ProfileSHA256 != result.After.ProfileSHA256 {
		result.Limitations = append(result.Limitations, "profile_changed")
	}
	if a.BeforeRef != b.BeforeRef {
		result.Limitations = append(result.Limitations, "baseline_commit_changed")
	}
	if a.ToolVersion != b.ToolVersion || a.ToolCommit != b.ToolCommit {
		result.Limitations = append(result.Limitations, "analysis_tool_changed")
	}
	if a.analysisRuleset != "" && b.analysisRuleset != "" && a.analysisRuleset != b.analysisRuleset {
		result.Limitations = append(result.Limitations, "analysis_ruleset_changed")
	}
	return result, CheckContext(ctx)
}

func (r verifiedReview) reviewSnapshot() ReviewSnapshot {
	result := ReviewSnapshot{ID: r.ID, Project: r.Project, Namespace: r.Namespace,
		EvaluatedAt: r.EvaluatedAt, BeforeRef: r.BeforeRef, AfterRef: r.AfterRef, ToolVersion: r.ToolVersion,
		ToolCommit: r.ToolCommit, AnalysisRuleset: r.analysisRuleset, Candidate: r.Candidate, GitHub: r.GitHub}
	for _, input := range r.Inputs {
		switch input.Role {
		case "profile":
			result.ProfileSHA256 = input.SHA256
		case "gate":
			result.GateSHA256 = input.SHA256
		}
	}
	return result
}

func openReview(ctx context.Context, filename string) (verifiedReview, error) {
	if err := CheckContext(ctx); err != nil {
		return verifiedReview{}, err
	}
	info, err := os.Stat(filename)
	if err != nil {
		return verifiedReview{}, err
	}
	if info.IsDir() {
		return verifyDirectory(ctx, filename)
	}
	return verifyArchive(ctx, filename)
}
