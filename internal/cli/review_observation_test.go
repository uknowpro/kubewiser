package cli

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uknowpro/kubewiser/internal/reviewbundle"
)

func TestReviewPilotObserve(t *testing.T) {
	output := t.TempDir()
	now := time.Now().UTC()
	after, profile, args := pilotInputs(t)
	manifest := filepath.Join(after, "docs", "examples", "network-migration", "after.yaml")
	makeReview := func(name, runID string, code int) {
		t.Helper()
		pilotCommand(t, code, append(append([]string{"run"}, args...),
			"--before-ref", strings.Repeat("a", 40), "--after-ref", strings.Repeat("b", 40),
			"--github-repository", "example/kubewiser", "--github-pr", "17", "--github-run-id", runID, "--github-run-attempt", "1",
			"--output", filepath.Join(output, name))...)
	}
	makeReview("policy", "101", 1)
	baseline := pilotRead(t, filepath.Join(pilotExample, "before.yaml"))
	_, remaining, found := bytes.Cut(baseline, []byte("---"))
	if !found {
		t.Fatal("the fixture must contain the source workload and its dependencies")
	}
	pilotWrite(t, manifest, remaining)
	makeReview("gap", "102", 1)
	pilotWrite(t, manifest, baseline)
	makeReview("passed", "103", 0)

	// Evaluate the policy block once more with a valid exception.
	gatePath := filepath.Join(filepath.Dir(profile), "ci-gate.json")
	var gate map[string]any
	if err := json.Unmarshal(pilotRead(t, gatePath), &gate); err != nil {
		t.Fatal(err)
	}
	required := gate["required"].([]any)
	gate["exceptions"] = []map[string]any{{"path": required[0], "condition": "target_policy_block",
		"owner": "private-owner", "reason": "private-reason", "expires_on": now.Add(24 * time.Hour).Format(time.DateOnly)}}
	gateJSON, err := json.Marshal(gate)
	if err != nil {
		t.Fatal(err)
	}
	pilotWrite(t, gatePath, gateJSON)
	pilotWrite(t, manifest, pilotRead(t, filepath.Join(pilotExample, "after.yaml")))
	makeReview("exception", "105", 0)

	var archive bytes.Buffer
	zipWriter := zip.NewWriter(&archive)
	passedDir := filepath.Join(output, "passed")
	files, err := os.ReadDir(passedDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		entry, err := zipWriter.Create(file.Name())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write(pilotRead(t, filepath.Join(passedDir, file.Name()))); err != nil {
			t.Fatal(err)
		}
	}
	if err := zipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	pilotWrite(t, filepath.Join(output, "passed.zip"), archive.Bytes())

	asJSON := func(name string, obj any) string {
		t.Helper()
		raw, err := json.Marshal(obj)
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(output, name)
		pilotWrite(t, file, raw)
		return file
	}
	casePlan := func(id, expected string, pr uint64) map[string]any {
		return map[string]any{"id": id, "expected": expected, "pull_request": pr}
	}
	plan := asJSON("plan.json", map[string]any{
		"schema_version": "v1", "project": "demo-app", "repository": "Example/Kubewiser",
		"starts_at": now.Add(-time.Hour), "ends_at": now.Add(time.Hour),
		"cases": []map[string]any{casePlan("pass", "passed", 17), casePlan("policy", "passed", 17), casePlan("gap", "passed", 17),
			casePlan("error", "execution_error", 18), casePlan("exception", "passed", 17), casePlan("pending", "blocked", 0)},
	})
	read := func(files ...string) reviewbundle.ObservationReport {
		t.Helper()
		raw := pilotCommand(t, 0, append([]string{"observe", "--plan", plan}, files...)...)
		var report reviewbundle.ObservationReport
		if err := json.Unmarshal(raw, &report); err != nil {
			t.Fatal(err)
		}
		for _, detail := range []string{"internal-api", "private-owner", "private-reason"} {
			if bytes.Contains(raw, []byte(detail)) {
				t.Fatalf("unexpected raw evidence in observation report: %s", raw)
			}
		}
		return report
	}
	planHash := fmt.Sprintf("%x", sha256.Sum256(pilotRead(t, plan)))
	if report := read(); report.Pending != 6 || report.ExecutionErrors != 0 || report.Cases[0].Expectation != "pending" ||
		report.PlanSHA256 != planHash || report.ResultsSHA256 != "" {
		t.Fatalf("unexpected draft: %+v", report)
	}
	failure := map[string]any{"id": "error", "failure": map[string]any{"kind": "checkout", "at": now,
		"github": reviewbundle.GitHubRun{Repository: "example/kubewiser", PullRequest: 18, RunID: 104, RunAttempt: 1}}}
	items := []map[string]any{
		failure,
		{"id": "gap", "bundle": "gap"},
		{"id": "policy", "bundle": "policy"},
		{"id": "exception", "bundle": "exception"},
		{"id": "pass", "bundle": "passed.zip", "pr_opened_at": now, "result_available_at": now.Add(time.Minute),
			"artifact_search_started_at": now.Add(time.Minute), "artifact_opened_at": now.Add(65 * time.Second)},
	}
	writeResults := func(items []map[string]any) string {
		return asJSON("results.json", map[string]any{"schema_version": "v1", "cases": items})
	}
	results := writeResults(items)
	report := read("--results", results)
	if report.Passed != 2 || report.Blocked != 2 || report.ExecutionErrors != 1 || report.Pending != 1 ||
		report.EvidenceGapCases != 1 || report.UnexpectedNetworkBlocks != 1 || report.ExpectationMismatches != 2 ||
		report.AcceptedExceptionCases != 1 || !report.Cases[4].AcceptedException ||
		report.PlanSHA256 != planHash || report.ResultsSHA256 != fmt.Sprintf("%x", sha256.Sum256(pilotRead(t, results))) {
		t.Fatalf("unexpected observation counts: %+v", report)
	}
	pass, policy, gap, errored := report.Cases[0], report.Cases[1], report.Cases[2], report.Cases[3]
	if pass.ID != "pass" || pass.Review.ID == "" || pass.Expectation != "matched" ||
		pass.ResultSeconds == nil || *pass.ResultSeconds != 60 || pass.ArtifactSearchSeconds == nil || *pass.ArtifactSearchSeconds != 5 ||
		policy.EvidenceGap || !policy.UnexpectedNetworkBlock || !gap.EvidenceGap || gap.UnexpectedNetworkBlock || errored.Failure.Kind != "checkout" {
		t.Fatalf("observation cases: %+v", report.Cases)
	}

	for _, tc := range []struct {
		message string
		record  map[string]any
	}{
		{"repeats a GitHub attempt", map[string]any{"id": "pending", "bundle": "policy"}},
		{"relative bundle path", map[string]any{"id": "pending", "bundle": "../outside.zip"}},
		{"artifact search timing", map[string]any{"id": "pending", "bundle": "passed", "artifact_opened_at": now}},
	} {
		pilotFailure(t, tc.message, "observe", "--plan", plan, "--results", writeResults(append(slices.Clone(items), tc.record)))
	}
	for _, kind := range []string{"input", "timeout", "canceled", "upload"} {
		failed := map[string]any{"id": "error", "failure": map[string]any{"kind": kind, "at": now,
			"github": reviewbundle.GitHubRun{Repository: "example/kubewiser", PullRequest: 18, RunID: 104, RunAttempt: 2}}}
		result := read("--results", writeResults([]map[string]any{failed}))
		item := result.Cases[3]
		if result.ExecutionErrors != 1 || result.Blocked != 0 || item.Actual != "execution_error" || item.Expectation != "matched" ||
			item.Review != nil || item.Failure == nil || item.Failure.Kind != kind || item.Failure.GitHub.RunAttempt != 2 {
			t.Fatalf("observation lost %q failure or attempt identity: %+v", kind, item)
		}
	}
	otherPR := map[string]any{"id": "error", "failure": map[string]any{"kind": "checkout", "at": now,
		"github": reviewbundle.GitHubRun{Repository: "example/kubewiser", PullRequest: 17, RunID: 104, RunAttempt: 1}}}
	pilotFailure(t, "different pull request", "observe", "--plan", plan, "--results", writeResults([]map[string]any{otherPR}))
	summary := filepath.Join(output, "policy", "summary.md")
	data := pilotRead(t, summary)
	data[0] ^= 1
	pilotWrite(t, summary, data)
	pilotFailure(t, "checksum mismatch in review file summary.md", "observe", "--plan", plan, "--results", writeResults(items))
}
