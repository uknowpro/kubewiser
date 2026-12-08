package reviewbundle

import "github.com/uknowpro/kubewiser/internal/network"

type blockingPathChanges struct {
	new       int
	remaining int
	resolved  int
}

func compareBlockingPaths(baseline, candidate network.Comparison) blockingPathChanges {
	return countBlockingPathChanges(blockingPaths(baseline), blockingPaths(candidate))
}

func countBlockingPathChanges(before, after map[network.DependencyRef]bool) blockingPathChanges {
	var remaining int
	for path := range before {
		if after[path] {
			remaining++
		}
	}
	return blockingPathChanges{
		new: len(after) - remaining, remaining: remaining, resolved: len(before) - remaining,
	}
}

// reviewPathChanges returns a bounded sample in the input gate's required order.
func reviewPathChanges(required []network.DependencyRef, beforeRows, afterRows []int,
	before, after map[network.DependencyRef]bool, limit int) []PathChange {
	if limit < 1 || len(beforeRows) != len(required) || len(afterRows) != len(required) {
		return nil
	}
	var changes []PathChange
	for i, path := range required {
		if state := blockingPathState(before[path], after[path]); state != "" {
			changes = append(changes, PathChange{PolicyPath: i + 1, BeforeRow: beforeRows[i], AfterRow: afterRows[i], State: state})
			if len(changes) == limit {
				break
			}
		}
	}
	return changes
}

func blockingPathState(before, after bool) string {
	switch {
	case before && after:
		return "remaining"
	case after:
		return "new"
	case before:
		return "resolved"
	default:
		return ""
	}
}

func blockingPaths(report network.Comparison) map[network.DependencyRef]bool {
	paths := map[network.DependencyRef]bool{}
	for _, decision := range report.Gate.Decisions {
		if !blocks(decision) {
			continue
		}
		for _, path := range report.Rows[decision.Row-1].RequiredPaths {
			paths[path] = true
		}
	}
	return paths
}

func blocks(decision network.GateDecision) bool {
	return decision.Decision == "blocking" || decision.Decision == "expired_exception"
}
