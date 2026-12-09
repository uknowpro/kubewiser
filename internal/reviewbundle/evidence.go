package reviewbundle

import (
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/uknowpro/kubewiser/internal/network"
)

func writeBlockingDecisionSummary(w io.Writer, side, filename string, report network.Comparison) {
	if report.Gate == nil || report.Gate.Blocking == 0 {
		return
	}
	fmt.Fprintf(w, "\n| %s row | Gate condition | Next check | Declaration and location | Policies on denied paths |\n| ---: | --- | --- | --- | --- |\n", side)
	const limit = 8
	written := 0
	for _, decision := range report.Gate.Decisions {
		if !blocks(decision) {
			continue
		}
		if written == limit {
			break
		}
		row := report.Rows[decision.Row-1]
		fmt.Fprintf(w, "| %d | `%s` | `%s` | %s | %s |\n", decision.Row, decision.Condition,
			row.NextCheck, declarationSummary(row.After), deniedPolicySummary(row.After))
		written++
	}
	if remaining := report.Gate.Blocking - written; remaining > 0 {
		fmt.Fprintf(w, "\n%d more blocking decisions in `%s`.\n", remaining, filename)
	}
}

func writeAcceptedExceptionSummary(w io.Writer, side, filename string, report network.Comparison) {
	if report.Gate == nil {
		return
	}
	const limit = 8
	count := 0
	for _, decision := range report.Gate.Decisions {
		if decision.Decision != "accepted_exception" {
			continue
		}
		count++
		if count == 1 {
			fmt.Fprintf(w, "\n### %s accepted gate exceptions\n\n| %s row | Waived condition | Starts on (UTC) | Expires on (UTC) |\n| ---: | --- | --- | --- |\n", side, side)
		}
		if count <= limit {
			starts := summaryCodeSpan(decision.ExceptionStartsOn)
			if starts == "" {
				starts = "—"
			}
			fmt.Fprintf(w, "| %d | %s | %s | %s |\n", decision.Row, summaryCodeSpan(decision.Condition),
				starts, summaryCodeSpan(decision.ExceptionExpiresOn))
		}
	}
	if count > limit {
		fmt.Fprintf(w, "\n%d more accepted exceptions in %s.\n", count-limit, summaryCodeSpan(filename))
	}
}

func declarationSummary(dep *network.EvaluatedDependency) string {
	if dep != nil {
		for _, evidence := range dep.Evidence {
			if evidence.File == "" || evidence.Line < 1 {
				continue
			}
			location := summaryCodeSpan(evidence.File + ":" + strconv.Itoa(evidence.Line))
			if location == "" {
				continue
			}
			if resource := summaryCodeSpan(evidence.Resource); resource != "" {
				return resource + " · " + location
			}
			return location
		}
	}
	return "—"
}

func deniedPolicySummary(dep *network.EvaluatedDependency) string {
	if dep == nil {
		return "—"
	}
	var refs []string
	for _, backend := range dep.Policy.Backends {
		if backend.Result != network.PolicyDenied {
			continue
		}
		for _, policy := range backend.Policies {
			ref := summaryCodeSpan(policy)
			if ref == "" || slices.Contains(refs, ref) {
				continue
			}
			if len(refs) == 2 {
				return strings.Join(refs, ", ") + ", …"
			}
			refs = append(refs, ref)
		}
	}
	if len(refs) == 0 {
		return "—"
	}
	return strings.Join(refs, ", ")
}

func summaryCodeSpan(value string) string {
	if value == "" || len(value) > 512 || strings.ContainsRune(value, '\\') ||
		strings.IndexFunc(value, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return ""
	}
	// GFM table pipes are escaped even inside code spans.
	value = strings.ReplaceAll(value, "|", `\|`)
	fence := "`"
	for strings.Contains(value, fence) {
		fence += "`"
	}
	if len(fence) > 1 {
		return fence + " " + value + " " + fence
	}
	return fence + value + fence
}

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
	if (report.Before.FlowRecords != nil && report.Before.FlowRecords.ExporterEventsIgnored > 0) ||
		(report.After.FlowRecords != nil && report.After.FlowRecords.ExporterEventsIgnored > 0) {
		ignored := func(c network.FlowRecordCounts) int { return c.ExporterEventsIgnored }
		fmt.Fprintf(w, "| Exporter events ignored | %s | %s |\n", countEvidence(report.Before, ignored), countEvidence(report.After, ignored))
	}
	repeatedUUIDs := writeUUIDCounts(w, report.Before, report.After)
	fmt.Fprintf(w, "| Unassigned groups | %d | %d |\n", report.BeforeUnassignedFlows, report.AfterUnassignedFlows)
	if repeatedUUIDs {
		fmt.Fprint(w, "\nRepeated Hubble flow UUIDs are included in the supplied record counts. Check for overlapping captures.\n")
	}
	switch report.CaptureWindows {
	case network.CaptureWindowsDisjoint:
		fmt.Fprint(w, "\nThe requested Hubble capture windows do not overlap. Review observation coverage for each side.\n")
	case network.CaptureWindowsUndetermined:
		fmt.Fprint(w, "\nHubble capture window overlap could not be determined from the declared time bounds.\n")
	}
	for _, difference := range report.CaptureScopeDifferences {
		if description := difference.Description(); description != "" {
			fmt.Fprint(w, "\n", description, "\n")
		}
	}
	fmt.Fprint(w, "\nDNS, routing and end-to-end connectivity require target environment evidence.\n")
}

func writeUUIDCounts(w io.Writer, before, after network.InputScope) bool {
	hasUUID := func(scope network.InputScope) bool {
		return scope.FlowRecords != nil && scope.FlowRecords.RecordsWithUUID > 0
	}
	if !hasUUID(before) && !hasUUID(after) {
		return false
	}
	withUUID := func(c network.FlowRecordCounts) int { return c.RecordsWithUUID }
	repeated := func(c network.FlowRecordCounts) int { return c.RepeatedUUIDRecords }
	fmt.Fprintf(w, "| Flow records with a UUID | %s | %s |\n", countEvidence(before, withUUID), countEvidence(after, withUUID))
	fmt.Fprintf(w, "| Flow records with a repeated UUID | %s | %s |\n", countEvidence(before, repeated), countEvidence(after, repeated))
	return (before.FlowRecords != nil && before.FlowRecords.RepeatedUUIDRecords > 0) ||
		(after.FlowRecords != nil && after.FlowRecords.RepeatedUUIDRecords > 0)
}

func flowEvidenceState(scope network.InputScope, groups int) string {
	switch {
	case !scope.FlowSupplied:
		return "No flow input"
	case scope.FlowScopeMismatch():
		return "Capture excluded from path evidence due to scope mismatch"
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
