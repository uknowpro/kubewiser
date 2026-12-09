package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/uknowpro/kubewiser/internal/analyze"
	"github.com/uknowpro/kubewiser/internal/network"
	"github.com/uknowpro/kubewiser/internal/workloadreview"
)

func networkInputFlags(fs *flag.FlagSet, prefix string) *workloadreview.Input {
	input := &workloadreview.Input{}
	fs.StringVar(&input.Source, prefix+"source", "", "local manifest file or directory")
	fs.StringVar(&input.Snapshot, prefix+"snapshot", "", "saved cluster snapshot")
	fs.StringVar(&input.Chart, prefix+"chart", "", "unpacked local Helm chart")
	fs.StringVar(&input.Values, prefix+"values", "", "local Helm values")
	fs.StringVar(&input.Release, prefix+"release", "", "Helm release name")
	fs.StringVar(&input.TargetVersion, prefix+"target-version", "", "Kubernetes version for Helm capabilities")
	fs.StringVar(&input.Environment, prefix+"environment", "", "stable label for the supplied environment")
	fs.StringVar(&input.Namespace, prefix+"namespace", "", "source workload namespace and default for unqualified manifests")
	fs.StringVar(&input.Flows, prefix+"flows", "", "saved Hubble JSONL")
	fs.StringVar(&input.FlowCapture, prefix+"flow-capture", "", "JSON scope for the saved Hubble capture")
	fs.BoolVar(&input.PolicyInventory, prefix+"policy-inventory", false, "assert supplied NetworkPolicies cover both endpoints")
	return input
}

func goSourceFlags(fs *flag.FlagSet) *network.GoSourceInput {
	input := &network.GoSourceInput{}
	fs.StringVar(&input.Path, "go-source", "", "local file or directory of Go net/http call sites")
	fs.StringVar(&input.WorkloadID, "go-workload", "", "group/kind/namespace/name for source binding")
	fs.StringVar(&input.Container, "go-container", "", "container to bind Go environment lookups within the workload")
	fs.BoolVar(&input.IncludeTests, "go-include-tests", false, "include Go test files and testdata directories")
	fs.BoolVar(&input.IncludeVendor, "go-include-vendor", false, "include Go source under vendor directories")
	fs.BoolVar(&input.IncludeGenerated, "go-include-generated", false, "include Go files marked as generated")
	return input
}

func configuredGoSource(input *network.GoSourceInput) (*network.GoSourceInput, error) {
	if input == nil || *input == (network.GoSourceInput{}) {
		return nil, nil
	}
	if input.Path == "" || input.WorkloadID == "" {
		return nil, fmt.Errorf("Go source discovery requires both --go-source and --go-workload")
	}
	return input, nil
}

