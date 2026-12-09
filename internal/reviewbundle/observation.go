package reviewbundle

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
)

type observationPlan struct {
	SchemaVersion string            `json:"schema_version"`
	Project       string            `json:"project"`
	Repository    string            `json:"repository,omitempty"`
	StartsAt      time.Time         `json:"starts_at"`
	EndsAt        time.Time         `json:"ends_at"`
	Cases         []observationCase `json:"cases"`
}

type observationCase struct {
	ID              string `json:"id"`
	Expected        string `json:"expected"`
	PullRequest     uint64 `json:"pull_request,omitempty"`
	Mode            string `json:"mode,omitempty"`
	CheckConclusion string `json:"check_conclusion,omitempty"`
}

type observationRecord struct {
	ID                 string                 `json:"id"`
	Bundle             string                 `json:"bundle,omitempty"`
	ArchiveExpectation *string                `json:"archive_expectation,omitempty"`
	CheckRunID         uint64                 `json:"check_run_id,omitempty"`
	Failure            *ObservationFailure    `json:"failure,omitempty"`
	Assessment         *ObservationAssessment `json:"assessment,omitempty"`
	Check              *ObservationCheck      `json:"check,omitempty"`
	GitHubTiming       *githubTimingFiles     `json:"github_timing,omitempty"`
	OpenedAt           *time.Time             `json:"pr_opened_at,omitempty"`
	AvailableAt        *time.Time             `json:"result_available_at,omitempty"`
	SearchAt           *time.Time             `json:"artifact_search_started_at,omitempty"`
	AccessAt           *time.Time             `json:"artifact_opened_at,omitempty"`
}

// ObservationCheck is the mode and terminal GitHub check conclusion recorded for a case.
type ObservationCheck struct {
	Mode       string `json:"mode"`
	Conclusion string `json:"conclusion"`
}

func (c ObservationCheck) validate() error {
	if c.Mode != "observe" && c.Mode != "block" {
		return fmt.Errorf("check mode must be observe or block")
	}
	if !validCheckConclusion(c.Conclusion) {
		return fmt.Errorf("check conclusion must be a final GitHub check conclusion")
	}
	return nil
}

func validCheckConclusion(conclusion string) bool {
	switch conclusion {
	case "action_required", "cancelled", "failure", "neutral", "success", "skipped", "stale", "timed_out":
		return true
	default:
		return false
	}
}

type ObservationFailure struct {
	Kind   string    `json:"kind"`
	At     time.Time `json:"at"`
	GitHub GitHubRun `json:"github"`
}

// ObservationAssessment records a team's classification and its review evidence.
type ObservationAssessment struct {
	Category               string `json:"category"`
	Reference              string `json:"reference"`
	ConfirmedFalsePositive bool   `json:"confirmed_false_positive,omitempty"`
}

func (a ObservationAssessment) validate(expected, actual string) error {
	switch a.Category {
	case "tool", "configuration", "evidence", "operations":
	default:
		return fmt.Errorf("assessment category must be tool, configuration, evidence or operations")
	}
	if a.Reference == "" || a.Reference != strings.TrimSpace(a.Reference) ||
		len(a.Reference) > 256 || strings.ContainsFunc(a.Reference, unicode.IsControl) {
		return fmt.Errorf("assessment requires a nonempty reference of at most 256 bytes")
	}
	if a.ConfirmedFalsePositive && (expected != "passed" || actual != "blocked") {
		return fmt.Errorf("a confirmed false positive requires a planned pass that was blocked")
	}
	return nil
}

