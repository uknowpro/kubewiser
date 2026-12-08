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
	fmt.Fprintf(w, "| Requested capture | %s | %s |\n", requestedCapture(report.Before), requestedCapture(report.After))
	if report.Before.FlowRecords != nil || report.After.FlowRecords != nil {
		fmt.Fprintf(w, "| Records / flow records / flow groups | %s | %s |\n", recordCounts(report.Before), recordCounts(report.After))
		fmt.Fprintf(w, "| Reply records ignored | %s | %s |\n", countEvidence(report.Before, func(c network.FlowRecordCounts) int { return c.ReplyRecordsIgnored }),
			countEvidence(report.After, func(c network.FlowRecordCounts) int { return c.ReplyRecordsIgnored }))
		fmt.Fprintf(w, "| Flow records without timestamps | %s | %s |\n", countEvidence(report.Before, func(c network.FlowRecordCounts) int { return c.MissingTimestamp }),
			countEvidence(report.After, func(c network.FlowRecordCounts) int { return c.MissingTimestamp }))
		fmt.Fprintf(w, "| Coverage events | %s | %s |\n", countEvidence(report.Before, func(c network.FlowRecordCounts) int { return c.CoverageEvents }),
			countEvidence(report.After, func(c network.FlowRecordCounts) int { return c.CoverageEvents }))
		fmt.Fprintf(w, "| Flow records without a supported destination port | %s | %s |\n", countEvidence(report.Before, func(c network.FlowRecordCounts) int { return c.MissingTransport }),
			countEvidence(report.After, func(c network.FlowRecordCounts) int { return c.MissingTransport }))
	}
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
	case scope.FlowRecords != nil && scope.FlowRecords.Records == 0:
		return "Empty capture"
	case groups == 0:
		return "No request observations"
	default:
		return "Request observations supplied"
	}
}

func recordCounts(scope network.InputScope) string {
	if c := scope.FlowRecords; c != nil {
		return fmt.Sprintf("%d / %d / %d", c.Records, c.FlowRecords, c.FlowGroups)
	}
	return "—"
}

func countEvidence(scope network.InputScope, value func(network.FlowRecordCounts) int) string {
	if c := scope.FlowRecords; c != nil {
		return fmt.Sprint(value(*c))
	}
	return "—"
}

func requestedCapture(scope network.InputScope) string {
	c := scope.FlowCapture
	if c == nil {
		return "—"
	}
	namespace := c.SourceNamespace
	if namespace == "" {
		namespace = "source namespace unspecified"
	}
	switch {
	case c.Number > 0:
		return fmt.Sprintf("%s · %d requested records", namespace, c.Number)
	case c.Since != "" || c.Until != "":
		since, until := c.Since, c.Until
		if since == "" {
			since = "open start"
		}
		if until == "" {
			until = "open end"
		}
		return namespace + " · " + since + " – " + until
	default:
		return namespace + " · time range unspecified"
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
