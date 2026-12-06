package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/uknowpro/kubewiser/internal/analyze"
	"github.com/uknowpro/kubewiser/internal/mcpserver"
	"github.com/uknowpro/kubewiser/internal/network"
	"github.com/uknowpro/kubewiser/internal/workloadreview"
)

func TestDependencyDiscoveryCLIAndMCPParity(t *testing.T) {
	ctx, stop := context.WithTimeout(context.Background(), 15*time.Second)
	defer stop()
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
		"--go-source", source, "--go-workload", workload, "--go-container", "client"}, &stdout, &stderr); code != 0 {
		t.Fatalf("CLI %d: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), `"kind": "go_http_environment"`) || !strings.Contains(stdout.String(), `"name": "report.example"`) {
		t.Fatalf("CLI omitted source evidence: %s", stdout.String())
	}
	transport, peer := mcp.NewInMemoryTransports()
	server, err := mcpserver.NewConfigured(mcpserver.Config{DependencyReview: &workloadreview.Input{
		Source: manifests, Namespace: "demo", PolicyInventory: true,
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
	ctx, stop := context.WithTimeout(context.Background(), 15*time.Second)
	defer stop()
	dir := filepath.Join("..", "..", "docs", "examples", "network-migration")
	current, target, flows := filepath.Join(dir, "before.yaml"), filepath.Join(dir, "after.yaml"), filepath.Join(dir, "before.jsonl")
	var stdout, stderr bytes.Buffer
	if code := RunContext(ctx, []string{"compare", "network", "--before-source", current, "--after-source", target, "--before-namespace", "demo", "--after-namespace", "demo",
		"--before-flows", flows, "--before-policy-inventory", "--after-policy-inventory"}, &stdout, &stderr); code != 0 {
		t.Fatalf("CLI %d: %s", code, stderr.String())
	}
	transport, peer := mcp.NewInMemoryTransports()
	server, err := mcpserver.NewConfigured(mcpserver.Config{Input: current, Namespace: "demo", Flows: flows, ReviewTarget: target, ReviewPolicyInventory: true}).Connect(ctx, transport, nil)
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
		if code := Run(append(args, "--format", format, "--lang", "ko"), &out, &errOut); code != 0 || !strings.Contains(out.String(), "internal-api") {
			t.Fatalf("invalid %s output: %d %s %s", format, code, out.String(), errOut.String())
		}
	}
	out.Reset()
	if code := Run(append(args, "--gate", filepath.Join(dir, "ci-gate.json"), "--redact-external-addresses"), &out, &errOut); code != 1 ||
		!strings.Contains(out.String(), `"status": "failed"`) || strings.Contains(out.String(), "external.example") {
		t.Fatalf("gate: %d %s %s", code, out.String(), errOut.String())
	}
	out.Reset()
	if code := Run([]string{"plan", "upgrade", "--source", filepath.Join(dir, "before.yaml"), "--after", filepath.Join(dir, "after.yaml"),
		"--namespace", "demo", "--from", "1.30", "--to", "1.33", "--network-review", "--network-policy-inventory"}, &out, &errOut); code > 1 ||
		!strings.Contains(out.String(), "network_comparison") || !strings.Contains(out.String(), "new_policy_block") {
		t.Fatalf("plan: %d %s %s", code, out.String(), errOut.String())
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
	topics := map[string]bool{}
	for _, row := range report.Matrix {
		switch row.Topic {
		case "api":
			topics["removed_api"] = row.Status == "action_required"
		case "image-platform":
			topics["oci_descriptor"] = topics["oci_descriptor"] || strings.Contains(row.Evidence, "supplied index advertises")
		case "dockerfile":
			topics["output_stage"] = topics["output_stage"] || strings.Contains(row.Evidence, "user-selected output-stage")
		case "runtime":
			topics["target_runtime"] = topics["target_runtime"] || strings.Contains(row.Target, "cri-o 1.33.0")
		}
	}
	for _, expected := range []string{"removed_api", "oci_descriptor", "output_stage", "target_runtime"} {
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