type ObservedCase struct {
	ID                      string                   `json:"id"`
	Expected                string                   `json:"expected"`
	Actual                  string                   `json:"actual"`
	Expectation             string                   `json:"expectation"`
	PlannedCheck            *ObservationCheck        `json:"planned_check,omitempty"`
	ObservedCheck           *ObservationCheck        `json:"observed_check,omitempty"`
	CheckExpectation        string                   `json:"check_expectation,omitempty"`
	ExpectedCheckConclusion string                   `json:"expected_check_conclusion,omitempty"`
	CheckGateMismatch       bool                     `json:"check_gate_mismatch,omitempty"`
	Review                  *ReviewSnapshot          `json:"review,omitempty"`
	Failure                 *ObservationFailure      `json:"failure,omitempty"`
	Assessment              *ObservationAssessment   `json:"assessment,omitempty"`
	ReviewInputs            []InputDigest            `json:"review_inputs,omitempty"`
	InputSetSHA256          string                   `json:"input_set_sha256,omitempty"`
	ArchiveSHA256           string                   `json:"archive_sha256,omitempty"`
	CheckRunID              uint64                   `json:"check_run_id,omitempty"`
	PlannedPullRequest      uint64                   `json:"planned_pull_request,omitempty"`
	BaselineBlocking        int                      `json:"baseline_blocking,omitempty"`
	EvidenceGap             bool                     `json:"evidence_gap,omitempty"`
	UnexpectedNetworkBlock  bool                     `json:"unexpected_network_block,omitempty"`
	AcceptedException       bool                     `json:"accepted_exception,omitempty"`
	ResultSeconds           *float64                 `json:"pr_to_result_seconds,omitempty"`
	ArtifactSearchSeconds   *float64                 `json:"artifact_search_seconds,omitempty"`
	GitHubTiming            *ObservationGitHubTiming `json:"github_timing,omitempty"`
}

type ObservationTiming struct {
	Samples       int     `json:"samples"`
	MedianSeconds float64 `json:"median_seconds"`
	MaxSeconds    float64 `json:"max_seconds"`
}

type ObservationReport struct {
	SchemaVersion             string             `json:"schema_version"`
	Project                   string             `json:"project"`
	Repository                string             `json:"repository,omitempty"`
	PlanSHA256                string             `json:"plan_sha256"`
	ResultsSHA256             string             `json:"results_sha256,omitempty"`
	StartsAt                  time.Time          `json:"starts_at"`
	EndsAt                    time.Time          `json:"ends_at"`
	Cases                     []ObservedCase     `json:"cases"`
	Pending                   int                `json:"pending"`
	Passed                    int                `json:"passed"`
	Blocked                   int                `json:"blocked"`
	ExecutionErrors           int                `json:"execution_errors"`
	ExecutionErrorsWithBundle int                `json:"execution_errors_with_bundle,omitempty"`
	ExpectationMismatches     int                `json:"expectation_mismatches"`
	CheckMismatches           int                `json:"check_mismatches,omitempty"`
	CheckGateMismatches       int                `json:"check_gate_mismatches,omitempty"`
	ResultTiming              *ObservationTiming `json:"pr_to_result_timing,omitempty"`
	ArtifactSearchTiming      *ObservationTiming `json:"artifact_search_timing,omitempty"`
	GitHubResultTiming        *ObservationTiming `json:"github_pr_to_completed_check_timing,omitempty"`
	GitHubQueueTiming         *ObservationTiming `json:"github_job_queue_timing,omitempty"`
	GitHubRunTiming           *ObservationTiming `json:"github_job_run_timing,omitempty"`
	EvidenceGapCases          int                `json:"evidence_gap_cases"`
	UnexpectedNetworkBlocks   int                `json:"unexpected_network_blocks"`
	AcceptedExceptionCases    int                `json:"accepted_exception_cases"`
	AssessmentCounts          map[string]int     `json:"assessment_counts,omitempty"`
	ConfirmedFalsePositives   int                `json:"confirmed_false_positives"`
}

