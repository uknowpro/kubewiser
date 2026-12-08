package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/uknowpro/kubewiser/internal/analyze"
	"github.com/uknowpro/kubewiser/internal/mcpserver"
	"github.com/uknowpro/kubewiser/internal/network"
	"github.com/uknowpro/kubewiser/internal/workloadreview"
)

func TestDependencyDiscoveryCLIAndMCPParity(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	manifests := filepath.Join(dir, "pod.yaml")
	source := filepath.Join(dir, "main.go")
	if err := os.WriteFile(manifests, []byte(`apiVersion: v1
kind: Pod
metadata: {name: demo-app, namespace: demo}
spec:
  containers:
  - name: client
    image: example.invalid/demo:1
    env:
    - name: REPORT_URL
      value: https://report.example/health
`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte(`package demo
import "net/http"
import "os"
func send() { http.Get(os.Getenv("REPORT_URL")) }
`), 0600); err != nil {
		t.Fatal(err)
	}
	const workload = "/Pod/demo/demo-app"
	var stdout, stderr bytes.Buffer
	if code := RunContext(ctx, []string{"scan", "dependencies", "--source", manifests, "--namespace", "demo", "--policy-inventory",
		"--project", "migration-a", "--environment", "legacy",
		"--go-source", source, "--go-workload", workload, "--go-container", "client"}, &stdout, &stderr); code != 0 {
		t.Fatalf("CLI %d: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), `"kind": "go_http_environment"`) || !strings.Contains(stdout.String(), `"name": "report.example"`) {
		t.Fatalf("CLI omitted source evidence: %s", stdout.String())
	}
	transport, peer := mcp.NewInMemoryTransports()
	server, err := mcpserver.NewConfigured(mcpserver.Config{DependencyReview: &workloadreview.Input{
		Source: manifests, Namespace: "demo", PolicyInventory: true,
		Project: "migration-a", Environment: "legacy",
		SourceCode: &network.GoSourceInput{Path: source, WorkloadID: workload, Container: "client"},
	}}).Connect(ctx, transport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client, err := mcp.NewClient(&mcp.Implementation{Name: "discovery-parity", Version: "1"}, nil).Connect(ctx, peer, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "scan_dependencies", Arguments: map[string]any{}})
	if err != nil || result.IsError || result.StructuredContent == nil {
		t.Fatalf("MCP %+v: %v", result, err)
	}
	var cli any
	if err := json.Unmarshal(stdout.Bytes(), &cli); err != nil || !reflect.DeepEqual(cli, result.StructuredContent) {
		t.Fatalf("MCP structured result differed from CLI: %+v (decode %v)", result.StructuredContent, err)
	}
	result, err = client.CallTool(ctx, &mcp.CallToolParams{Name: "scan_dependencies", Arguments: map[string]any{"source": "unconfigured.yaml"}})
	if err == nil && (result == nil || !result.IsError) {
		t.Fatalf("MCP accepted a client-supplied source: %+v", result)
	}

	stdout.Reset()
	stderr.Reset()
	if code := RunContext(ctx, []string{"mcp", "--input", manifests, "--go-source", source, "--go-workload", workload}, &stdout, &stderr); code != 2 ||
		!strings.Contains(stderr.String(), "MCP dependency options require --dependency-review") {
		t.Fatalf("MCP accepted source options with discovery disabled: %d %s", code, stderr.String())
	}
}

func TestNetworkComparisonCLIAndMCPParity(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join("..", "..", "docs", "examples", "network-migration")
	current, flows := filepath.Join(dir, "before.yaml"), filepath.Join(dir, "before.jsonl")
	originalTarget, err := os.ReadFile(filepath.Join(dir, "after.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	const unresolved = `
---
apiVersion: v1
kind: Pod
metadata: {name: external-client, namespace: demo}
spec:
  containers:
  - name: client
    env:
    - {name: UNKNOWN_URL, value: 'https://$(PRIVATE_HOST)/raw-private-path'}
    - {name: SERVICE_URL, valueFrom: {secretKeyRef: {name: my-private-ref, key: hidden-key}}}
`
	target := filepath.Join(t.TempDir(), "after.yaml")
	if err := os.WriteFile(target, append(originalTarget, unresolved...), 0600); err != nil {
		t.Fatal(err)
	}
	targetFlows := filepath.Join(t.TempDir(), "partial.jsonl")
	if err := os.WriteFile(targetFlows, []byte(`{"node_status":{"state_change":"NODE_UNAVAILABLE"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	scopeDir := t.TempDir()
	beforeCapture, afterCapture := filepath.Join(scopeDir, "before.json"), filepath.Join(scopeDir, "after.json")
	if err := os.WriteFile(beforeCapture, []byte(`{"since":"2026-11-24T09:00:01+09:00","until":"2026-11-24T09:15:00+09:00",
		"allowlist":[{"source_pod":["demo/"]}],"denylist":[{"destination_ip":["192.0.2.42"]}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(afterCapture, []byte(`{"number":500,"first":true,"allowlist":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	args := []string{"compare", "network", "--before-source", current, "--after-source", target, "--before-namespace", "demo", "--after-namespace", "demo",
		"--before-flows", flows, "--after-flows", targetFlows, "--before-policy-inventory", "--after-policy-inventory", "--project", "migration-a",
		"--before-flow-capture", beforeCapture, "--after-flow-capture", afterCapture,
		"--before-environment", "legacy", "--after-environment", "staging", "--redact-addresses"}
	if code := RunContext(ctx, args[:len(args)-1], &stdout, &stderr); code != 0 {
		t.Fatalf("CLI %d: %s", code, stderr.String())
	}
	var compared network.Comparison
	if err := json.Unmarshal(stdout.Bytes(), &compared); err != nil || len(compared.BeforeUnresolved) != 0 || len(compared.AfterUnresolved) != 2 ||
		!strings.Contains(stdout.String(), "external-client") || strings.Contains(stdout.String(), "my-private-ref") ||
		strings.Contains(stdout.String(), "raw-private-path") {
		t.Fatalf("comparison did not retain safe, side-specific evidence: %+v %v", compared.AfterUnresolved, err)
	}
	if compared.Before.FlowCapture == nil || compared.Before.FlowCapture.Since != "2026-11-24T00:00:01Z" ||
		compared.Before.FirstObserved != "2026-11-24T00:00:00Z" || !strings.Contains(stdout.String(), "flow_observations_outside_requested_window") ||
		compared.After.FlowCapture == nil || compared.After.FlowCapture.Number != 500 || compared.After.FlowCoverage == nil ||
		!strings.Contains(stdout.String(), "192.0.2.42") {
		t.Fatalf("capture request and observations were not kept independently: %+v, %+v", compared.Before, compared.After)
	}
	transport, peer := mcp.NewInMemoryTransports()
	server, err := mcpserver.NewConfigured(mcpserver.Config{Input: current, Namespace: "demo", Flows: flows, ReviewTarget: target, ReviewTargetFlows: targetFlows, ReviewPolicyInventory: true,
		ReviewCapture: beforeCapture, ReviewTargetCapture: afterCapture,
		ReviewProject: "migration-a", ReviewEnvironment: "legacy", ReviewTargetEnvironment: "staging"}).Connect(ctx, transport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	client, err := mcp.NewClient(&mcp.Implementation{Name: "network-parity", Version: "1"}, nil).Connect(ctx, peer, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "compare_network", Arguments: map[string]any{}})
	if err != nil || result.IsError || result.StructuredContent == nil {
		t.Fatalf("MCP %+v: %v", result, err)
	}
	var cli any
	if json.Unmarshal(stdout.Bytes(), &cli) != nil || !reflect.DeepEqual(cli, result.StructuredContent) {
		t.Fatalf("MCP structured result differed from CLI: %+v", result.StructuredContent)
	}
	stdout.Reset()
	stderr.Reset()
	if code := RunContext(ctx, append(args, "--format", "html", "--lang", "ko"), &stdout, &stderr); code != 0 ||
		!strings.Contains(stdout.String(), "해석할 수 없는 목적지") || !strings.Contains(stdout.String(), "UNKNOWN_URL") ||
		!strings.Contains(stdout.String(), "Hubble 수집 범위") || !strings.Contains(stdout.String(), "requested 500 earliest flows") ||
		!strings.Contains(stdout.String(), "observations outside requested window") ||
		strings.Contains(stdout.String(), "raw-private-path") || strings.Contains(stdout.String(), "hidden-key") ||
		strings.Contains(stdout.String(), "192.0.2.42") {
		t.Fatalf("HTML omitted safe unresolved destination evidence, exit %d: %s", code, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := RunContext(ctx, append(args[:len(args)-1], "--redact-external-addresses"), &stdout, &stderr); code != 0 ||
		!strings.Contains(stdout.String(), "redacted_filters") || strings.Contains(stdout.String(), "192.0.2.42") {
		t.Fatalf("external address redaction omitted capture filters, exit %d: %s", code, stderr.String())
	}
}

func TestNetworkProjectScopesDisambiguateIdenticalWorkloads(t *testing.T) {
	dir := filepath.Join("..", "..", "docs", "examples", "network-migration")
	base := []string{"compare", "network", "--before-source", filepath.Join(dir, "before.yaml"), "--after-source", filepath.Join(dir, "after.yaml"),
		"--before-environment", "legacy", "--after-environment", "staging"}
	var out, stderr bytes.Buffer
	var previous, next network.Comparison
	for _, tc := range []struct {
		project string
		report  *network.Comparison
	}{{"migration-a", &previous}, {"migration-b", &next}} {
		out.Reset()
		if code := Run(append(base, "--project", tc.project), &out, &stderr); code != 0 {
			t.Fatalf("%s exit %d: %s", tc.project, code, stderr.String())
		}
		if err := json.Unmarshal(out.Bytes(), tc.report); err != nil {
			t.Fatal(err)
		}
		if tc.report.Before.Project != tc.project || tc.report.After.Project != tc.project ||
			tc.report.Before.Environment != "legacy" || tc.report.After.Environment != "staging" {
			t.Fatalf("incorrect scope for %s: %+v %+v", tc.project, tc.report.Before, tc.report.After)
		}
	}
	if !reflect.DeepEqual(previous.Rows, next.Rows) || len(previous.Rows) == 0 {
		t.Fatal("project labels changed findings for identical input")
	}
	for _, format := range []string{"text", "html", "markdown"} {
		out.Reset()
		if code := Run(append(base, "--project", "migration-b", "--format", format, "--lang", "ko"), &out, &stderr); code != 0 ||
			!strings.Contains(out.String(), "legacy → staging · 프로젝트 migration-b") {
			t.Fatalf("%s report heading omitted project or environment labels: %s", format, stderr.String())
		}
	}
	out.Reset()
	if code := Run(append(base, "--project", "invalid\nproject"), &out, &stderr); code != 2 || out.Len() != 0 ||
		!strings.Contains(stderr.String(), "project label must be single-line") {
		t.Fatalf("invalid label returned %d: %s", code, stderr.String())
	}
}

func TestNetworkGateMarksOneRequiredMappedRow(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "old.yaml")
	mapping := filepath.Join(dir, "mapping.json")
	gate := filepath.Join(dir, "gate.json")
	if err := os.WriteFile(old, []byte("apiVersion: v1\nkind: ConfigMap\nmetadata: {name: supplied, namespace: legacy}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	const from = `{"kind":"Pod","namespace":"legacy","name":"app"}`
	const to = `{"kind":"Pod","namespace":"demo","name":"demo-app"}`
	const fromService = `{"kind":"service","namespace":"legacy","name":"old-cache","port":6379,"protocol":"TCP"}`
	const toService = `{"kind":"service","namespace":"demo","name":"internal-cache","port":6379,"protocol":"TCP"}`
	if err := os.WriteFile(mapping, []byte(`{"workloads":[{"from":`+from+`,"to":`+to+`}],
		"endpoints":[{"from":`+fromService+`,"to":`+toService+`}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gate, []byte(`{"required":[{"workload":`+from+`,"destination":`+fromService+`}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	after := filepath.Join("..", "..", "docs", "examples", "network-migration", "after.yaml")
	args := []string{"compare", "network", "--before-source", old, "--after-source", after, "--after-namespace", "demo",
		"--after-policy-inventory", "--mapping", mapping, "--gate", gate, "--redact-addresses"}
	var out, stderr bytes.Buffer
	if code := Run(args, &out, &stderr); code != 1 {
		t.Fatalf("gate returned %d: %s", code, stderr.String())
	}
	var report network.Comparison
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Gate == nil || report.Gate.RequiredRows != 1 || report.Gate.Blocking != 1 || report.Counts["required_missing"] != 0 ||
		len(report.Gate.Decisions) != 1 || report.Gate.Decisions[0].Condition != "cannot_compare" ||
		strings.Contains(out.String(), "old-cache") || strings.Contains(out.String(), "internal-cache") {
		t.Fatalf("gate did not preserve the required target row or redaction: %+v %+v", report.Gate, report.Counts)
	}
	out.Reset()
	stderr.Reset()
	if code := Run(append(args, "--format", "html", "--lang", "ko"), &out, &stderr); code != 1 ||
		!strings.Contains(out.String(), "네트워크 의존성 · 필수") {
		t.Fatalf("HTML did not identify the mapped requirement, exit %d: %s", code, stderr.String())
	}
}

func TestGateExceptionEvidenceInSavedAndSharedReports(t *testing.T) {
	gate := filepath.Join(t.TempDir(), "gate.json")
	const path = `{"workload":{"kind":"Pod","namespace":"demo","name":"demo-app"},
		"destination":{"kind":"service","namespace":"demo","name":"internal-api","port":80,"protocol":"TCP"}}`
	payload := `{"required":[` + path + `],"exceptions":[{"path":` + path + `,
		"condition":"target_policy_block","owner":"team@private.example","reason":"Recheck 192.0.2.88","expires_on":"2099-12-31"}]}`
	if err := os.WriteFile(gate, []byte(payload), 0600); err != nil {
		t.Fatal(err)
	}
	base := filepath.Join("..", "..", "docs", "examples", "network-migration")
	args := []string{"compare", "network", "--before-source", filepath.Join(base, "before.yaml"),
		"--after-source", filepath.Join(base, "after.yaml"), "--before-policy-inventory", "--after-policy-inventory", "--gate", gate}
	var out, stderr bytes.Buffer
	if code := Run(args, &out, &stderr); code != 0 {
		t.Fatalf("exception gate exited %d: %s", code, stderr.String())
	}
	var report network.Comparison
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Gate == nil || len(report.Gate.Decisions) != 1 {
		t.Fatalf("missing exception decision: %+v", report.Gate)
	}
	decision := report.Gate.Decisions[0]
	if decision.Decision != "accepted_exception" || decision.ExceptionOwner != "team@private.example" ||
		decision.ExceptionReason != "Recheck 192.0.2.88" || decision.ExceptionExpiresOn != "2099-12-31" ||
		decision.ExceptionPath == nil || decision.ExceptionPath.Destination.Name != "internal-api" {
		t.Fatalf("incomplete exception report: %+v", decision)
	}
	out.Reset()
	if code := Run(append(args, "--format", "html", "--lang", "ko"), &out, &stderr); code != 0 ||
		!strings.Contains(out.String(), "team@private.example") || !strings.Contains(out.String(), "Recheck 192.0.2.88") ||
		!strings.Contains(out.String(), "대상 NetworkPolicy 검토") {
		t.Fatalf("HTML omitted exception handoff, exit %d: %s", code, stderr.String())
	}
	out.Reset()
	if code := Run(append(args, "--format", "html", "--redact-addresses"), &out, &stderr); code != 0 ||
		!strings.Contains(out.String(), "exception notes redacted") || !strings.Contains(out.String(), "2099-12-31") ||
		strings.Contains(out.String(), "internal-api") || strings.Contains(out.String(), "private.example") || strings.Contains(out.String(), "192.0.2.88") {
		t.Fatalf("shared HTML leaked exception details or lost expiry, exit %d: %s", code, stderr.String())
	}
}

func TestNetworkMigrationDemo(t *testing.T) {
	dir := filepath.Join("..", "..", "docs", "examples", "network-migration")
	args := []string{"compare", "network", "--before-source", filepath.Join(dir, "before.yaml"), "--after-source", filepath.Join(dir, "after.yaml"),
		"--before-flows", filepath.Join(dir, "before.jsonl"), "--before-policy-inventory", "--after-policy-inventory"}
	var out, errOut bytes.Buffer
	if code := Run(args, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	var report network.Comparison
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"new_policy_block", "needs_target_evidence", "policy_allow_unchanged"} {
		if report.Counts[status] != 1 {
			t.Fatalf("expected %s: %+v", status, report.Counts)
		}
	}
	for _, format := range []string{"html", "markdown", "text"} {
		out.Reset()
		if code := Run(append(args, "--format", format, "--lang", "ko"), &out, &errOut); code != 0 ||
			!strings.Contains(out.String(), "internal-api") || !strings.Contains(out.String(), "경로별 정책 판정과 관측 범위를 확인하세요.") {
			t.Fatalf("invalid %s output: %d %s %s", format, code, out.String(), errOut.String())
		}
	}
	out.Reset()
	if code := Run(append(args, "--gate", filepath.Join(dir, "ci-gate.json"), "--redact-external-addresses"), &out, &errOut); code != 1 ||
		!strings.Contains(out.String(), `"status": "failed"`) || strings.Contains(out.String(), "external.example") {
		t.Fatalf("gate: %d %s %s", code, out.String(), errOut.String())
	}
	for _, format := range []string{"json", "html", "markdown", "text"} {
		out.Reset()
		code := Run(append(args, "--gate", filepath.Join(dir, "ci-gate.json"), "--redact-addresses", "--format", format), &out, &errOut)
		rendered := out.String()
		verdict := "Target gate blocked · Blocking decisions 1 · Required paths 1"
		if format == "json" {
			verdict = `"status": "failed"`
		}
		if code != 1 || !strings.Contains(rendered, "[address ") || !strings.Contains(rendered, verdict) {
			t.Fatalf("redacted %s gate returned %d: %s %s", format, code, rendered, errOut.String())
		}
		for _, address := range []string{"internal-api", "internal-cache", "api-0", "cache-0", "external.example"} {
			if strings.Contains(rendered, address) {
				t.Errorf("%s exposed address %q", format, address)
			}
		}
	}
	out.Reset()
	if code := Run([]string{"scan", "dependencies", "--source", filepath.Join(dir, "before.yaml"),
		"--flows", filepath.Join(dir, "before.jsonl"), "--redact-addresses"}, &out, &errOut); code != 0 ||
		!strings.Contains(out.String(), "[address ") || strings.Contains(out.String(), "internal-api") {
		t.Fatalf("redacted inventory returned %d: %s %s", code, out.String(), errOut.String())
	}
	out.Reset()
	if code := Run([]string{"plan", "upgrade", "--source", filepath.Join(dir, "before.yaml"), "--after", filepath.Join(dir, "after.yaml"),
		"--namespace", "demo", "--from", "1.30", "--to", "1.33", "--network-review", "--network-policy-inventory"}, &out, &errOut); code > 1 ||
		!strings.Contains(out.String(), "network_comparison") || !strings.Contains(out.String(), "new_policy_block") {
		t.Fatalf("plan: %d %s %s", code, out.String(), errOut.String())
	}
}

func TestNetworkReviewRetainsPartialCaptureEvidence(t *testing.T) {
	dir := filepath.Join("..", "..", "docs", "examples", "network-migration")
	partial := filepath.Join(t.TempDir(), "partial.jsonl")
	const flows = `{"lost_events":{"source":"HUBBLE_RING_BUFFER","num_events_lost":"6"}}
{"flow":{"source":{"namespace":"demo","pod_name":"demo-app"},"destination":{"namespace":"demo","pod_name":"cache-0"},"l4":{"TCP":{"destination_port":6379}},"is_reply":false,"verdict":"FORWARDED"}}`
	if err := os.WriteFile(partial, []byte(flows), 0600); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	args := []string{"compare", "network", "--before-source", filepath.Join(dir, "before.yaml"), "--after-source", filepath.Join(dir, "after.yaml"),
		"--after-flows", partial, "--before-policy-inventory", "--after-policy-inventory", "--gate", filepath.Join(dir, "ci-gate.json")}
	if code := Run(args, &out, &stderr); code != 1 {
		t.Fatalf("expected blocked gate, got %d: %s", code, stderr.String())
	}
	var result network.Comparison
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Before.FlowCoverage != nil || result.After.FlowCoverage == nil || result.After.FlowCoverage.ReportedLostEvents != 6 || result.Gate.Blocking != 1 {
		t.Fatalf("coverage or policy gate changed: %+v %+v", result.After.FlowCoverage, result.Gate)
	}
	want := map[string]string{"internal-api": "flow_capture_incomplete", "internal-cache": "observed_forwarded"}
	for _, row := range result.Rows {
		if row.After == nil {
			continue
		}
		name := row.After.Destination.Name
		if observation, ok := want[name]; ok && observation == row.AfterObservation {
			delete(want, name)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing observation status for %v", want)
	}
	out.Reset()
	if code := Run(append(args, "--format", "html"), &out, &stderr); code != 1 || !strings.Contains(out.String(), "6 reported lost events") {
		t.Fatalf("HTML omitted capture coverage: %d %s", code, stderr.String())
	}
}

func TestDemoAppCombinedUpgradeReview(t *testing.T) {
	t.Chdir(filepath.Join("..", ".."))
	dir := filepath.Join("docs", "examples", "network-migration")
	var out, errOut bytes.Buffer
	args := []string{"plan", "upgrade", "--source", filepath.Join(dir, "before.yaml"), "--after", filepath.Join(dir, "after.yaml"),
		"--namespace", "demo", "--from", "1.24", "--to", "1.33", "--network-review", "--network-policy-inventory",
		"--cgroup-evidence", filepath.Join(dir, "runtime", "cgroups.json"), "--runtime-evidence", filepath.Join(dir, "runtime", "evidence.json")}
	if code := Run(args, &out, &errOut); code != 0 {
		t.Fatalf("combined review: %d %s", code, errOut.String())
	}
	var report analyze.Plan
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Network == nil || report.RuntimeReview == nil || report.Cgroup == nil ||
		report.Network.Counts["new_policy_block"] != 1 || len(report.Cgroup.Pools) != 1 ||
		report.Cgroup.Pools[0].Status != "mode_change" || len(report.RuntimeReview.Rehearsals) != 2 ||
		report.RuntimeReview.Rehearsals[1].Result != "inconclusive" || !report.RuntimeReview.Rehearsals[1].ImagePresent {
		t.Fatalf("combined review is missing an evidence section")
	}
	bindings := report.RuntimeReview.DockerfileBindings
	if len(bindings) != 1 || bindings[0].Workload != "v1/Pod/demo/demo-app" || bindings[0].BuildTarget != "runtime" || len(bindings[0].Placements) != 1 ||
		bindings[0].Placements[0].Pool != "demo" || !reflect.DeepEqual(bindings[0].Placements[0].CgroupModes, []string{"v2"}) {
		t.Fatalf("combined review omitted Dockerfile placement evidence: %+v", bindings)
	}
	topics := map[string]bool{}
	for _, row := range report.Matrix {
		switch row.Topic {
		case "api":
			topics["removed_api"] = row.Status == "action_required"
		case "image-platform":
			topics["oci_descriptor"] = topics["oci_descriptor"] || strings.Contains(row.Evidence, "supplied index advertises")
		case "dockerfile":
			topics["output_stage"] = topics["output_stage"] || strings.Contains(row.Evidence, "user-selected output-stage")
		case "dockerfile-placement":
			topics["dockerfile_placement"] = strings.Contains(row.Target, "demo (candidate, cgroup v2)")
		case "runtime":
			topics["target_runtime"] = topics["target_runtime"] || strings.Contains(row.Target, "cri-o 1.33.0")
		}
	}
	for _, expected := range []string{"removed_api", "oci_descriptor", "output_stage", "dockerfile_placement", "target_runtime"} {
		if !topics[expected] {
			t.Errorf("combined matrix did not show %s", expected)
		}
	}
}

func TestUpgradeLinksNodePoolsAndStreamingRehearsals(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	const resources = `apiVersion: v1
kind: Node
metadata: {name: node-blue, labels: {agentpool: blue}}
status: {nodeInfo: {kernelVersion: KERNEL}}
---
apiVersion: v1
kind: Pod
metadata: {name: demo-app, namespace: demo, labels: {app: demo}}
spec:
  nodeName: node-blue
  containers: [{name: main, image: example.invalid/demo:1}]
---
apiVersion: policy/v1
kind: PodDisruptionBudget
metadata: {name: demo-budget, namespace: demo}
spec: {maxUnavailable: 0, selector: {matchLabels: {app: demo}}}
`
	before := write("before.yaml", strings.ReplaceAll(resources, "KERNEL", "\"5.15\""))
	after := write("after.yaml", strings.ReplaceAll(resources, "KERNEL", "\"6.12\""))
	impact := write("impact.json", `{}`)
	cgroup := write("cgroup.json", `[{"name":"blue","current":{"mode":"v1","evidence":"source record"},"target":{"mode":"v2","evidence":"target record"}}]`)
	assurance := write("assurance.json", `{"shutdown":[{"workload":"v1/Pod/demo/demo-app","protocol":"grpc","environment":"target","sigterm":"2026-12-01T00:00:01Z","endpoint_removed":"2026-12-01T00:00:02Z","process_exited":"2026-12-01T00:00:04Z","shared_clock":true,"in_flight":1,"completed":1,"transport":{"grpc":{"terminal_statuses":1,"transport_resets":0}}}]}`)
	var out, errOut bytes.Buffer
	code := Run([]string{"plan", "upgrade", "--source", before, "--after", after, "--from", "1.30", "--to", "1.33", "--namespace", "demo",
		"--network-review", "--impact-evidence", impact, "--cgroup-evidence", cgroup, "--assurance-evidence", assurance}, &out, &errOut)
	if code > 1 {
		t.Fatalf("CLI %d: %s", code, errOut.String())
	}
	var report struct {
		Impact struct {
			NodePools []struct {
				Pool  string `json:"pool"`
				Paths []struct {
					TargetDrain []struct{ Resource, Status string } `json:"target_drain_and_pdb"`
				} `json:"workload_paths"`
			} `json:"node_pools"`
		} `json:"impact_review"`
		Assurance struct {
			Matrix []struct{ Resource, Status string }
		} `json:"assurance_review"`
	}
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Impact.NodePools) != 1 || report.Impact.NodePools[0].Pool != "blue" ||
		len(report.Impact.NodePools[0].Paths) != 1 || len(report.Assurance.Matrix) != 1 ||
		report.Assurance.Matrix[0].Status != "baseline_met" || !strings.Contains(report.Assurance.Matrix[0].Resource, "(grpc)") {
		t.Fatalf("unexpected report: %+v", report)
	}
	var linked bool
	for _, row := range report.Impact.NodePools[0].Paths[0].TargetDrain {
		linked = linked || strings.HasSuffix(row.Resource, "/demo-budget") && row.Status == "action_required"
	}
	if !linked {
		t.Fatalf("missing target PDB: %+v", report.Impact)
	}
}

func TestAKSPlanIncludesOpenShiftPlatformEvidence(t *testing.T) {
	docs := filepath.Join("..", "..", "docs", "examples")
	demo := filepath.Join(docs, "network-migration")
	base, err := os.ReadFile(filepath.Join(demo, "before.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	const route = `
---
apiVersion: route.openshift.io/v1
kind: Route
metadata: {name: cache, namespace: demo}
spec: {to: {kind: Service, name: internal-cache}, port: {targetPort: 6379}}
`
	dir := t.TempDir()
	before := filepath.Join(dir, "before.yaml")
	if err := os.WriteFile(before, append(base, route...), 0600); err != nil {
		t.Fatal(err)
	}
	evidence := filepath.Join(dir, "platform.json")
	if err := os.WriteFile(evidence, []byte(`{
  "current":{"distribution":"openshift","version":"4.22","features":["OpenShift Routes"]},
  "target":{"distribution":"aks","version":"1.35","features":[]},
  "route_mappings":[{"route":"demo/cache","target_service":"demo/internal-cache"}]
}`), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"plan", "aks", "--source", before, "--after", filepath.Join(demo, "after.yaml"),
		"--profile", filepath.Join(docs, "project", "aks.json"), "--namespace", "demo", "--platform-evidence", evidence}
	var out, errOut bytes.Buffer
	if code := Run(args, &out, &errOut); code != 0 {
		t.Fatalf("plan aks %d: %s", code, errOut.String())
	}
	var plan analyze.Plan
	if err := json.Unmarshal(out.Bytes(), &plan); err != nil {
		t.Fatal(err)
	}
	if plan.Project == nil || plan.Project.Provider != "aks" || len(plan.Steps) == 0 || plan.PlatformReview == nil ||
		!reflect.DeepEqual(plan.PlatformReview.Current.Features, []string{"OpenShift Routes"}) ||
		!reflect.DeepEqual(plan.PlatformReview.Target.Features, []string{}) {
		t.Fatalf("missing AKS or platform evidence: %+v", plan)
	}
	found := false
	for _, row := range plan.Matrix {
		if row.Topic == "openshift-route" && strings.Contains(row.Current, "Service port 6379 → backend 6379") &&
			strings.Contains(row.Target, "mapped Service demo/internal-cache") {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing mapped Route and source backend port: %+v", plan.PlatformReview)
	}
	out.Reset()
	errOut.Reset()
	if code := Run(append(args, "--format", "html", "--lang", "ko"), &out, &errOut); code != 0 ||
		!strings.Contains(out.String(), "플랫폼 기능") || !strings.Contains(out.String(), "OpenShift Routes") {
		t.Fatalf("AKS HTML omitted platform feature information, exit %d: %s", code, errOut.String())
	}
}
