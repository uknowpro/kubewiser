package reviewbundle

import (
	"strings"
	"testing"

	"github.com/uknowpro/kubewiser/internal/network"
)

func TestBlockingDecisionSummaryEvidence(t *testing.T) {
	report := network.Comparison{
		Gate: &network.GateReport{Blocking: 2, Decisions: []network.GateDecision{
			{Row: 1, Condition: "target_policy_block", Decision: "blocking"},
			{Row: 2, Condition: "target_evidence_missing", Decision: "blocking"},
		}},
		Rows: []network.ComparedPath{
			{NextCheck: "review_target_network_policy", After: &network.EvaluatedDependency{
				Dependency: network.Dependency{Evidence: []network.Evidence{
					{Resource: "/Pod/demo/ignored", File: "ignored\npath", Line: 5},
					{Resource: "/Pod/demo/app", File: "helm:app/templates/부호|`name`.yaml", Line: 12},
				}},
				Policy: network.PolicyAssessment{Backends: []network.BackendPolicy{
					{Result: network.PolicyAllowed, Policies: []string{"demo/allow"}},
					{Result: network.PolicyDenied, Policies: []string{"demo/deny", "demo/deny"}},
					{Result: network.PolicyDenied, Policies: []string{"demo/isolated", "demo/extra"}},
				}},
			}},
			{NextCheck: "collect_target_evidence"},
		},
	}
	var summary strings.Builder
	writeBlockingDecisionSummary(&summary, "Candidate", "candidate.json", report)
	for _, want := range []string{
		"| 1 | `target_policy_block` | `review_target_network_policy` | `/Pod/demo/app` · `` helm:app/templates/부호\\|`name`.yaml:12 `` | `demo/deny`, `demo/isolated`, … |",
		"| 2 | `target_evidence_missing` | `collect_target_evidence` | — | — |",
	} {
		if !strings.Contains(summary.String(), want) {
			t.Fatalf("summary omitted %q: %s", want, summary.String())
		}
	}
	for _, hidden := range []string{"demo/allow", "demo/extra", "ignored"} {
		if strings.Contains(summary.String(), hidden) {
			t.Fatalf("summary included %q: %s", hidden, summary.String())
		}
	}
}

func TestEvidenceSummaryDistinguishesCoverage(t *testing.T) {
	before := network.EvaluatedEnvironment{Scope: network.InputScope{
		FlowSupplied: true,
		FlowCapture:  &network.FlowCaptureScope{Until: "2026-11-24T23:59:59Z"},
		FlowCoverage: &network.FlowCoverage{LossNotices: 1, ReportedLostEvents: 3, RelayGapNotices: 2},
	}}
	after := network.EvaluatedEnvironment{Scope: network.InputScope{
		FlowSupplied: true,
		FlowCapture:  &network.FlowCaptureScope{Since: "2026-11-25T00:00:00Z"},
	}}
	report, err := network.CompareInventory(before, after, network.CompareOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var summary strings.Builder
	writeEvidenceSummary(&summary, report)
	for _, want := range []string{"Partial capture (1 loss notices, 3 reported losses, 2 relay gaps) | No request observations",
		"requested Hubble capture windows do not overlap"} {
		if !strings.Contains(summary.String(), want) {
			t.Fatalf("summary omitted %q: %s", want, summary.String())
		}
	}
}