func Observe(ctx context.Context, planFile, resultsFile string) (ObservationReport, error) {
	if err := CheckContext(ctx); err != nil {
		return ObservationReport{}, err
	}
	plan, planHash, err := readObservationPlan(planFile)
	if err != nil {
		return ObservationReport{}, fmt.Errorf("observation plan: %w", err)
	}
	if plan.SchemaVersion != SchemaVersion || !labelPattern.MatchString(plan.Project) ||
		plan.Repository != "" && !validGitHubRepository(plan.Repository) ||
		plan.StartsAt.IsZero() || !plan.EndsAt.After(plan.StartsAt) || len(plan.Cases) == 0 || len(plan.Cases) > 100 {
		return ObservationReport{}, fmt.Errorf("observation plan requires v1, a project, a valid time window and 1–100 cases")
	}
	report := ObservationReport{SchemaVersion: SchemaVersion, Project: plan.Project, Repository: plan.Repository,
		PlanSHA256: planHash, StartsAt: plan.StartsAt.UTC(), EndsAt: plan.EndsAt.UTC(), Cases: make([]ObservedCase, len(plan.Cases))}
	positions := make(map[string]int, len(plan.Cases))
	for i, item := range plan.Cases {
		if !labelPattern.MatchString(item.ID) {
			return ObservationReport{}, fmt.Errorf("invalid observation case ID at cases[%d]", i)
		}
		if _, exists := positions[item.ID]; exists {
			return ObservationReport{}, fmt.Errorf("duplicate observation case %q", item.ID)
		}
		switch item.Expected {
		case "passed", "blocked", "execution_error":
		default:
			return ObservationReport{}, fmt.Errorf("invalid expected outcome for %q", item.ID)
		}
		positions[item.ID] = i
		report.Cases[i] = ObservedCase{ID: item.ID, Expected: item.Expected, PlannedPullRequest: item.PullRequest,
			Actual: "pending", Expectation: "pending"}
		if item.Mode == "" {
			if item.CheckConclusion != "" {
				return ObservationReport{}, fmt.Errorf("check_conclusion requires a check mode for %q", item.ID)
			}
			continue
		}
		if item.Mode != "observe" && item.Mode != "block" {
			return ObservationReport{}, fmt.Errorf("invalid check mode for %q: use observe or block", item.ID)
		}
		conclusion := item.CheckConclusion
		if conclusion == "" {
			conclusion = expectedCheckConclusion(item.Expected, item.Mode)
		} else if !validCheckConclusion(conclusion) {
			return ObservationReport{}, fmt.Errorf("check_conclusion for %q must be a final GitHub check conclusion", item.ID)
		}
		report.Cases[i].PlannedCheck = &ObservationCheck{Mode: item.Mode, Conclusion: conclusion}
		report.Cases[i].CheckExpectation = "pending"
	}
	report.Pending = len(report.Cases)
	if resultsFile == "" {
		return report, nil
	}
	root, err := os.OpenRoot(filepath.Dir(resultsFile))
	if err != nil {
		return ObservationReport{}, fmt.Errorf("open observation results directory: %w", err)
	}
	defer root.Close()
	var results struct {
		SchemaVersion string              `json:"schema_version"`
		Cases         []observationRecord `json:"cases"`
	}
	raw, err := readRegular(root, filepath.Base(resultsFile), maxSettings)
	if err != nil {
		return ObservationReport{}, fmt.Errorf("read observation results: %w", err)
	}
	if err := strictJSON(raw, &results); err != nil {
		return ObservationReport{}, fmt.Errorf("invalid v1 observation results JSON: %w", err)
	}
	if results.SchemaVersion != SchemaVersion {
		return ObservationReport{}, fmt.Errorf("invalid v1 observation results JSON: schema_version must be v1")
	}
	report.ResultsSHA256 = digest(raw)
	type attempt struct {
		repository  string
		run, number uint64
	}
	type checkRun struct {
		repository string
		number     uint64
	}
	runIDs := make(map[attempt]bool)
	checkIDs := make(map[checkRun]bool)
	reviewIDs := make(map[string]bool)
	for _, record := range results.Cases {
		if err := CheckContext(ctx); err != nil {
			return ObservationReport{}, err
		}
		i, found := positions[record.ID]
		if !found || report.Cases[i].Actual != "pending" {
			return ObservationReport{}, fmt.Errorf("unknown or repeated observation case %q", record.ID)
		}
		item := &report.Cases[i]
		run, err := item.record(ctx, plan, root, record)
		if err != nil {
			return ObservationReport{}, fmt.Errorf("observation case %q: %w", item.ID, err)
		}
		if item.PlannedPullRequest != 0 && (run == nil || run.PullRequest != item.PlannedPullRequest) {
			return ObservationReport{}, fmt.Errorf("observation case %q belongs to a different pull request", item.ID)
		}
		if run != nil {
			repository := strings.ToLower(run.Repository)
			key := attempt{repository: repository, run: run.RunID, number: run.RunAttempt}
			hasCheckID := item.CheckRunID != 0
			if prevHasCheckID, seen := runIDs[key]; seen && (!prevHasCheckID || !hasCheckID) {
				return ObservationReport{}, fmt.Errorf("observation case %q repeats a GitHub attempt without distinct check run IDs", item.ID)
			}
			if hasCheckID {
				check := checkRun{repository: repository, number: item.CheckRunID}
				if checkIDs[check] {
					return ObservationReport{}, fmt.Errorf("observation case %q repeats a GitHub check run", item.ID)
				}
				checkIDs[check] = true
			}
			runIDs[key] = hasCheckID
		}
		if item.Review != nil {
			if reviewIDs[item.Review.ID] {
				return ObservationReport{}, fmt.Errorf("observation case %q repeats a review bundle", item.ID)
			}
			reviewIDs[item.Review.ID] = true
		}
		report.count(item)
	}
	if err := CheckContext(ctx); err != nil {
		return ObservationReport{}, err
	}
	report.summarizeTimings()
	return report, nil
}

