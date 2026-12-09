package cli

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uknowpro/kubewiser/internal/network"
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
	startsOn, expiresOn := now.Add(-24*time.Hour).Format(time.DateOnly), now.Add(24*time.Hour).Format(time.DateOnly)
	exception := map[string]any{"path": required[0], "condition": "target_policy_block",
		"owner": "private-owner", "reason": "private-reason", "starts_on": startsOn, "expires_on": expiresOn}
	gate["exceptions"] = []map[string]any{exception}
	gateJSON, err := json.Marshal(gate)
	if err != nil {
		t.Fatal(err)
	}
	pilotWrite(t, gatePath, gateJSON)
	capture := filepath.Join(filepath.Dir(after), "기준 입력", "capture.json")
	pilotWrite(t, capture, []byte(`{"number":11,"allowlist":[{"dns_query":["private-updated-filter.example"]}]}`))
	pilotWrite(t, manifest, pilotRead(t, filepath.Join(pilotExample, "after.yaml")))
	makeReview("exception", "105", 0)

	exceptionDir := filepath.Join(output, "exception")
	var candidate network.Comparison
	rawCandidate := pilotRead(t, filepath.Join(exceptionDir, "candidate.json"))
	if err := json.Unmarshal(rawCandidate, &candidate); err != nil || candidate.Gate == nil ||
		candidate.Gate.Blocking != 0 || len(candidate.Gate.Decisions) != 1 ||
		candidate.Gate.Decisions[0].Decision != "accepted_exception" {
		t.Fatalf("expected one accepted exception in a passing report: %s (%v)", rawCandidate, err)
	}
	decision := candidate.Gate.Decisions[0]
	for _, check := range []struct {
		file string
		want []string
	}{
		{"summary.md", []string{"### Candidate accepted gate exceptions",
			fmt.Sprintf("| %d | %s | %s | %s |", decision.Row, "`target_policy_block`", "`"+startsOn+"`", "`"+expiresOn+"`")}},
		{"review.en.html", []string{"Accepted gate exceptions", "Target policy block", "Starts on (UTC) " + startsOn, "Expires on (UTC) " + expiresOn,
			fmt.Sprintf(`href="#review-row-%d"`, decision.Row), fmt.Sprintf(`id="review-row-%d"`, decision.Row)}},
		{"review.ko.html", []string{"적용된 게이트 예외", "대상 정책 차단", "시작일(UTC) " + startsOn, "만료일(UTC) " + expiresOn,
			fmt.Sprintf(`href="#review-row-%d"`, decision.Row), fmt.Sprintf(`id="review-row-%d"`, decision.Row)}},
	} {
		content := string(pilotRead(t, filepath.Join(exceptionDir, check.file)))
		for _, text := range check.want {
			if !strings.Contains(content, text) {
				t.Fatalf("%s omitted %q", check.file, text)
			}
		}
		if strings.Contains(content, "private-owner") || strings.Contains(content, "private-reason") {
			t.Fatalf("%s exposed private exception details", check.file)
		}
	}
	if normal := pilotRead(t, filepath.Join(output, "passed", "summary.md")); bytes.Contains(normal, []byte("accepted gate exceptions")) {
		t.Fatal("normal pass advertised an applied exception")
	}

	exception["expires_on"] = startsOn
	gateJSON, err = json.Marshal(gate)
	if err != nil {
		t.Fatal(err)
	}
	pilotWrite(t, gatePath, gateJSON)
	makeReview("expired", "106", 1)
	expiredDir := filepath.Join(output, "expired")
	for _, check := range []struct{ file, blocking, applied string }{
		{"summary.md", "| Candidate row | Gate condition |", "accepted gate exceptions"},
		{"review.en.html", "Blocking decisions", "Accepted gate exceptions"},
		{"review.ko.html", "차단 판정", "적용된 게이트 예외"},
	} {
		content := string(pilotRead(t, filepath.Join(expiredDir, check.file)))
		if !strings.Contains(content, check.blocking) || strings.Contains(content, check.applied) {
			t.Fatalf("%s did not report the expired exception as blocking", check.file)
		}
	}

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
		for _, detail := range []string{"internal-api", "private-owner", "private-reason", "private-filter.example", "private-updated-filter.example"} {
			if bytes.Contains(raw, []byte(detail)) {
				t.Fatalf("unexpected raw evidence in observation report: %s", raw)
			}
		}
		return report
	}
	archiveDigest := fmt.Sprintf("%x", sha256.Sum256(archive.Bytes()))
	source := reviewbundle.GitHubRun{Repository: "example/kubewiser", PullRequest: 17, RunID: 103, RunAttempt: 1}
	expected := map[string]any{
		"schema_version": "v1", "archive_sha256": "sha256:" + strings.ToUpper(archiveDigest),
		"before_ref": strings.Repeat("a", 40), "after_ref": strings.Repeat("b", 40), "github": source,
	}
	const expectationName = "다운로드 확인.json"
	asJSON(expectationName, expected)

	planHash := fmt.Sprintf("%x", sha256.Sum256(pilotRead(t, plan)))
	if report := read(); report.Pending != 6 || report.ExecutionErrors != 0 || report.Cases[0].Expectation != "pending" ||
		report.PlanSHA256 != planHash || report.ResultsSHA256 != "" || report.ResultTiming != nil || report.ArtifactSearchTiming != nil {
		t.Fatalf("unexpected draft: %+v", report)
	}
	failure := map[string]any{"id": "error", "failure": map[string]any{"kind": "checkout", "at": now,
		"github": reviewbundle.GitHubRun{Repository: "example/kubewiser", PullRequest: 18, RunID: 104, RunAttempt: 1}}}
	items := []map[string]any{
		failure,
		{"id": "gap", "bundle": "gap"},
		{"id": "policy", "bundle": "policy"},
		{"id": "exception", "bundle": "exception"},
		{"id": "pass", "bundle": "passed.zip", "archive_expectation": expectationName,
			"pr_opened_at": now, "result_available_at": now.Add(time.Minute),
			"artifact_search_started_at": now.Add(time.Minute), "artifact_opened_at": now.Add(65 * time.Second)},
	}
	writeResults := func(items []map[string]any) string {
		return asJSON("results.json", map[string]any{"schema_version": "v1", "cases": items})
	}
	results := writeResults(items)
	report := read("--results", results)
	if report.ConfirmedFalsePositives != 0 || len(report.AssessmentCounts) != 0 {
		t.Fatalf("an unexpected block was counted as a confirmed false positive: %+v", report)
	}
	if report.Passed != 2 || report.Blocked != 2 || report.ExecutionErrors != 1 || report.Pending != 1 ||
		report.EvidenceGapCases != 1 || report.UnexpectedNetworkBlocks != 1 || report.ExpectationMismatches != 2 ||
		report.AcceptedExceptionCases != 1 || !report.Cases[4].AcceptedException ||
		report.PlanSHA256 != planHash || report.ResultsSHA256 != fmt.Sprintf("%x", sha256.Sum256(pilotRead(t, results))) {
		t.Fatalf("unexpected observation counts: %+v", report)
	}
	pass, policy, gap, errored := report.Cases[0], report.Cases[1], report.Cases[2], report.Cases[3]
	if pass.ID != "pass" || pass.Review.ID == "" || pass.Expectation != "matched" ||
		pass.ArchiveSHA256 != archiveDigest || policy.ArchiveSHA256 != "" ||
		pass.ResultSeconds == nil || *pass.ResultSeconds != 60 || pass.ArtifactSearchSeconds == nil || *pass.ArtifactSearchSeconds != 5 ||
		policy.EvidenceGap || !policy.UnexpectedNetworkBlock || !gap.EvidenceGap || gap.UnexpectedNetworkBlock || errored.Failure.Kind != "checkout" {
		t.Fatalf("observation cases: %+v", report.Cases)
	}

	otherAttempt := source
	otherAttempt.RunAttempt = 2
	expected["github"] = otherAttempt
	asJSON("other-attempt.json", expected)
	expected["github"] = source
	expected["archive_sha256"] = strings.Repeat("0", 64)
	asJSON("other-archive.json", expected)
	for _, tc := range []struct {
		bundle, expectation, message string
	}{
		{"passed.zip", "other-attempt.json", "run or attempt differs"},
		{"passed.zip", "other-archive.json", "SHA-256 differs"},
		{"passed", expectationName, "archive_expectation requires a ZIP"},
		{"passed.zip", "../outside.json", "relative archive_expectation path"},
		{"passed.zip", "", "relative archive_expectation path"},
	} {
		record := map[string]any{"id": "pass", "bundle": tc.bundle, "archive_expectation": tc.expectation}
		results := writeResults([]map[string]any{record})
		var stdout, stderr bytes.Buffer
		code := Run([]string{"review", "observe", "--plan", plan, "--results", results}, &stdout, &stderr)
		if code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), tc.message) {
			t.Fatalf("archive expectation %q: exit=%d stdout=%q stderr=%q", tc.expectation, code, &stdout, &stderr)
		}
	}
	failureWithExpectation := map[string]any{"id": "error", "failure": failure["failure"], "archive_expectation": expectationName}
	pilotFailure(t, "archive_expectation requires a ZIP", "observe", "--plan", plan,
		"--results", writeResults([]map[string]any{failureWithExpectation}))

	for _, entry := range []struct {
		caseResult reviewbundle.ObservedCase
		bundle     string
	}{{policy, "policy"}, {report.Cases[4], "exception"}} {
		var original reviewbundle.Metadata
		if err := json.Unmarshal(pilotRead(t, filepath.Join(output, entry.bundle, "review.json")), &original); err != nil {
			t.Fatal(err)
		}
		var expected []reviewbundle.InputDigest
		for _, input := range original.Inputs {
			if input.Role == "profile" || input.Role == "gate" || input.Role == "before.flow_capture" {
				expected = append(expected, input)
			}
		}
		if len(expected) != 3 || !slices.Equal(entry.caseResult.ReviewInputs, expected) ||
			entry.caseResult.InputSetSHA256 != original.InputSetSHA256 {
			t.Fatalf("%s observation omitted verified input hashes: %+v", entry.bundle, entry.caseResult)
		}
	}
	newReview := report.Cases[4]
	for _, role := range []string{"gate", "before.flow_capture"} {
		oldIndex := slices.IndexFunc(policy.ReviewInputs, func(input reviewbundle.InputDigest) bool { return input.Role == role })
		newIndex := slices.IndexFunc(newReview.ReviewInputs, func(input reviewbundle.InputDigest) bool { return input.Role == role })
		if oldIndex < 0 || newIndex < 0 || policy.ReviewInputs[oldIndex].SHA256 == newReview.ReviewInputs[newIndex].SHA256 {
			t.Fatalf("changed %s is indistinguishable in the new observation", role)
		}
	}

	assessed := []map[string]any{
		{"id": "policy", "bundle": "policy", "assessment": reviewbundle.ObservationAssessment{
			Category: "tool", Reference: "PILOT-7", ConfirmedFalsePositive: true,
		}},
		{"id": "gap", "bundle": "gap", "assessment": reviewbundle.ObservationAssessment{
			Category: "evidence", Reference: "PILOT-8",
		}},
		{"id": "exception", "bundle": "exception", "assessment": reviewbundle.ObservationAssessment{
			Category: "configuration", Reference: "PILOT-9",
		}},
		{"id": "error", "failure": failure["failure"], "assessment": reviewbundle.ObservationAssessment{
			Category: "operations", Reference: "PILOT-10",
		}},
	}
	withAssessment := read("--results", writeResults(assessed))
	if withAssessment.ConfirmedFalsePositives != 1 || withAssessment.Blocked != 2 || withAssessment.UnexpectedNetworkBlocks != 1 ||
		withAssessment.EvidenceGapCases != 1 || withAssessment.ExecutionErrors != 1 || len(withAssessment.AssessmentCounts) != 4 {
		t.Fatalf("confirmed causes changed automatic outcomes: %+v", withAssessment)
	}
	for _, category := range []string{"tool", "evidence", "configuration", "operations"} {
		if withAssessment.AssessmentCounts[category] != 1 {
			t.Fatalf("incorrect assessment count for %q: %+v", category, withAssessment.AssessmentCounts)
		}
	}
	if got := withAssessment.Cases[1].Assessment; got == nil || got.Reference != "PILOT-7" || !got.ConfirmedFalsePositive {
		t.Fatalf("missing confirmed false positive: %+v", got)
	}

	for _, tc := range []struct {
		caseID, bundle, message string
		assessment              reviewbundle.ObservationAssessment
	}{
		{"policy", "policy", "assessment category", reviewbundle.ObservationAssessment{Category: "invalid", Reference: "PILOT-7"}},
		{"policy", "policy", "requires a nonempty reference", reviewbundle.ObservationAssessment{Category: "tool"}},
		{"policy", "policy", "requires a nonempty reference", reviewbundle.ObservationAssessment{Category: "tool", Reference: "PILOT-7\nother"}},
		{"pass", "passed", "requires a planned pass that was blocked", reviewbundle.ObservationAssessment{
			Category: "tool", Reference: "PILOT-7", ConfirmedFalsePositive: true,
		}},
	} {
		record := map[string]any{"id": tc.caseID, "bundle": tc.bundle, "assessment": tc.assessment}
		pilotFailure(t, tc.message, "observe", "--plan", plan, "--results", writeResults([]map[string]any{record}))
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
	assessedFile := writeResults(assessed)
	assessedRaw := pilotRead(t, assessedFile)
	withDuplicate := bytes.Replace(assessedRaw, []byte(`"category":"tool"`),
		[]byte(`"category":"tool","category":"evidence"`), 1)
	if bytes.Equal(assessedRaw, withDuplicate) {
		t.Fatal("observation fixture did not contain the assessment category")
	}
	pilotWrite(t, assessedFile, withDuplicate)
	pilotFailure(t, `duplicate field "/cases/0/assessment/category"`, "observe", "--plan", plan, "--results", assessedFile)

	summary := filepath.Join(output, "policy", "summary.md")
	data := pilotRead(t, summary)
	data[0] ^= 1
	pilotWrite(t, summary, data)
	pilotFailure(t, "checksum mismatch in review file summary.md", "observe", "--plan", plan, "--results", writeResults(items))
}

