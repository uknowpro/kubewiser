package reviewbundle

import "github.com/uknowpro/kubewiser/internal/network"

type blockingPathChanges struct {
	new       int
	remaining int
	resolved  int
}

func compareBlockingPaths(baseline, candidate network.Comparison) blockingPathChanges {
	before := blockingPaths(baseline)
	after := blockingPaths(candidate)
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