func (item *ObservedCase) record(ctx context.Context, plan observationPlan, root *os.Root, record observationRecord) (*GitHubRun, error) {
	if record.Bundle == "" && record.Failure == nil {
		return nil, fmt.Errorf("provide a verified bundle or an execution failure")
	}
	if record.ArchiveExpectation != nil && record.Bundle == "" {
		return nil, fmt.Errorf("archive_expectation requires a ZIP bundle")
	}
	item.CheckRunID = record.CheckRunID
	if record.Failure != nil {
		failure := *record.Failure
		switch failure.Kind {
		case "checkout", "input", "revision", "timeout", "canceled", "upload", "other":
		default:
			return nil, fmt.Errorf("invalid execution failure kind")
		}
		if !failure.GitHub.valid() {
			return nil, fmt.Errorf("execution failure requires a GitHub run and attempt")
		}
		failure.At = failure.At.UTC()
		item.Failure = &failure
	}
	var run *GitHubRun
	var verifiedCheckID uint64
	var at time.Time
	if record.Bundle != "" {
		var err error
		run, verifiedCheckID, err = item.recordReview(ctx, plan, root, record)
		if err != nil {
			return nil, err
		}
		at = item.Review.EvaluatedAt
	}
	if item.Failure != nil {
		if item.Review != nil {
			if err := item.matchFailureWithReview(run, verifiedCheckID, record.CheckRunID); err != nil {
				return nil, err
			}
		}
		run, at = &item.Failure.GitHub, item.Failure.At
		if id := run.CheckRunID; id != 0 {
			if item.CheckRunID != 0 && item.CheckRunID != id {
				return nil, fmt.Errorf("check_run_id differs from the recorded GitHub check run")
			}
			item.CheckRunID = id
		}
		item.Actual = "execution_error"
	}
	if item.CheckRunID != 0 && run == nil {
		return nil, fmt.Errorf("check_run_id requires a GitHub run and attempt")
	}
	if plan.Repository != "" && (run == nil || !strings.EqualFold(run.Repository, plan.Repository)) {
		return nil, fmt.Errorf("GitHub repository differs from the plan")
	}
	if err := item.recordCheck(run, record.Check); err != nil {
		return nil, err
	}
	if at.Before(plan.StartsAt) || !at.Before(plan.EndsAt) {
		return nil, fmt.Errorf("execution is outside the observation window")
	}
	if timing := record.GitHubTiming; timing != nil {
		if item.Review != nil && verifiedCheckID == 0 {
			return nil, fmt.Errorf("github_timing requires a check_run_id from the verified bundle or its ZIP expectation")
		}
		if err := item.recordGitHubTiming(root, *timing, run, at); err != nil {
			return nil, err
		}
	}
	if item.Review != nil && item.Failure != nil &&
		((item.ObservedCheck != nil && item.ObservedCheck.Conclusion == "success") ||
			(item.GitHubTiming != nil && item.GitHubTiming.Conclusion == "success")) {
		return nil, fmt.Errorf("execution failure with a review bundle requires a non-successful check")
	}
	if record.OpenedAt != nil && record.OpenedAt.After(at) ||
		record.AvailableAt != nil && record.AvailableAt.Before(at) {
		return nil, fmt.Errorf("result or artifact timing precedes the relevant event")
	}
	if record.SearchAt != nil || record.AccessAt != nil {
		if item.Review == nil {
			return nil, fmt.Errorf("artifact search timing requires a review bundle")
		}
		availableAfter := item.Review.EvaluatedAt
		if item.Failure == nil && record.AvailableAt != nil {
			availableAfter = *record.AvailableAt
		}
		if record.SearchAt != nil && record.SearchAt.Before(availableAfter) {
			return nil, fmt.Errorf("result or artifact timing precedes the relevant event")
		}
	}
	var err error
	item.ResultSeconds, err = observationSeconds(record.OpenedAt, record.AvailableAt)
	if err != nil {
		return nil, fmt.Errorf("PR to result timing: %w", err)
	}
	item.ArtifactSearchSeconds, err = observationSeconds(record.SearchAt, record.AccessAt)
	if err != nil {
		return nil, fmt.Errorf("artifact search timing: %w", err)
	}
	item.Expectation = "matched"
	if item.Actual != item.Expected {
		item.Expectation = "mismatch"
	}
	if record.Assessment != nil {
		if err := record.Assessment.validate(item.Expected, item.Actual); err != nil {
			return nil, err
		}
		item.Assessment = record.Assessment
	}
	return run, nil
}

