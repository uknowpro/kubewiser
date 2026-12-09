package reviewbundle

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type githubTimingFiles struct {
	PullRequest string `json:"pull_request"`
	Job         string `json:"job"`
}

// ObservationGitHubTiming records API timestamps and the digests of their source files.
type ObservationGitHubTiming struct {
	PullRequestSHA256 string    `json:"pull_request_sha256"`
	JobSHA256         string    `json:"job_sha256"`
	OpenedAt          time.Time `json:"pr_opened_at"`
	JobCreatedAt      time.Time `json:"job_created_at"`
	JobStartedAt      time.Time `json:"job_started_at"`
	JobCompletedAt    time.Time `json:"job_completed_at"`
	HeadSHA           string    `json:"head_sha"`
	Conclusion        string    `json:"conclusion"`
	ResultSeconds     float64   `json:"pr_to_completed_check_seconds"`
	QueueSeconds      float64   `json:"job_queue_seconds"`
	RunSeconds        float64   `json:"job_run_seconds"`
}

type githubTimingPull struct {
	Number    uint64    `json:"number"`
	CreatedAt time.Time `json:"created_at"`
	Base      struct {
		Repository struct {
			FullName string `json:"full_name"`
		} `json:"repo"`
	} `json:"base"`
}

type githubTimingJob struct {
	ID          uint64    `json:"id"`
	RunID       uint64    `json:"run_id"`
	RunAttempt  uint64    `json:"run_attempt"`
	RunURL      string    `json:"run_url"`
	CheckURL    string    `json:"check_run_url"`
	HeadSHA     string    `json:"head_sha"`
	Status      string    `json:"status"`
	Conclusion  string    `json:"conclusion"`
	CreatedAt   time.Time `json:"created_at"`
	StartedAt   time.Time `json:"started_at"`
	CompletedAt time.Time `json:"completed_at"`
}

func (item *ObservedCase) recordGitHubTiming(root *os.Root, files githubTimingFiles, run *GitHubRun, at time.Time) error {
	if run == nil || item.CheckRunID == 0 {
		return fmt.Errorf("github_timing requires a recorded GitHub run, attempt and check_run_id")
	}
	var pr githubTimingPull
	prSHA, err := readGitHubTimingJSON(root, files.PullRequest, &pr)
	if err != nil {
		return fmt.Errorf("github_timing pull_request: %w", err)
	}
	if pr.Number != run.PullRequest || !strings.EqualFold(pr.Base.Repository.FullName, run.Repository) {
		return fmt.Errorf("GitHub timing pull request differs from the recorded repository or PR")
	}
	var job githubTimingJob
	jobSHA, err := readGitHubTimingJSON(root, files.Job, &job)
	if err != nil {
		return fmt.Errorf("github_timing job: %w", err)
	}
	apiRepo := "https://api.github.com/repos/" + run.Repository
	if job.ID != item.CheckRunID || job.RunID != run.RunID || job.RunAttempt != run.RunAttempt ||
		!strings.EqualFold(job.RunURL, fmt.Sprintf("%s/actions/runs/%d", apiRepo, run.RunID)) ||
		!strings.EqualFold(job.CheckURL, fmt.Sprintf("%s/check-runs/%d", apiRepo, item.CheckRunID)) {
		return fmt.Errorf("GitHub timing job differs from the recorded repository, check run or attempt")
	}
	if !refPattern.MatchString(job.HeadSHA) || item.Review != nil && job.HeadSHA != item.Review.AfterRef {
		return fmt.Errorf("GitHub timing job differs from the recorded candidate commit")
	}
	if job.Status != "completed" || !validCheckConclusion(job.Conclusion) {
		return fmt.Errorf("GitHub timing requires a completed job with a terminal conclusion")
	}
	if item.ObservedCheck != nil && job.Conclusion != item.ObservedCheck.Conclusion {
		return fmt.Errorf("GitHub timing job conclusion differs from the observed check")
	}
	// GitHub job timestamps are recorded to whole seconds. The local review can
	// have nanosecond precision in the same second as an API event.
	if pr.CreatedAt.IsZero() || job.CreatedAt.IsZero() || job.StartedAt.IsZero() || job.CompletedAt.IsZero() ||
		job.CreatedAt.Before(pr.CreatedAt) || job.StartedAt.Before(job.CreatedAt) || job.CompletedAt.Before(job.StartedAt) ||
		at.Truncate(time.Second).Before(job.StartedAt) || at.Truncate(time.Second).After(job.CompletedAt) ||
		item.Review != nil && item.Review.EvaluatedAt.Truncate(time.Second).Before(job.StartedAt) {
		return fmt.Errorf("GitHub timing dates are out of order or exclude the recorded evaluation")
	}
	item.GitHubTiming = &ObservationGitHubTiming{
		PullRequestSHA256: prSHA, JobSHA256: jobSHA,
		OpenedAt: pr.CreatedAt.UTC(), JobCreatedAt: job.CreatedAt.UTC(), JobStartedAt: job.StartedAt.UTC(),
		JobCompletedAt: job.CompletedAt.UTC(), HeadSHA: job.HeadSHA, Conclusion: job.Conclusion,
		ResultSeconds: job.CompletedAt.Sub(pr.CreatedAt).Seconds(),
		QueueSeconds:  job.StartedAt.Sub(job.CreatedAt).Seconds(), RunSeconds: job.CompletedAt.Sub(job.StartedAt).Seconds(),
	}
	return nil
}

func readGitHubTimingJSON(root *os.Root, name string, target any) (string, error) {
	if !relativePath(name) {
		return "", fmt.Errorf("use a relative JSON path inside the results directory")
	}
	raw, err := readRegular(root, filepath.FromSlash(name), maxSettings)
	if err != nil {
		return "", fmt.Errorf("read GitHub timing JSON: %w", err)
	}
	if json.Unmarshal(raw, target) != nil || uniqueJSONFields(raw) != nil {
		return "", fmt.Errorf("invalid GitHub timing JSON")
	}
	return digest(raw), nil
}