func runNetworkReview(ctx context.Context, args []string, comparison bool, out, errOut io.Writer) int {
	fail := func(err error) int { fmt.Fprintln(errOut, err); return 2 }
	fs := flag.NewFlagSet("network review", flag.ContinueOnError)
	fs.SetOutput(errOut)
	format := fs.String("format", "json", "json, text, markdown or html")
	lang := fs.String("lang", "en", "en or ko")
	project := fs.String("project", "", "stable project identifier for collecting reports")
	hideAllAddresses := fs.Bool("redact-addresses", false, "replace destination, observed and backend addresses with report-local aliases")
	var current, target *workloadreview.Input
	var mapping *string
	var gateFile *string
	var hideAddresses *bool
	var goSource *network.GoSourceInput
	if comparison {
		current = networkInputFlags(fs, "before-")
		target = networkInputFlags(fs, "after-")
		mapping = fs.String("mapping", "", "workload/endpoint mapping and required paths JSON")
		gateFile = fs.String("gate", "", "local required paths and CI gate policy JSON")
		hideAddresses = fs.Bool("redact-external-addresses", false, "replace external hostnames and IP addresses in the report")
	} else {
		current = networkInputFlags(fs, "")
		goSource = goSourceFlags(fs)
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 || (*lang != "en" && *lang != "ko") ||
		(*format != "json" && *format != "text" && *format != "markdown" && *format != "html") {
		return fail(fmt.Errorf("use named inputs, --format json|text|markdown|html and --lang en|ko"))
	}
	var err error
	current.Project = *project
	current.SourceCode, err = configuredGoSource(goSource)
	if err != nil {
		return fail(err)
	}
	before, err := workloadreview.Load(ctx, "current", *current)
	if err != nil {
		return fail(err)
	}
	if !comparison {
		report, err := network.Inspect(ctx, before)
		if err != nil {
			return fail(err)
		}
		if *hideAllAddresses {
			network.RedactDiscoveryAddresses(&report)
		}
		if *format == "json" {
			return emit(out, errOut, report, *format, 0, *lang)
		}
		rows := make([]network.ComparedPath, 0, len(report.Dependencies))
		for i := range report.Dependencies {
			dep := &report.Dependencies[i]
			rows = append(rows, network.ComparedPath{Before: dep, Status: dep.Policy.Result, NextCheck: "review_policy_and_observation",
				BeforeObservation: fmt.Sprintf("%d matching flow groups", len(dep.Observations)), BeforeObservedVerdicts: network.SummarizeObservedVerdicts(dep.Observations)})
		}
		view := networkReviewView(analyze.NetworkMatrix(network.Comparison{Rows: rows, Before: report.Scope, BeforeUnresolved: report.Unresolved}),
			report.Scope, network.InputScope{})
		unchecked := []string{networkCoverageNote}
		for _, issue := range report.Scope.CoverageIssues {
			unchecked = append(unchecked, flowScopeCoverage(issue, *lang))
		}
		view["unchecked"] = append(unchecked, report.Unchecked...)
		return emit(out, errOut, view, *format, 0, *lang)
	}
	target.Project = *project
	after, err := workloadreview.Load(ctx, "target", *target)
	if err != nil {
		return fail(err)
	}
	var options network.CompareOptions
	var gate *network.GatePolicy
	if *mapping != "" {
		if err := workloadreview.ReadJSON(*mapping, "network mapping", &options); err != nil {
			return fail(err)
		}
	}
	if *gateFile != "" {
		gate = &network.GatePolicy{}
		if err := workloadreview.ReadJSON(*gateFile, "network gate", gate); err != nil {
			return fail(err)
		}
		if err := gate.Validate(); err != nil {
			return fail(err)
		}
		options.Required = append(options.Required, gate.Required...)
	}
	report, err := network.CompareEnvironments(ctx, before, after, options)
	if err != nil {
		return fail(err)
	}
	code := 0
	if gate != nil {
		network.ApplyGate(&report, *gate, time.Now())
		if report.Gate.Blocking > 0 {
			code = 1
		}
	}
	if *hideAllAddresses {
		network.RedactComparisonAddresses(&report)
	} else if *hideAddresses {
		network.RedactExternalAddresses(&report)
	}
	if *format == "json" {
		return emit(out, errOut, report, *format, code, *lang)
	}
	return emit(out, errOut, comparisonReviewView(report, *lang), *format, code, *lang)
}

const networkCoverageNote = "Policy intent and saved observations are evaluated separately. DNS, routing and end-to-end connectivity require target environment evidence."

func writeBilingualComparisonHTML(ko, en io.Writer, report network.Comparison) error {
	value, err := decodeHTMLReport(comparisonReviewView(report, "ko"))
	if err != nil {
		return err
	}
	if err := writeHTMLDocument(ko, value, "ko"); err != nil {
		return err
	}
	// The matrix and blocking rows are identical in both reports.
	obj(value)["unchecked"] = comparisonReviewCoverage(report, "en")
	return writeHTMLDocument(en, value, "en")
}

func comparisonReviewCoverage(report network.Comparison, lang string) []any {
	unchecked := []any{networkCoverageNote}
	for _, note := range captureScopeDifferenceNotes(report, lang) {
		unchecked = append(unchecked, note)
	}
	switch report.CaptureWindows {
	case network.CaptureWindowsDisjoint:
		unchecked = append(unchecked, tr(lang,
			"The requested Hubble capture windows do not overlap. Review observation coverage for each side.",
			"요청한 Hubble 수집 기간이 서로 겹치지 않습니다. 기준과 후보의 관측 범위를 각각 확인하세요."))
	case network.CaptureWindowsUndetermined:
		unchecked = append(unchecked, tr(lang,
			"Hubble capture window overlap could not be determined from the declared time bounds.",
			"기록된 수집 기간만으로는 Hubble 수집 범위가 겹치는지 판단할 수 없습니다."))
	}
	if (report.Before.FlowRecords != nil && report.Before.FlowRecords.RepeatedUUIDRecords > 0) ||
		(report.After.FlowRecords != nil && report.After.FlowRecords.RepeatedUUIDRecords > 0) {
		unchecked = append(unchecked, tr(lang,
			"Repeated Hubble flow UUIDs are included in the supplied record counts. Check for overlapping captures.",
			"UUID가 반복된 Hubble 흐름도 관측 레코드 수에 포함됩니다. 같은 범위를 재수집했는지 확인하세요."))
	}
	for _, side := range []struct {
		name  string
		items []string
	}{
		{"AS-IS", report.Before.CoverageIssues}, {"AS-IS", report.BeforeUnchecked},
		{"TO-BE", report.After.CoverageIssues}, {"TO-BE", report.AfterUnchecked},
	} {
		for _, item := range side.items {
			unchecked = append(unchecked, side.name+" · "+flowScopeCoverage(item, lang))
		}
	}
	return unchecked
}

func captureScopeDifferenceNotes(report network.Comparison, lang string) []string {
	var notes []string
	for _, difference := range report.CaptureScopeDifferences {
		korean := ""
		switch difference {
		case network.CaptureClusterChanged:
			korean = "기준과 후보 Hubble 수집에 기록된 클러스터가 다릅니다."
		case network.CaptureSourceNamespaceChanged:
			korean = "기준과 후보 Hubble 수집의 소스 네임스페이스가 다릅니다."
		case network.CaptureAllowlistChanged:
			korean = "기준과 후보 Hubble 수집의 허용 필터가 다릅니다."
		case network.CaptureDenylistChanged:
			korean = "기준과 후보 Hubble 수집의 제외 필터가 다릅니다."
		case network.CaptureRecordSelectionChanged:
			korean = "기준과 후보 Hubble 수집의 레코드 선택 범위가 다릅니다."
		}
		if english := difference.Description(); english != "" {
			notes = append(notes, tr(lang, english, korean))
		}
	}
	return notes
}

func flowScopeCoverage(issue, lang string) string {
	switch issue {
	case network.FlowCaptureClusterMismatch:
		return tr(lang, "Hubble and the snapshot declare different clusters. Observations are kept separate. Use a capture from the snapshot's cluster.",
			"Hubble 관측과 스냅샷의 클러스터가 다릅니다. 관측 범위와 레코드 수는 별도로 표시합니다. 스냅샷과 같은 클러스터의 관측을 사용하세요.")
	case network.FlowCaptureNamespaceMismatch:
		return tr(lang, "Hubble and the snapshot declare different source namespaces. Observations are kept separate. Use a capture for the snapshot's namespace.",
			"Hubble 관측의 소스 네임스페이스와 스냅샷의 네임스페이스가 다릅니다. 관측 범위와 레코드 수는 별도로 표시합니다. 스냅샷의 네임스페이스에서 수집한 관측을 사용하세요.")
	case network.FlowCaptureReviewNamespaceMismatch:
		return tr(lang, "The Hubble source namespace differs from the review namespace. These flows are excluded from path evidence.",
			"Hubble 수집의 소스 네임스페이스와 검토 네임스페이스가 다릅니다. 해당 흐름은 경로 근거에서 제외합니다.")
	case network.FlowCaptureWindowDisjoint:
		return tr(lang, "The requested Hubble window does not overlap the snapshot collection window. Review the observations as historical evidence.",
			"요청한 Hubble 기간과 스냅샷 수집 기간이 겹치지 않습니다. 흐름은 과거 관측 근거로 확인하세요.")
	}
	return issue
}

func comparisonReviewView(report network.Comparison, lang string) map[string]any {
	view := networkReviewView(analyze.NetworkMatrix(report), report.Before, report.After)
	view["unchecked"] = comparisonReviewCoverage(report, lang)
	if report.Gate != nil {
		view["network_gate"] = map[string]any{
			"status": report.Gate.Status, "blocking": report.Gate.Blocking, "required_rows": report.Gate.RequiredRows,
		}
		type gateRow struct {
			Row       int    `json:"row"`
			Condition string `json:"condition"`
			StartsOn  string `json:"starts_on,omitempty"`
			ExpiresOn string `json:"expires_on,omitempty"`
		}
		var blocking, accepted []gateRow
		for _, decision := range report.Gate.Decisions {
			switch decision.Decision {
			case "blocking", "expired_exception":
				blocking = append(blocking, gateRow{Row: decision.Row, Condition: decision.Condition})
			case "accepted_exception":
				accepted = append(accepted, gateRow{Row: decision.Row, Condition: decision.Condition,
					StartsOn: decision.ExceptionStartsOn, ExpiresOn: decision.ExceptionExpiresOn})
			}
		}
		if len(blocking) > 0 {
			view["gate_blocking_rows"] = blocking
		}
		if len(accepted) > 0 {
			view["gate_exception_rows"] = accepted
		}
	}
	return view
}

func networkReviewSummary(root map[string]any, lang string) string {
	gate := obj(root["network_gate"])
	switch str(gate, "status") {
	case "failed":
		return fmt.Sprintf(tr(lang, "Target gate blocked · Blocking decisions %v · Required paths %v",
			"후보 게이트 차단 · 차단 판정 %v건 · 필수 경로 %v개"), gate["blocking"], gate["required_rows"])
	case "passed":
		return fmt.Sprintf(tr(lang, "Target gate passed · Required paths %v",
			"후보 게이트 통과 · 필수 경로 %v개"), gate["required_rows"])
	default:
		return tr(lang, "Review the policy verdicts and observation coverage for each path.", "경로별 정책 판정과 관측 범위를 확인하세요.")
	}
}

func networkReviewView(rows []analyze.MatrixRow, before, after network.InputScope) map[string]any {
	view := map[string]any{"kind": "network_review", "actions": []any{}, "matrix": rows}
	if before.Project != "" || before.Environment != "current" || after.Environment != "" && after.Environment != "target" {
		view["project"], view["from"], view["to"] = before.Project, before.Environment, after.Environment
	}
	return view
}