func (item *ObservedCase) recordReview(ctx context.Context, plan observationPlan, root *os.Root, record observationRecord) (*GitHubRun, uint64, error) {
	review, expectation, err := openObservationBundle(ctx, root, record.Bundle, record.ArchiveExpectation)
	if err != nil {
		return nil, 0, fmt.Errorf("verify bundle: %w", err)
	}
	if review.Project != plan.Project {
		return nil, 0, fmt.Errorf("bundle project differs from the plan")
	}
	var verifiedID uint64
	if expectation != nil {
		item.ArchiveSHA256 = expectation.ArchiveSHA256
		if id := expectation.CheckRunID; id != 0 {
			if item.CheckRunID != 0 && item.CheckRunID != id {
				return nil, 0, fmt.Errorf("check_run_id differs from the verified ZIP expectation")
			}
			item.CheckRunID, verifiedID = id, id
		}
	}
	if run := review.GitHub; run != nil && run.CheckRunID != 0 {
		if item.CheckRunID != 0 && item.CheckRunID != run.CheckRunID {
			return nil, 0, fmt.Errorf("check_run_id differs from the recorded GitHub check run")
		}
		item.CheckRunID, verifiedID = run.CheckRunID, run.CheckRunID
	}
	item.addReview(review)
	return review.GitHub, verifiedID, nil
}

