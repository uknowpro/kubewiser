package reviewbundle

import (
	"slices"

	"github.com/uknowpro/kubewiser/internal/network"
)

// GatePathChange refers to each policy's required list, with one-based indices.
type GatePathChange struct {
	CurrentRequiredIndex  int                   `json:"current_required_index,omitempty"`
	ProposedRequiredIndex int                   `json:"proposed_required_index,omitempty"`
	BlockingTransition    string                `json:"blocking_transition"`
	Current               []GatePreviewDecision `json:"current"`
	Proposed              []GatePreviewDecision `json:"proposed"`
	ExceptionNotesChanged bool                  `json:"exception_notes_changed,omitempty"`
}

type GatePreviewDecision struct {
	Condition          string `json:"condition"`
	Decision           string `json:"decision"`
	ExceptionPending   bool   `json:"exception_pending,omitempty"`
	ExceptionStartsOn  string `json:"exception_starts_on,omitempty"`
	ExceptionExpiresOn string `json:"exception_expires_on,omitempty"`
}

type previewPath struct {
	index          int
	blocking       bool
	decisions      []GatePreviewDecision
	exceptionNotes []exceptionNote
}

type exceptionNote struct {
	condition, owner, reason string
}

func compareGatePaths(currentPolicy, proposedPolicy network.GatePolicy, currentReport, proposedReport network.Comparison) []GatePathChange {
	current := indexGatePreview(currentPolicy, currentReport)
	proposed := indexGatePreview(proposedPolicy, proposedReport)
	paths := slices.Clone(currentPolicy.Required)
	for _, path := range proposedPolicy.Required {
		if _, alreadyRequired := current[path]; !alreadyRequired {
			paths = append(paths, path)
		}
	}
	changes := []GatePathChange{}
	for _, path := range paths {
		old, next := current[path], proposed[path]
		notesChanged := !slices.Equal(old.exceptionNotes, next.exceptionNotes)
		if (old.index == 0) == (next.index == 0) && slices.Equal(old.decisions, next.decisions) && !notesChanged {
			continue
		}
		transition := "none"
		switch {
		case old.blocking && next.blocking:
			transition = "remaining"
		case next.blocking:
			transition = "new"
		case old.blocking:
			transition = "resolved"
		}
		changes = append(changes, GatePathChange{
			CurrentRequiredIndex: old.index, ProposedRequiredIndex: next.index, BlockingTransition: transition,
			Current: append([]GatePreviewDecision{}, old.decisions...), Proposed: append([]GatePreviewDecision{}, next.decisions...),
			ExceptionNotesChanged: notesChanged,
		})
	}
	return changes
}

func indexGatePreview(policy network.GatePolicy, report network.Comparison) map[network.DependencyRef]previewPath {
	index := make(map[network.DependencyRef]previewPath, len(policy.Required))
	for i, path := range policy.Required {
		index[path] = previewPath{index: i + 1}
	}
	for _, decision := range report.Gate.Decisions {
		visible := GatePreviewDecision{Condition: decision.Condition, Decision: decision.Decision,
			ExceptionPending: decision.ExceptionPending, ExceptionStartsOn: decision.ExceptionStartsOn, ExceptionExpiresOn: decision.ExceptionExpiresOn}
		for _, path := range report.Rows[decision.Row-1].RequiredPaths {
			details := index[path]
			details.blocking = details.blocking || blocks(decision)
			details.decisions = append(details.decisions, visible)
			if decision.ExceptionOwner != "" || decision.ExceptionReason != "" {
				details.exceptionNotes = append(details.exceptionNotes, exceptionNote{decision.Condition, decision.ExceptionOwner, decision.ExceptionReason})
			}
			index[path] = details
		}
	}
	return index
}
