package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/uknowpro/kubewiser/internal/mcpserver"
	"github.com/uknowpro/kubewiser/internal/network"
)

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