func (item ObservedCase) matchFailureWithReview(run *GitHubRun, verifiedCheckID, reportedCheckID uint64) error {
	failure := item.Failure
	if failure.Kind == "checkout" || failure.Kind == "input" {
		return fmt.Errorf("%s failure cannot retain a completed review bundle", failure.Kind)
	}
	failedRun := failure.GitHub
	if run == nil || !strings.EqualFold(run.Repository, failedRun.Repository) || run.PullRequest != failedRun.PullRequest ||
		run.RunID != failedRun.RunID || run.RunAttempt != failedRun.RunAttempt {
		return fmt.Errorf("execution failure and review bundle must identify the same GitHub run and attempt")
	}
	failedCheckID := failedRun.CheckRunID
	if failedCheckID == 0 {
		failedCheckID = reportedCheckID
	}
	if verifiedCheckID == 0 || failedCheckID != verifiedCheckID {
		return fmt.Errorf("execution failure and review bundle must identify the same verified check_run_id")
	}
	// GitHub completion times can be recorded to whole seconds.
	if failure.At.Truncate(time.Second).Before(item.Review.EvaluatedAt.Truncate(time.Second)) {
		return fmt.Errorf("execution failure precedes the saved review evaluation")
	}
	return nil
}

func (item *ObservedCase) recordCheck(run *GitHubRun, check *ObservationCheck) error {
	if check == nil {
		if item.PlannedCheck != nil {
			return fmt.Errorf("a planned check requires an observed check")
		}
		return nil
	}
	if run == nil {
		return fmt.Errorf("an observed check requires a GitHub run and attempt")
	}
	if err := check.validate(); err != nil {
		return err
	}
	item.ObservedCheck = check
	if item.Review != nil && item.Failure == nil {
		item.ExpectedCheckConclusion = expectedCheckConclusion(item.Actual, check.Mode)
		item.CheckGateMismatch = check.Conclusion != item.ExpectedCheckConclusion
	}
	if item.PlannedCheck != nil {
		item.CheckExpectation = "matched"
		if *check != *item.PlannedCheck {
			item.CheckExpectation = "mismatch"
		}
	}
	return nil
}

func expectedCheckConclusion(outcome, mode string) string {
	if outcome == "passed" || outcome == "blocked" && mode == "observe" {
		return "success"
	}
	return "failure"
}

func (item *ObservedCase) addReview(review verifiedReview) {
	snapshot := review.reviewSnapshot()
	item.Review = &snapshot
	item.InputSetSHA256 = review.InputSetSHA256
	for _, input := range review.Inputs {
		switch input.Role {
		case "profile", "gate", "before.flow_capture", "after.flow_capture":
			item.ReviewInputs = append(item.ReviewInputs, input)
		}
	}
	item.Actual = "passed"
	if review.ExitCode == 1 {
		item.Actual = "blocked"
	}
	item.BaselineBlocking = review.Baseline.Blocking
	for _, gate := range review.gates {
		for _, decision := range gate.Decisions {
			item.AcceptedException = item.AcceptedException || decision.Decision == "accepted_exception"
			switch decision.Condition {
			case "cannot_compare", "target_evidence_missing":
				item.EvidenceGap = true
			case "target_policy_block", "partial_backend_block", "target_observed_drop":
				if blocks(decision) && item.Expected == "passed" && item.Failure == nil {
					item.UnexpectedNetworkBlock = true
				}
			}
		}
	}
}

func (report *ObservationReport) count(item *ObservedCase) {
	report.Pending--
	switch item.Actual {
	case "passed":
		report.Passed++
	case "blocked":
		report.Blocked++
	case "execution_error":
		report.ExecutionErrors++
		if item.Review != nil {
			report.ExecutionErrorsWithBundle++
		}
	}
	if item.Expectation == "mismatch" {
		report.ExpectationMismatches++
	}
	if item.CheckExpectation == "mismatch" {
		report.CheckMismatches++
	}
	if item.CheckGateMismatch {
		report.CheckGateMismatches++
	}
	if item.EvidenceGap && item.Failure == nil {
		report.EvidenceGapCases++
	}
	if item.UnexpectedNetworkBlock {
		report.UnexpectedNetworkBlocks++
	}
	if item.AcceptedException && item.Failure == nil {
		report.AcceptedExceptionCases++
	}
	if assessment := item.Assessment; assessment != nil {
		if report.AssessmentCounts == nil {
			report.AssessmentCounts = make(map[string]int)
		}
		report.AssessmentCounts[assessment.Category]++
		if assessment.ConfirmedFalsePositive {
			report.ConfirmedFalsePositives++
		}
	}
}

