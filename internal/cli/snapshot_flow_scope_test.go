package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/uknowpro/kubewiser/internal/analyze"
	"github.com/uknowpro/kubewiser/internal/cluster"
	"github.com/uknowpro/kubewiser/internal/manifest"
	"github.com/uknowpro/kubewiser/internal/network"
)

func TestSnapshotAndFlowScopeAcrossReviewCommands(t *testing.T) {
	examples := "../../docs/examples/network-migration"
	desired := filepath.Join(examples, "before.yaml")
	set, err := manifest.Load(t.Context(), desired)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(name, contents string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	snapshot := filepath.Join(dir, "snapshot.json")
	source, err := cluster.Write(snapshot, cluster.Snapshot{
		Format: "kubewiser.snapshot.v1", ClusterID: "inventory/blue", Namespace: "demo",
		Started: "2026-11-24T00:00:00Z", Finished: "2026-11-24T00:01:00Z", Resources: set.Resources,
	})
	if err != nil {
		t.Fatal(err)
	}
	rawFlows, err := os.ReadFile(filepath.Join(examples, "before.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	currentFlows := strings.Replace(string(rawFlows), "FORWARDED", "DROPPED", 1)
	flows := write("dropped.jsonl", currentFlows)
	historicalFlows := write("historical.jsonl", strings.NewReplacer(
		"2026-11-24T00:00:00Z", "2026-11-23T23:59:00Z",
		"2026-11-24T00:00:01Z", "2026-11-23T23:59:01Z",
	).Replace(currentFlows))
	gate := write("drop-gate.json", `{"required":[{"workload":{"kind":"Pod","namespace":"demo","name":"demo-app"},"destination":{"kind":"service","namespace":"demo","name":"internal-api","port":80,"protocol":"TCP"}}],"fail_on":["target_observed_drop"]}`)
	const overlap = `"since":"2026-11-24T09:00:00+09:00","until":"2026-11-24T00:00:30Z"`
	const historical = `"since":"2026-11-23T23:59:00Z","until":"2026-11-23T23:59:59.999999999Z"`
	const sameInventory = `"cluster_id":"inventory/blue","source_namespace":"demo",`
	otherCluster := write("other-cluster.json", `{"cluster_id":"inventory/green","source_namespace":"demo",`+overlap+`}`)
	otherNamespace := write("other-namespace.json", `{"cluster_id":"inventory/blue","source_namespace":"other",`+overlap+`}`)

	args := []string{"compare", "network", "--before-source", desired, "--after-snapshot", snapshot,
		"--before-policy-inventory", "--after-policy-inventory", "--gate", gate}
	run := func(expected int, args ...string) []byte {
		t.Helper()
		var out, errOut bytes.Buffer
		if code := RunContext(t.Context(), args, &out, &errOut); code != expected {
			t.Fatalf("exit %d (expected %d): %s", code, expected, errOut.String())
		}
		return out.Bytes()
	}
	for _, tc := range []struct {
		name, capture, issue, observation string
		window                            network.CaptureWindowRelation
		undistributed, exit               int
	}{
		{"matching scope", write("current.json", "{"+sameInventory+overlap+"}"), "", "observed_dropped", network.CaptureWindowsOverlap, 0, 1},
		{"different cluster", otherCluster, network.FlowCaptureClusterMismatch, "flow_source_scope_mismatch", network.CaptureWindowsOverlap, 2, 0},
		{"different namespace", otherNamespace, network.FlowCaptureNamespaceMismatch, "flow_source_scope_mismatch", network.CaptureWindowsOverlap, 2, 0},
		{"historical observations", write("historical.json", "{"+sameInventory+historical+"}"), network.FlowCaptureWindowDisjoint, "observed_dropped", network.CaptureWindowsDisjoint, 0, 1},
		{"record count from older capture", write("count.json", `{"number":2}`), "", "observed_dropped", network.CaptureWindowsUndetermined, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var report network.Comparison
			flowFile := flows
			first, last := "2026-11-24T00:00:00Z", "2026-11-24T00:00:01Z"
			if tc.window == network.CaptureWindowsDisjoint {
				flowFile, first, last = historicalFlows, "2026-11-23T23:59:00Z", "2026-11-23T23:59:01Z"
			}
			data := run(tc.exit, append(slices.Clone(args), "--after-flows", flowFile, "--after-flow-capture", tc.capture)...)
			if err := json.Unmarshal(data, &report); err != nil {
				t.Fatal(err)
			}
			scope := report.After
			if scope.SnapshotSource == nil || scope.SnapshotSource.SHA256 != source.SHA256 || scope.SnapshotFlowWindow != tc.window ||
				scope.FlowRecords == nil || scope.FlowRecords.FlowGroups != 2 || report.AfterUnassignedFlows != tc.undistributed ||
				scope.FirstObserved != first || scope.LastObserved != last ||
				slices.Contains(scope.CoverageIssues, "flow_observations_outside_requested_window") ||
				report.Gate == nil || report.Gate.Blocking != tc.exit {
				t.Fatalf("unexpected capture scope or gate: %+v, %+v", scope, report.Gate)
			}
			for _, issue := range []string{network.FlowCaptureClusterMismatch, network.FlowCaptureNamespaceMismatch, network.FlowCaptureWindowDisjoint} {
				if slices.Contains(scope.CoverageIssues, issue) != (tc.issue == issue) {
					t.Fatalf("unexpected scope issues %v", scope.CoverageIssues)
				}
			}
			for _, row := range report.Rows {
				if row.Required && row.After != nil && row.AfterObservation == tc.observation &&
					(row.AfterObservedVerdicts != nil) == (tc.undistributed == 0) {
					return
				}
			}
			t.Fatalf("missing required path observation %q", tc.observation)
		})
	}
	html := run(0, append(slices.Clone(args), "--after-flows", flows, "--after-flow-capture", otherCluster, "--format", "html", "--lang", "ko")...)
	if !strings.Contains(string(html), "스냅샷과 같은 클러스터의 관측을 사용하세요.") {
		t.Fatal("HTML omitted cluster-scope guidance")
	}
	markdown := run(0, "scan", "dependencies", "--snapshot", snapshot, "--flows", flows, "--flow-capture", otherNamespace, "--format", "markdown")
	if !strings.Contains(string(markdown), "Use a capture for the snapshot&#39;s namespace.") {
		t.Fatal("Markdown omitted namespace-scope guidance")
	}
	var plan analyze.Plan
	if err := json.Unmarshal(run(0, "plan", "upgrade", "--snapshot", snapshot, "--from", "1.34", "--to", "1.35",
		"--network-review", "--after", desired, "--flows", flows, "--flow-capture", otherCluster), &plan); err != nil {
		t.Fatal(err)
	}
	if plan.Network == nil || plan.Network.Before.SnapshotSource == nil ||
		plan.Network.Before.SnapshotSource.SHA256 != source.SHA256 || plan.Network.Before.Namespace != "demo" ||
		!slices.Contains(plan.Network.Before.CoverageIssues, network.FlowCaptureClusterMismatch) || plan.Network.BeforeUnassignedFlows != 2 {
		t.Fatalf("upgrade plan omitted snapshot scope: %+v", plan.Network)
	}
}