func TestReviewPilotObservePairedChecks(t *testing.T) {
	root := t.TempDir()
	_, _, inputs := pilotInputs(t)
	const repository = "example/kubewiser"
	base, head := strings.Repeat("a", 40), strings.Repeat("b", 40)
	now := time.Now().UTC()
	write := func(name string, value any) string {
		t.Helper()
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(root, name)
		pilotWrite(t, path, raw)
		return path
	}
	makeZIP := func(name string, checkID string) string {
		t.Helper()
		bundle := filepath.Join(root, name)
		args := append([]string{"run"}, inputs...)
		args = append(args, "--before-ref", base, "--after-ref", head,
			"--github-repository", repository, "--github-pr", "17", "--github-run-id", "103", "--github-run-attempt", "1",
			"--output", bundle)
		if checkID != "" {
			args = append(args, "--github-check-run-id", checkID)
		}
		pilotCommand(t, 1, args...)
		zipName := name + ".zip"
		pilotCommand(t, 0, "pack", "--bundle", bundle, "--output", filepath.Join(root, zipName))
		return zipName
	}
	observeZIP, blockZIP := makeZIP("observe", ""), makeZIP("block", "")
	run := reviewbundle.GitHubRun{Repository: repository, PullRequest: 17, RunID: 103, RunAttempt: 1}
	expect := func(name, bundle, version string, checkID uint64) string {
		t.Helper()
		result := map[string]any{"schema_version": version,
			"archive_sha256": fmt.Sprintf("%x", sha256.Sum256(pilotRead(t, filepath.Join(root, bundle)))),
			"before_ref":     base, "after_ref": head, "github": run}
		if checkID != 0 {
			result["check_run_id"] = checkID
		}
		write(name, result)
		return name
	}
	observeReceipt := expect("observe-check.json", observeZIP, "v2", 51001)
	blockReceipt := expect("block-check.json", blockZIP, "v2", 51002)
	write("legacy.json", map[string]any{
		"schema_version": "v1", "archive_sha256": fmt.Sprintf("%x", sha256.Sum256(pilotRead(t, filepath.Join(root, blockZIP)))),
		"before_ref": base, "after_ref": head, "github": run,
	})

	planCases := []map[string]any{
		{"id": "observe", "expected": "blocked", "pull_request": 17, "mode": "observe"},
		{"id": "block", "expected": "blocked", "pull_request": 17, "mode": "block"},
		{"id": "failed", "expected": "execution_error", "pull_request": 17},
	}
	planData := map[string]any{"schema_version": "v1", "project": "demo-app", "repository": repository,
		"starts_at": now.Add(-time.Hour), "ends_at": now.Add(time.Hour), "cases": planCases}
	plan := write("plan.json", planData)
	first := map[string]any{"id": "observe", "bundle": observeZIP, "archive_expectation": observeReceipt,
		"check":        reviewbundle.ObservationCheck{Mode: "observe", Conclusion: "success"},
		"pr_opened_at": now.Add(-time.Minute), "result_available_at": now.Add(time.Minute)}
	second := map[string]any{"id": "block", "bundle": blockZIP, "archive_expectation": blockReceipt,
		"check":        reviewbundle.ObservationCheck{Mode: "block", Conclusion: "failure"},
		"pr_opened_at": now.Add(-2 * time.Minute), "result_available_at": now.Add(time.Minute),
		"artifact_search_started_at": now.Add(time.Minute), "artifact_opened_at": now.Add(65 * time.Second)}
	failure := map[string]any{"id": "failed", "check_run_id": 51003, "pr_opened_at": now, "result_available_at": now,
		"check":   reviewbundle.ObservationCheck{Mode: "observe", Conclusion: "failure"},
		"failure": map[string]any{"kind": "upload", "at": now, "github": run}}
	withResults := func(cases ...map[string]any) []string {
		t.Helper()
		results := write("results.json", map[string]any{"schema_version": "v1", "cases": cases})
		return []string{"observe", "--plan", plan, "--results", results}
	}
	raw := pilotCommand(t, 0, withResults(second, failure, first)...)
	var report reviewbundle.ObservationReport
	if err := json.Unmarshal(raw, &report); err != nil || report.Blocked != 2 || report.ExecutionErrors != 1 || report.Pending != 0 ||
		report.CheckMismatches != 0 || report.CheckGateMismatches != 0 || len(report.Cases) != 3 {
		t.Fatalf("same-attempt observation failed: %s (%v)", raw, err)
	}
	if report.Cases[0].CheckRunID != 51001 || report.Cases[1].CheckRunID != 51002 || report.Cases[2].CheckRunID != 51003 ||
		report.Cases[0].ArchiveSHA256 == report.Cases[1].ArchiveSHA256 ||
		report.Cases[0].ResultSeconds == nil || *report.Cases[0].ResultSeconds != 120 ||
		report.Cases[1].ArtifactSearchSeconds == nil || *report.Cases[1].ArtifactSearchSeconds != 5 {
		t.Fatalf("checks or timings were conflated: %+v", report.Cases)
	}
	if report.Cases[0].ExpectedCheckConclusion != "success" || report.Cases[1].ExpectedCheckConclusion != "failure" ||
		report.Cases[2].ExpectedCheckConclusion != "" {
		t.Fatalf("incorrect conclusion expectations for the actual outcomes: %+v", report.Cases)
	}
	wantResults := reviewbundle.ObservationTiming{Samples: 3, MedianSeconds: 120, MaxSeconds: 180}
	wantSearch := reviewbundle.ObservationTiming{Samples: 1, MedianSeconds: 5, MaxSeconds: 5}
	if report.ResultTiming == nil || *report.ResultTiming != wantResults ||
		report.ArtifactSearchTiming == nil || *report.ArtifactSearchTiming != wantSearch {
		t.Fatalf("incorrect timing summary: %s", raw)
	}

	evaluated := report.Cases[0].Review.EvaluatedAt
	stamp := evaluated.Truncate(time.Second)
	const prName = "pull-request.json"
	pr := map[string]any{
		"number": 17, "created_at": stamp.Add(-2 * time.Minute),
		"base": map[string]any{"repo": map[string]any{"full_name": repository}},
		"head": map[string]any{"sha": strings.Repeat("c", 40)},
		"body": "private-note-not-needed-for-timing",
	}
	write(prName, pr)
	job := map[string]any{
		"id": 51001, "run_id": 103, "run_attempt": 1,
		"run_url":       "https://api.github.com/repos/" + repository + "/actions/runs/103",
		"check_run_url": "https://api.github.com/repos/" + repository + "/check-runs/51001",
		"head_sha":      head, "status": "completed", "conclusion": "success",
		"created_at": stamp.Add(-10 * time.Second), "started_at": stamp.Add(-5 * time.Second),
		"completed_at": stamp.Add(20 * time.Second),
	}
	const jobName = "observed-job.json"
	write(jobName, job)
	timed := maps.Clone(first)
	timed["github_timing"] = map[string]string{"pull_request": prName, "job": jobName}
	done := maps.Clone(failure)
	delete(done, "pr_opened_at")
	delete(done, "result_available_at")
	done["failure"] = map[string]any{"kind": "upload", "at": stamp.Add(900 * time.Millisecond), "github": run}
	failedJob := maps.Clone(job)
	failedJob["id"], failedJob["conclusion"] = 51003, "failure"
	failedJob["check_run_url"] = "https://api.github.com/repos/" + repository + "/check-runs/51003"
	failedJob["created_at"], failedJob["started_at"], failedJob["completed_at"] = stamp, stamp, stamp
	write("failed-job.json", failedJob)
	done["github_timing"] = map[string]string{"pull_request": prName, "job": "failed-job.json"}
	timingRaw := pilotCommand(t, 0, withResults(done, timed)...)
	var measured reviewbundle.ObservationReport
	if err := json.Unmarshal(timingRaw, &measured); err != nil || bytes.Contains(timingRaw, []byte("private-note")) {
		t.Fatalf("observation leaked API details or lost timing: %s (%v)", timingRaw, err)
	}
	if got := measured.Cases[0].GitHubTiming; got == nil || got.HeadSHA != head || got.Conclusion != "success" ||
		got.ResultSeconds != 140 || got.QueueSeconds != 5 || got.RunSeconds != 25 ||
		got.PullRequestSHA256 != fmt.Sprintf("%x", sha256.Sum256(pilotRead(t, filepath.Join(root, prName)))) ||
		got.JobSHA256 != fmt.Sprintf("%x", sha256.Sum256(pilotRead(t, filepath.Join(root, jobName)))) {
		t.Fatalf("incorrect completed-check timing: %+v", got)
	}
	if got := measured.Cases[2].GitHubTiming; got == nil || got.Conclusion != "failure" ||
		got.ResultSeconds != 120 || got.QueueSeconds != 0 || got.RunSeconds != 0 || measured.Cases[2].ResultSeconds != nil {
		t.Fatalf("incorrect whole-second failure timing: %+v", measured.Cases[2])
	}
	if r, q, j, user := measured.GitHubResultTiming, measured.GitHubQueueTiming, measured.GitHubRunTiming, measured.ResultTiming; r == nil || *r != (reviewbundle.ObservationTiming{Samples: 2, MedianSeconds: 130, MaxSeconds: 140}) ||
		q == nil || *q != (reviewbundle.ObservationTiming{Samples: 2, MedianSeconds: 2.5, MaxSeconds: 5}) ||
		j == nil || *j != (reviewbundle.ObservationTiming{Samples: 2, MedianSeconds: 12.5, MaxSeconds: 25}) ||
		user == nil || *user != (reviewbundle.ObservationTiming{Samples: 1, MedianSeconds: 120, MaxSeconds: 120}) {
		t.Fatalf("manual and GitHub timing were conflated: %s", timingRaw)
	}
	for _, tc := range []struct {
		change  map[string]any
		message string
	}{
		{map[string]any{"id": 51002}, "differs from the recorded repository, check run or attempt"},
		{map[string]any{"run_attempt": 2}, "differs from the recorded repository, check run or attempt"},
		{map[string]any{"run_id": 104}, "differs from the recorded repository, check run or attempt"},
		{map[string]any{"head_sha": strings.Repeat("c", 40)}, "differs from the recorded candidate commit"},
		{map[string]any{"status": "in_progress"}, "requires a completed job"},
		{map[string]any{"conclusion": "failure"}, "job conclusion differs from the observed check"},
		{map[string]any{"completed_at": stamp.Add(-time.Second)}, "dates are out of order or exclude"},
	} {
		changed := maps.Clone(job)
		maps.Copy(changed, tc.change)
		write(jobName, changed)
		pilotFailure(t, tc.message, withResults(timed)...)
	}
	write(jobName, job)
	otherPR := maps.Clone(pr)
	otherPR["number"] = 18
	write(prName, otherPR)
	pilotFailure(t, "differs from the recorded repository or PR", withResults(timed)...)
	write(prName, pr)
	unbound := maps.Clone(timed)
	delete(unbound, "archive_expectation")
	unbound["check_run_id"] = 51001
	pilotFailure(t, "github_timing requires a check_run_id from the verified bundle or its ZIP expectation", withResults(unbound)...)
	escapes := maps.Clone(timed)
	escapes["github_timing"] = map[string]string{"pull_request": prName, "job": "../other-job.json"}
	pilotFailure(t, "use a relative JSON path inside the results directory", withResults(escapes)...)

	duplicateID := expect("duplicate-id.json", blockZIP, "v2", 51001)
	duplicateZIP := expect("duplicate-zip.json", observeZIP, "v2", 51002)
	missingID := expect("missing-id.json", blockZIP, "v2", 0)
	v1WithID := expect("unexpected-id.json", blockZIP, "v1", 51002)
	for _, tc := range []struct {
		change  map[string]any
		message string
	}{
		{map[string]any{"archive_expectation": observeReceipt}, "ZIP SHA-256 differs"},
		{map[string]any{"check_run_id": 51099}, "check_run_id differs from the verified ZIP expectation"},
		{map[string]any{"archive_expectation": duplicateID}, "repeats a GitHub check run"},
		{map[string]any{"bundle": observeZIP, "archive_expectation": duplicateZIP}, "repeats a review bundle"},
		{map[string]any{"archive_expectation": "legacy.json"}, "repeats a GitHub attempt"},
		{map[string]any{"archive_expectation": missingID}, "v2 review expectation requires a positive check_run_id"},
		{map[string]any{"archive_expectation": v1WithID}, "check_run_id requires review expectation schema_version v2"},
		{map[string]any{"artifact_search_started_at": now.Add(-time.Minute)}, "timing precedes the relevant event"},
		{map[string]any{"pr_opened_at": now.Add(time.Minute), "result_available_at": now.Add(2 * time.Minute)}, "timing precedes the relevant event"},
	} {
		changed := maps.Clone(second)
		maps.Copy(changed, tc.change)
		pilotFailure(t, tc.message, withResults(first, changed)...)
	}

	recordedZIP := makeZIP("recorded", "51001")
	recorded := maps.Clone(first)
	recorded["bundle"] = recordedZIP
	delete(recorded, "archive_expectation")
	raw = pilotCommand(t, 0, withResults(recorded, second)...)
	var recordedReport reviewbundle.ObservationReport
	if err := json.Unmarshal(raw, &recordedReport); err != nil {
		t.Fatal(err)
	}
	if recordedReport.Cases[0].CheckRunID != 51001 || recordedReport.Cases[1].CheckRunID != 51002 {
		t.Fatalf("the bundle check ID and the legacy receipt check ID should both be used: %s", raw)
	}
	recorded["check_run_id"] = 51099
	pilotFailure(t, "check_run_id differs from the recorded GitHub check run", withResults(recorded)...)
	delete(recorded, "check_run_id")
	recorded["archive_expectation"] = expect("wrong-recorded-check.json", recordedZIP, "v2", 51002)
	pilotFailure(t, "ZIP check_run_id differs from the expected check run", withResults(recorded)...)

	// A job can fail after saving a complete policy evaluation.
	planCases[0]["expected"] = "passed"
	write("plan.json", planData)
	finished := evaluated.Add(time.Minute).Truncate(time.Second)
	failedRun := run
	failedRun.CheckRunID = 51001
	partialFailure := reviewbundle.ObservationFailure{Kind: "revision", At: finished, GitHub: failedRun}
	partial := maps.Clone(first)
	partial["failure"] = partialFailure
	partial["check"] = reviewbundle.ObservationCheck{Mode: "observe", Conclusion: "failure"}
	partial["pr_opened_at"], partial["result_available_at"] = finished.Add(-2*time.Minute), finished
	partial["artifact_search_started_at"], partial["artifact_opened_at"] = evaluated.Add(10*time.Second), evaluated.Add(12*time.Second)
	raw = pilotCommand(t, 0, withResults(partial)...)
	var partialReport reviewbundle.ObservationReport
	if err := json.Unmarshal(raw, &partialReport); err != nil || partialReport.ExecutionErrors != 1 ||
		partialReport.ExecutionErrorsWithBundle != 1 || partialReport.Passed != 0 || partialReport.Blocked != 0 ||
		partialReport.UnexpectedNetworkBlocks != 0 || partialReport.CheckGateMismatches != 0 || partialReport.ExpectationMismatches != 1 {
		t.Fatalf("an execution failure was counted as a policy outcome: %s (%v)", raw, err)
	}
	if got := partialReport.Cases[0]; got.Actual != "execution_error" || got.Review == nil ||
		got.Review.Candidate.Blocking == 0 || got.CheckRunID != 51001 || got.Failure == nil || got.Failure.Kind != "revision" ||
		got.ExpectedCheckConclusion != "" || got.ResultSeconds == nil || *got.ResultSeconds != 120 ||
		got.ArtifactSearchSeconds == nil || *got.ArtifactSearchSeconds != 2 {
		t.Fatalf("the failed check lost verified evidence or timing: %s", raw)
	}

	canceled := maps.Clone(partial)
	canceled["bundle"] = recordedZIP
	delete(canceled, "archive_expectation")
	recordedAt := recordedReport.Cases[0].Review.EvaluatedAt
	canceledAt := recordedAt.Add(time.Minute).Truncate(time.Second)
	canceled["failure"] = reviewbundle.ObservationFailure{Kind: "canceled", At: canceledAt, GitHub: run}
	canceled["check_run_id"] = 51001
	canceled["check"] = reviewbundle.ObservationCheck{Mode: "observe", Conclusion: "cancelled"}
	canceled["github_timing"] = map[string]string{"pull_request": prName, "job": jobName}
	canceled["pr_opened_at"], canceled["result_available_at"] = canceledAt.Add(-2*time.Minute), canceledAt
	canceled["artifact_search_started_at"], canceled["artifact_opened_at"] = recordedAt.Add(10*time.Second), recordedAt.Add(12*time.Second)
	canceledJob := maps.Clone(job)
	canceledJob["conclusion"], canceledJob["completed_at"] = "cancelled", canceledAt
	write(jobName, canceledJob)
	raw = pilotCommand(t, 0, withResults(canceled)...)
	if err := json.Unmarshal(raw, &partialReport); err != nil || partialReport.Cases[0].GitHubTiming == nil ||
		partialReport.Cases[0].GitHubTiming.Conclusion != "cancelled" || partialReport.Cases[0].Failure.Kind != "canceled" {
		t.Fatalf("the canceled check lost its completed job evidence: %s (%v)", raw, err)
	}
	invalidJob := maps.Clone(canceledJob)
	invalidJob["started_at"] = recordedAt.Truncate(time.Second).Add(time.Second)
	write(jobName, invalidJob)
	pilotFailure(t, "dates are out of order or exclude the recorded evaluation", withResults(canceled)...)

	for _, tc := range []struct {
		failure reviewbundle.ObservationFailure
		message string
	}{
		{reviewbundle.ObservationFailure{Kind: "checkout", At: finished, GitHub: failedRun}, "cannot retain a completed review bundle"},
		{reviewbundle.ObservationFailure{Kind: "input", At: finished, GitHub: failedRun}, "cannot retain a completed review bundle"},
		{reviewbundle.ObservationFailure{Kind: "revision", At: finished, GitHub: run}, "same verified check_run_id"},
		{reviewbundle.ObservationFailure{Kind: "revision", At: evaluated.Add(-2 * time.Second), GitHub: failedRun}, "precedes the saved review evaluation"},
	} {
		changed := maps.Clone(partial)
		changed["failure"] = tc.failure
		pilotFailure(t, tc.message, withResults(changed)...)
	}
	for _, changeRun := range []reviewbundle.GitHubRun{
		{Repository: repository, PullRequest: 17, RunID: 104, RunAttempt: 1, CheckRunID: 51001},
		{Repository: repository, PullRequest: 17, RunID: 103, RunAttempt: 2, CheckRunID: 51001},
	} {
		changed := maps.Clone(partial)
		changed["failure"] = reviewbundle.ObservationFailure{Kind: "revision", At: finished, GitHub: changeRun}
		pilotFailure(t, "same GitHub run and attempt", withResults(changed)...)
	}
	wrongCheck := maps.Clone(partial)
	wrongCheck["check"] = reviewbundle.ObservationCheck{Mode: "observe", Conclusion: "success"}
	pilotFailure(t, "requires a non-successful check", withResults(wrongCheck)...)

	// A plan mismatch and a check that disagrees with the gate are independent.
	planCases[0]["expected"], planCases[0]["mode"] = "blocked", "block"
	planCases[1]["expected"] = "passed"
	write("plan.json", planData)
	mismatched := maps.Clone(second)
	mismatched["check"] = reviewbundle.ObservationCheck{Mode: "block", Conclusion: "success"}
	raw = pilotCommand(t, 0, withResults(first, mismatched)...)
	report = reviewbundle.ObservationReport{}
	if err := json.Unmarshal(raw, &report); err != nil || report.CheckMismatches != 1 ||
		report.CheckGateMismatches != 1 || report.ExpectationMismatches != 1 {
		t.Fatalf("planned and observed gate mismatches were conflated: %s (%v)", raw, err)
	}
	if report.Cases[0].CheckExpectation != "mismatch" || report.Cases[0].CheckGateMismatch ||
		report.Cases[1].CheckExpectation != "matched" || !report.Cases[1].CheckGateMismatch ||
		report.Cases[1].ExpectedCheckConclusion != "failure" {
		t.Fatalf("incorrect mismatch details: %+v", report.Cases)
	}
	wantResults = reviewbundle.ObservationTiming{Samples: 2, MedianSeconds: 150, MaxSeconds: 180}
	if report.ResultTiming == nil || *report.ResultTiming != wantResults || report.Pending != 1 {
		t.Fatalf("missing case affected the even-sample timings: %s", raw)
	}

	planCases[0]["mode"], planCases[0]["check_conclusion"] = "observe", "failure"
	write("plan.json", planData)
	disagreesWithGate := maps.Clone(first)
	disagreesWithGate["check"] = reviewbundle.ObservationCheck{Mode: "observe", Conclusion: "failure"}
	raw = pilotCommand(t, 0, withResults(disagreesWithGate)...)
	report = reviewbundle.ObservationReport{}
	if err := json.Unmarshal(raw, &report); err != nil || report.CheckMismatches != 0 || report.CheckGateMismatches != 1 ||
		report.Cases[0].CheckExpectation != "matched" || report.Cases[0].ExpectedCheckConclusion != "success" {
		t.Fatalf("an explicit planned conclusion changed the check-versus-gate expectation: %s (%v)", raw, err)
	}
}