func (report *ObservationReport) summarizeTimings() {
	var results, searches []float64
	var githubResults, githubQueues, githubRuns []float64
	for _, item := range report.Cases {
		if timing := item.GitHubTiming; timing != nil {
			githubResults = append(githubResults, timing.ResultSeconds)
			githubQueues = append(githubQueues, timing.QueueSeconds)
			githubRuns = append(githubRuns, timing.RunSeconds)
		}
		if item.ResultSeconds != nil {
			results = append(results, *item.ResultSeconds)
		}
		if item.ArtifactSearchSeconds != nil {
			searches = append(searches, *item.ArtifactSearchSeconds)
		}
	}
	report.ResultTiming = summarizeObservationSeconds(results)
	report.ArtifactSearchTiming = summarizeObservationSeconds(searches)
	report.GitHubResultTiming = summarizeObservationSeconds(githubResults)
	report.GitHubQueueTiming = summarizeObservationSeconds(githubQueues)
	report.GitHubRunTiming = summarizeObservationSeconds(githubRuns)
}

func summarizeObservationSeconds(samples []float64) *ObservationTiming {
	if len(samples) == 0 {
		return nil
	}
	slices.Sort(samples)
	middle := len(samples) / 2
	median := samples[middle]
	if len(samples)%2 == 0 {
		median = (samples[middle-1] + median) / 2
	}
	return &ObservationTiming{Samples: len(samples), MedianSeconds: median, MaxSeconds: samples[len(samples)-1]}
}

func observationSeconds(start, end *time.Time) (*float64, error) {
	if start == nil && end == nil {
		return nil, nil
	}
	if start == nil || end == nil || start.IsZero() || end.Before(*start) {
		return nil, fmt.Errorf("both timestamps must be supplied in order")
	}
	seconds := end.Sub(*start).Seconds()
	return &seconds, nil
}

func readObservationPlan(filename string) (observationPlan, string, error) {
	var plan observationPlan
	root, err := os.OpenRoot(filepath.Dir(filename))
	if err != nil {
		return plan, "", err
	}
	defer root.Close()
	raw, err := readRegular(root, filepath.Base(filename), maxSettings)
	if err != nil {
		return plan, "", err
	}
	if err := strictJSON(raw, &plan); err != nil {
		return plan, "", err
	}
	return plan, digest(raw), nil
}

func openObservationBundle(ctx context.Context, root *os.Root, name string, expectationFile *string) (verifiedReview, *archiveExpectation, error) {
	if !relativePath(name) {
		return verifiedReview{}, nil, fmt.Errorf("use a relative bundle path inside the results directory")
	}
	name = filepath.FromSlash(name)
	info, err := root.Stat(name)
	if err != nil {
		return verifiedReview{}, nil, err
	}
	if info.IsDir() {
		if expectationFile != nil {
			return verifiedReview{}, nil, fmt.Errorf("archive_expectation requires a ZIP bundle")
		}
		bundle, err := root.OpenRoot(name)
		if err != nil {
			return verifiedReview{}, nil, err
		}
		defer bundle.Close()
		review, err := verifyDirectoryFiles(ctx, bundle, nil)
		return review, nil, err
	}
	if !info.Mode().IsRegular() {
		return verifiedReview{}, nil, fmt.Errorf("bundle must be a directory or a regular ZIP file")
	}
	file, err := root.Open(name)
	if err != nil {
		return verifiedReview{}, nil, err
	}
	defer file.Close()
	if expectationFile == nil {
		review, err := verifyArchiveFile(ctx, file, nil, nil)
		return review, nil, err
	}
	if !relativePath(*expectationFile) {
		return verifiedReview{}, nil, fmt.Errorf("use a relative archive_expectation path inside the results directory")
	}
	expected, err := readArchiveExpectation(root, filepath.FromSlash(*expectationFile))
	if err != nil {
		return verifiedReview{}, nil, err
	}
	review, err := verifyExpectedArchive(ctx, file, expected, nil)
	return review, &expected, err
}
