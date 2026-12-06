package cli

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uknowpro/kubewiser/internal/network"
)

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
