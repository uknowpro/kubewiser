package reviewbundle

import (
	"slices"
	"time"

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
		visible := previewDecision(decision)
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

func previewDecision(decision network.GateDecision) GatePreviewDecision {
	return GatePreviewDecision{Condition: decision.Condition, Decision: decision.Decision,
		ExceptionPending: decision.ExceptionPending, ExceptionStartsOn: decision.ExceptionStartsOn, ExceptionExpiresOn: decision.ExceptionExpiresOn}
}

type positionedGateDecision struct {
	requiredIndex int
	decision      GatePreviewDecision
}

func previewDecisionCounts(gate *network.GateReport, rows []int) map[positionedGateDecision]int {
	positions := make(map[int]int, len(rows))
	for i, row := range rows {
		positions[row] = i + 1
	}
	result := make(map[positionedGateDecision]int, len(gate.Decisions))
	for _, decision := range gate.Decisions {
		result[positionedGateDecision{requiredIndex: positions[decision.Row], decision: previewDecision(decision)}]++
	}
	return result
}

// GateExceptionChange traces a declaration by its required path and gate condition.
type GateExceptionChange struct {
	Condition    string                `json:"condition"`
	Current      *GatePreviewException `json:"current,omitempty"`
	Proposed     *GatePreviewException `json:"proposed,omitempty"`
	NotesChanged bool                  `json:"exception_notes_changed,omitempty"`
}

type GatePreviewException struct {
	ExceptionIndex int    `json:"exception_index"`
	RequiredIndex  int    `json:"required_index"`
	StartsOn       string `json:"starts_on,omitempty"`
	ExpiresOn      string `json:"expires_on"`
	Status         string `json:"status"`
}

type previewExceptionKey struct {
	path      network.DependencyRef
	condition string
}

type indexedPreviewException struct {
	exception network.GateException
	index     int
	required  int
}

func (e indexedPreviewException) snapshot(now time.Time) *GatePreviewException {
	if e.index == 0 {
		return nil
	}
	return &GatePreviewException{
		ExceptionIndex: e.index, RequiredIndex: e.required,
		StartsOn: e.exception.StartsOn, ExpiresOn: e.exception.ExpiresOn, Status: e.exception.StatusAt(now),
	}
}

func compareGateExceptions(currentPolicy, proposedPolicy network.GatePolicy, now time.Time) []GateExceptionChange {
	if len(currentPolicy.Exceptions) == 0 && len(proposedPolicy.Exceptions) == 0 {
		return nil
	}
	current := indexGateExceptions(currentPolicy)
	proposed := indexGateExceptions(proposedPolicy)
	var changes []GateExceptionChange
	record := func(key previewExceptionKey) {
		old, next := current[key], proposed[key]
		if old.exception == next.exception {
			return
		}
		changes = append(changes, GateExceptionChange{
			Condition: key.condition, Current: old.snapshot(now), Proposed: next.snapshot(now),
			NotesChanged: old.index != 0 && next.index != 0 &&
				(old.exception.Owner != next.exception.Owner || old.exception.Reason != next.exception.Reason),
		})
	}
	for _, e := range currentPolicy.Exceptions {
		record(previewExceptionKey{path: e.Path, condition: e.Condition})
	}
	for _, e := range proposedPolicy.Exceptions {
		key := previewExceptionKey{path: e.Path, condition: e.Condition}
		if _, found := current[key]; !found {
			record(key)
		}
	}
	return changes
}

func indexGateExceptions(policy network.GatePolicy) map[previewExceptionKey]indexedPreviewException {
	index := make(map[previewExceptionKey]indexedPreviewException, len(policy.Exceptions))
	if len(policy.Exceptions) == 0 {
		return index
	}
	required := make(map[network.DependencyRef]int, len(policy.Required))
	for i, path := range policy.Required {
		required[path] = i + 1
	}
	for i, e := range policy.Exceptions {
		key := previewExceptionKey{path: e.Path, condition: e.Condition}
		index[key] = indexedPreviewException{exception: e, index: i + 1, required: required[e.Path]}
	}
	return index
}
