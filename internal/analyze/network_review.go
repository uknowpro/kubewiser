package analyze

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/uknowpro/kubewiser/internal/network"
)

func NetworkMatrix(report network.Comparison) []MatrixRow {
	rows := make([]MatrixRow, 0, len(report.Rows)+len(report.BeforeUnresolved)+len(report.AfterUnresolved))
	if report.Before.FlowSupplied || report.After.FlowSupplied {
		rows = append(rows, MatrixRow{Topic: "flow-capture-scope", Resource: "Hubble",
			Current: flowCaptureSummary(report.Before), Target: flowCaptureSummary(report.After), Status: "review_required",
			Evidence: "Flow export request and timestamps of retained records", Action: "Check capture coverage when interpreting absent observations"})
	}
	var gateEvidence map[int][]string
	if report.Gate != nil {
		gateEvidence = make(map[int][]string)
		for _, decision := range report.Gate.Decisions {
			gateEvidence[decision.Row] = append(gateEvidence[decision.Row], gateDecisionEvidence(decision))
		}
	}
	for index, row := range report.Rows {
		ref := row.Before
		if ref == nil {
			ref = row.After
		}
		e := ref.Destination
		details := []string{networkDestinationLabel(e)}
		details = append(details, gateEvidence[index+1]...)
		details = appendStoredObservations(details, "AS-IS", row.BeforeObservedVerdicts)
		details = appendStoredObservations(details, "TO-BE", row.AfterObservedVerdicts)
		for i, side := range []*network.EvaluatedDependency{row.Before, row.After} {
			if side != nil {
				details = append(details, side.Policy.Issues...)
				stage := [2]string{"AS-IS", "TO-BE"}[i]
				for _, observation := range side.Observations[:min(2, len(side.Observations))] {
					if observation.Association != "" {
						details = append(details, fmt.Sprintf("%s observed %s → %s:%d %s (%s)",
							stage, observation.Source, observation.Destination, observation.DestinationPort, observation.Verdict, observation.Association))
					}
				}
				for _, backend := range side.Policy.Backends[:min(3, len(side.Policy.Backends))] {
					reasons := append([]string{}, backend.Issues...)
					if ev := backend.IngressNamespace; ev.Status != "" {
						reasons = append(reasons, fmt.Sprintf("ingress %s %s", ev.Namespace, ev.Status))
					}
					if ev := backend.EgressNamespace; ev.Status != "" {
						reasons = append(reasons, fmt.Sprintf("egress %s %s", ev.Namespace, ev.Status))
					}
					if backend.Result != network.PolicyAllowed || len(reasons) != 0 || backend.Scope == network.PolicySourceEgress {
						description := fmt.Sprintf("%s %s:%d %s %s", stage, backend.Backend, backend.Port, backend.Result, strings.Join(backend.Policies, ", "))
						if backend.Scope == network.PolicySourceEgress {
							description += " · source " + backend.Source + " egress " + backend.Egress
						}
						if len(reasons) > 0 {
							description += " · " + strings.Join(reasons, ", ")
						}
						details = append(details, description)
					}
				}
				for _, ev := range side.Evidence[:min(2, len(side.Evidence))] {
					if ev.File != "" {
						details = append(details, fmt.Sprintf("%s:%d %s", ev.File, ev.Line, ev.Key))
					}
				}
			}
		}
		action := row.NextCheck
		targetKind := e.Kind
		if row.After != nil {
			targetKind = row.After.Destination.Kind
		}
		if targetKind == network.HostEndpoint {
			action += " · Check target DNS resolution"
		}
		if targetKind == network.HostEndpoint || targetKind == network.IPEndpoint {
			action += " · Verify target routing, firewall rules and CNI address translation"
		}
		rows = append(rows, MatrixRow{
			Topic: "network-dependency", Resource: strings.TrimPrefix(ref.Workload.ID(), "/"), NetworkRow: index + 1,
			Current: networkMatrixSide(row.Before, row.BeforeObservation), Target: networkMatrixSide(row.After, row.AfterObservation),
			Status: row.Status, Evidence: strings.Join(details, " · "), Action: action, Required: row.Required,
		})
	}
	for i, items := range [][]network.UnresolvedDestination{report.BeforeUnresolved, report.AfterUnresolved} {
		for _, item := range items {
			ev := item.Evidence
			label := ev.EnvironmentKey
			if label == "" {
				label = ev.Key
			}
			if label == "" {
				label = ev.Kind
			}
			details := []string{label, item.Reason}
			for _, part := range []string{ev.Container, ev.Resource, ev.Field} {
				if part != "" {
					details = append(details, part)
				}
			}
			if ev.File != "" {
				location := ev.File
				if ev.Line > 0 {
					location += fmt.Sprintf(":%d", ev.Line)
				}
				details = append(details, location)
			}
			row := MatrixRow{Topic: "unresolved-destination", Resource: strings.TrimPrefix(item.Workload.ID(), "/"),
				Status: "input_missing", Evidence: strings.Join(details, " · "), Action: "supply_resolved_destination"}
			switch i {
			case 0:
				row.Current = "unresolved_destination"
			case 1:
				row.Target = "unresolved_destination"
			}
			rows = append(rows, row)
		}
	}
	return rows
}

func appendStoredObservations(details []string, stage string, verdicts *network.ObservedVerdicts) []string {
	if verdicts == nil {
		return details
	}
	for _, observed := range []struct {
		verdict  string
		interval *network.ObservedInterval
	}{{"FORWARDED", verdicts.Forwarded}, {"DROPPED", verdicts.Dropped}} {
		interval := observed.interval
		if interval == nil {
			continue
		}
		when := "timestamps unavailable"
		if interval.FirstObserved != "" && interval.LastObserved != "" {
			when = interval.FirstObserved + " – " + interval.LastObserved
		}
		details = append(details, fmt.Sprintf("%s stored Hubble %s · %d records · %s · %d/%d timestamped",
			stage, observed.verdict, interval.Records, when, interval.TimestampedRecords, interval.Records))
	}
	return details
}