// Exercise both JSON examples with actual bundles at the dates shown in the guide.
func TestReviewPilotObservationDocumentation(t *testing.T) {
	document := pilotRead(t, "../../docs/platform-pilot-acceptance.md")
	rest := strings.ReplaceAll(string(document), "\r\n", "\n")
	root := t.TempDir()
	paths := make([]string, 0, 2)
	for _, filename := range []string{"observation-plan.json", "observation-results.json"} {
		_, body, found := strings.Cut(rest, "```json\n")
		example, remaining, closed := strings.Cut(body, "\n```")
		if !found || !closed {
			t.Fatalf("could not find the %s example in the acceptance guide", filename)
		}
		path := filepath.Join(root, filename)
		pilotWrite(t, path, []byte(example))
		paths = append(paths, path)
		rest = remaining
	}
	passOutput := pilotCommand(t, 0, "observe", "--plan", paths[0])
	var draft reviewbundle.ObservationReport
	if err := json.Unmarshal(passOutput, &draft); err != nil || draft.Pending != 7 || draft.Cases[0].CheckExpectation != "pending" ||
		draft.Cases[6].CheckExpectation != "pending" || draft.Cases[6].PlannedCheck == nil || draft.Cases[6].PlannedCheck.Conclusion != "cancelled" {
		t.Fatalf("invalid documentation observation plan: %s (%v)", passOutput, err)
	}

	after, profile, _ := pilotInputs(t)
	before := filepath.Join(filepath.Dir(after), "기준 입력")
	ref := strings.Repeat("a", 40)
	evaluated := time.Date(2026, 12, 8, 9, 1, 0, 0, time.UTC)
	save := func(name string, pr, run uint64, wantExit int) string {
		t.Helper()
		prepared, err := reviewbundle.Prepare(t.Context(), profile, before, after)
		if err != nil {
			t.Fatal(err)
		}
		result, err := prepared.Compare(ref, ref, reviewbundle.GitHubRun{
			Repository: "owner/repo", PullRequest: pr, RunID: run, RunAttempt: 1,
		}, evaluated)
		if err != nil {
			t.Fatal(err)
		}
		output := filepath.Join(root, name)
		if m, err := result.Save(output, []byte("<p>검토</p>"), []byte("<p>Review</p>")); err != nil || m.ExitCode != wantExit {
			t.Fatalf("documentation bundle %s has exit code %d, want %d (%v)", name, m.ExitCode, wantExit, err)
		}
		return output
	}
	save("pr-18", 18, 102, 1)
	save("pr-18-block", 18, 105, 1)
	pilotWrite(t, filepath.Join(after, "docs", "examples", "network-migration", "after.yaml"),
		pilotRead(t, filepath.Join(pilotExample, "before.yaml")))
	pass := save("pr-17", 17, 101, 0)
	save("pr-17-block", 17, 104, 0)
	pilotCommand(t, 0, "pack", "--bundle", pass, "--output", filepath.Join(root, "pr-17.zip"))

	out := pilotCommand(t, 0, "observe", "--plan", paths[0], "--results", paths[1])
	var report reviewbundle.ObservationReport
	if err := json.Unmarshal(out, &report); err != nil || report.Passed != 2 || report.Blocked != 2 ||
		report.ExecutionErrors != 3 || report.Pending != 0 || report.ExpectationMismatches != 0 || report.CheckMismatches != 0 ||
		report.ConfirmedFalsePositives != 0 || report.AssessmentCounts["configuration"] != 1 {
		t.Fatalf("documentation examples produced unexpected results: %s (%v)", out, err)
	}
	for i, want := range []reviewbundle.ObservationCheck{
		{Mode: "observe", Conclusion: "success"},
		{Mode: "block", Conclusion: "success"},
		{Mode: "observe", Conclusion: "success"},
		{Mode: "block", Conclusion: "failure"},
		{Mode: "observe", Conclusion: "failure"},
		{Mode: "block", Conclusion: "failure"},
		{Mode: "observe", Conclusion: "cancelled"},
	} {
		item := report.Cases[i]
		if item.CheckExpectation != "matched" || item.PlannedCheck == nil || *item.PlannedCheck != want ||
			item.ObservedCheck == nil || *item.ObservedCheck != want {
			t.Fatalf("incorrect check for %q: %+v", item.ID, item)
		}
	}
	var results struct {
		SchemaVersion string                       `json:"schema_version"`
		Cases         []map[string]json.RawMessage `json:"cases"`
	}
	if err := json.Unmarshal(pilotRead(t, paths[1]), &results); err != nil {
		t.Fatal(err)
	}
	runWithCheck := func(t *testing.T, caseIndex int, check string, errorText string) {
		t.Helper()
		record := results.Cases[caseIndex]
		if check == "" {
			delete(record, "check")
		} else {
			record["check"] = json.RawMessage(check)
		}
		data, err := json.Marshal(results)
		if err != nil {
			t.Fatal(err)
		}
		pilotWrite(t, paths[1], data)
		args := []string{"observe", "--plan", paths[0], "--results", paths[1]}
		if errorText != "" {
			pilotFailure(t, errorText, args...)
			return
		}
		raw := pilotCommand(t, 0, args...)
		var mismatch reviewbundle.ObservationReport
		if err := json.Unmarshal(raw, &mismatch); err != nil || mismatch.CheckMismatches != 1 ||
			mismatch.ExpectationMismatches != 0 || mismatch.Cases[caseIndex].Expectation != "matched" ||
			mismatch.Cases[caseIndex].Actual != report.Cases[caseIndex].Actual ||
			mismatch.Cases[caseIndex].CheckExpectation != "mismatch" {
			t.Fatalf("check mismatch changed the gate result: %s (%v)", raw, err)
		}
	}
	t.Run("different conclusion", func(t *testing.T) {
		runWithCheck(t, 2, `{"mode":"observe","conclusion":"failure"}`, "")
	})
	t.Run("different mode", func(t *testing.T) {
		runWithCheck(t, 2, `{"mode":"block","conclusion":"success"}`, "")
	})
	t.Run("pending check conclusion", func(t *testing.T) {
		runWithCheck(t, 2, `{"mode":"observe","conclusion":"in_progress"}`, "final GitHub check conclusion")
	})
	t.Run("unexpected failure during planned cancellation", func(t *testing.T) {
		results.Cases[2]["check"] = json.RawMessage(`{"mode":"observe","conclusion":"success"}`)
		results.Cases[6]["failure"] = json.RawMessage(`{"kind":"other","at":"2026-12-08T09:11:00Z","github":{"repository":"owner/repo","pull_request":20,"run_id":107,"run_attempt":1}}`)
		runWithCheck(t, 6, `{"mode":"observe","conclusion":"failure"}`, "")
	})
	t.Run("missing check", func(t *testing.T) {
		runWithCheck(t, 2, "", "planned check requires an observed check")
	})

	plan := pilotRead(t, paths[0])
	for _, tc := range []struct {
		field       string
		replacement string
		message     string
	}{
		{`"mode": "observe"`, `"mode": "off"`, "invalid check mode"},
		{`"mode": "observe", "check_conclusion": "cancelled"`, `"check_conclusion": "cancelled"`, "check_conclusion requires a check mode"},
		{`"check_conclusion": "cancelled"`, `"check_conclusion": "in_progress"`, "must be a final GitHub check conclusion"},
	} {
		modified := bytes.Replace(plan, []byte(tc.field), []byte(tc.replacement), 1)
		if bytes.Equal(modified, plan) {
			t.Fatalf("could not replace %s in the observation plan", tc.field)
		}
		pilotWrite(t, paths[0], modified)
		pilotFailure(t, tc.message, "observe", "--plan", paths[0])
	}
}
