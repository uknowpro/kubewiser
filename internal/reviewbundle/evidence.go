package reviewbundle

import (
	"fmt"
	"io"
	"time"

	"github.com/uknowpro/kubewiser/internal/network"
)

func writeEvidenceSummary(w io.Writer, report network.Comparison) {
	fmt.Fprint(w, "\n| Saved Hubble evidence | Before | After |\n| --- | --- | --- |\n")
	before, after := 0, 0
	for _, row := range report.Rows {
		if row.Before != nil {
			before += len(row.Before.Observations)
		}
		if row.After != nil {
			after += len(row.After.Observations)
		}
	}
	fmt.Fprintf(w, "| Coverage | %s | %s |\n",
		flowEvidenceState(report.Before, before+report.BeforeUnassignedFlows),
		flowEvidenceState(report.After, after+report.AfterUnassignedFlows))
	fmt.Fprintf(w, "| Observed interval | %s | %s |\n", observedInterval(report.Before), observedInterval(report.After))
	fmt.Fprintf(w, "| Unassigned groups | %d | %d |\n", report.BeforeUnassignedFlows, report.AfterUnassignedFlows)
	if disjointCaptureWindows(report.Before.FlowCapture, report.After.FlowCapture) {
		fmt.Fprint(w, "\nThe requested Hubble capture windows do not overlap. Review observation coverage for each side.\n")
	}
	fmt.Fprint(w, "\nDNS, routing and end-to-end connectivity require target environment evidence.\n")
}

func flowEvidenceState(scope network.InputScope, groups int) string {
	switch {
	case !scope.FlowSupplied:
		return "No flow input"
	case scope.FlowCoverage != nil:
		return fmt.Sprintf("Partial capture (%d loss notices, %d reported losses, %d relay gaps)",
			scope.FlowCoverage.LossNotices, scope.FlowCoverage.ReportedLostEvents, scope.FlowCoverage.RelayGapNotices)
	case groups == 0:
		return "No request observations"
	default:
		return "Request observations supplied"
	}
}

func observedInterval(scope network.InputScope) string {
	if scope.FirstObserved == "" || scope.LastObserved == "" {
		return "—"
	}
	return scope.FirstObserved + " – " + scope.LastObserved
}

func disjointCaptureWindows(before, after *network.FlowCaptureScope) bool {
	if before == nil || after == nil {
		return false
	}
	earlier := func(end, start string) bool {
		last, err1 := time.Parse(time.RFC3339Nano, end)
		first, err2 := time.Parse(time.RFC3339Nano, start)
		return err1 == nil && err2 == nil && last.Before(first)
	}
	return earlier(before.Until, after.Since) || earlier(after.Until, before.Since)
}