func networkDestinationLabel(endpoint network.Endpoint) string {
	name := endpoint.Name
	if endpoint.Namespace != "" {
		name = endpoint.Namespace + "/" + name
	}
	return fmt.Sprintf("%s:%d/%s", name, endpoint.Port, endpoint.Protocol)
}

func gateDecisionEvidence(decision network.GateDecision) string {
	details := []string{"CI gate", decision.Condition, decision.Decision}
	if path := decision.ExceptionPath; path != nil {
		details = append(details, "exception path "+path.Workload.ID()+" → "+networkDestinationLabel(path.Destination))
	}
	if decision.ExceptionOwner != "" {
		details = append(details, "owner "+decision.ExceptionOwner, "reason "+decision.ExceptionReason)
	}
	if decision.ExceptionStartsOn != "" {
		details = append(details, "starts "+decision.ExceptionStartsOn+" UTC")
	}
	if decision.ExceptionPending {
		details = append(details, "exception scheduled")
	}
	if decision.ExceptionExpiresOn != "" {
		details = append(details, "expires "+decision.ExceptionExpiresOn+" UTC")
	}
	if decision.ExceptionDetailsRedacted {
		details = append(details, "exception notes redacted")
	}
	return strings.Join(details, " · ")
}

func flowCaptureSummary(scope network.InputScope) string {
	if !scope.FlowSupplied {
		return "input_missing"
	}
	var details []string
	if capture := scope.FlowCapture; capture != nil {
		if capture.ClusterID != "" {
			details = append(details, "capture cluster "+capture.ClusterID)
		}
		if capture.SourceNamespace != "" {
			details = append(details, "source namespace "+capture.SourceNamespace)
		}
		if capture.Since != "" {
			details = append(details, "requested since "+capture.Since)
		}
		if capture.Until != "" {
			details = append(details, "requested until "+capture.Until)
		}
		if capture.Number > 0 {
			order := "latest"
			if capture.First {
				order = "earliest"
			}
			details = append(details, fmt.Sprintf("requested %d %s flows", capture.Number, order))
		}
		for _, filter := range []struct {
			name string
			list []map[string]any
		}{{"allowlist", capture.Allowlist}, {"denylist", capture.Denylist}} {
			if filter.list != nil {
				data, _ := json.Marshal(filter.list)
				details = append(details, filter.name+" "+string(data))
			}
		}
		if filters := capture.RedactedFilters; filters != nil {
			details = append(details, fmt.Sprintf("redacted filters: %d allowlist, %d denylist", filters.Allowlist, filters.Denylist))
		}
	}
	if len(details) == 0 {
		details = append(details, "requested scope unavailable")
	}
	if records := scope.FlowRecords; records != nil {
		details = append(details, fmt.Sprintf("%d records · %d flow records in %d groups · %d replies ignored · %d coverage events",
			records.Records, records.FlowRecords, records.FlowGroups, records.ReplyRecordsIgnored, records.CoverageEvents))
		if records.ExporterEventsIgnored > 0 {
			details = append(details, fmt.Sprintf("%d exporter events ignored", records.ExporterEventsIgnored))
		}
		if records.RecordsWithUUID > 0 {
			details = append(details, fmt.Sprintf("%d flow records with a UUID · %d with a repeated UUID",
				records.RecordsWithUUID, records.RepeatedUUIDRecords))
		}
		if records.MissingTimestamp > 0 {
			details = append(details, fmt.Sprintf("%d retained flow records without timestamps", records.MissingTimestamp))
		}
	}
	if scope.FirstObserved != "" {
		details = append(details, "first observed "+scope.FirstObserved)
	}
	if scope.LastObserved != "" {
		details = append(details, "last observed "+scope.LastObserved)
	}
	if scope.FirstObserved == "" && scope.LastObserved == "" {
		details = append(details, "no retained observation timestamps")
	}
	if slices.Contains(scope.CoverageIssues, "flow_observations_outside_requested_window") {
		details = append(details, "observations outside requested window")
	}
	if slices.Contains(scope.CoverageIssues, network.FlowCaptureClusterMismatch) {
		details = append(details, "capture and snapshot clusters differ · observations kept separate")
	}
	if slices.Contains(scope.CoverageIssues, network.FlowCaptureNamespaceMismatch) {
		details = append(details, "capture and snapshot namespaces differ · observations kept separate")
	}
	if slices.Contains(scope.CoverageIssues, network.FlowCaptureReviewNamespaceMismatch) {
		details = append(details, "capture source and review namespaces differ · observations kept separate")
	}
	if scope.SnapshotFlowWindow == network.CaptureWindowsDisjoint {
		details = append(details, "requested window and snapshot collection do not overlap · review as historical evidence")
	}
	return strings.Join(details, " · ")
}

func networkMatrixSide(side *network.EvaluatedDependency, observation string) string {
	if side == nil || side.Policy.Result == "" {
		return "input_missing"
	}
	if side.Policy.CandidatePairs > 0 {
		return fmt.Sprintf("%s · %s · %d of %d endpoint pairs assessed", side.Policy.Result, observation, len(side.Policy.Backends), side.Policy.CandidatePairs)
	}
	return fmt.Sprintf("%s · %s · %d endpoint pairs", side.Policy.Result, observation, len(side.Policy.Backends))
}
