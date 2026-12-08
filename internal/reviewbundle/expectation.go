package reviewbundle

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type archiveExpectation struct {
	SchemaVersion string    `json:"schema_version"`
	ArchiveSHA256 string    `json:"archive_sha256"`
	BeforeRef     string    `json:"before_ref"`
	AfterRef      string    `json:"after_ref"`
	ToolCommit    string    `json:"tool_commit,omitempty"`
	GitHub        GitHubRun `json:"github"`
}

// VerifyExpectedArchive checks the downloaded bytes and the recorded run
// against independently supplied values before returning the review metadata.
func VerifyExpectedArchive(ctx context.Context, filename, expectationFile string) (Metadata, error) {
	if err := CheckContext(ctx); err != nil {
		return Metadata{}, err
	}
	root, err := os.OpenRoot(filepath.Dir(expectationFile))
	if err != nil {
		return Metadata{}, fmt.Errorf("open review expectation directory: %w", err)
	}
	defer root.Close()
	expected, err := readArchiveExpectation(root, filepath.Base(expectationFile))
	if err != nil {
		return Metadata{}, err
	}
	archive, err := openArchive(filename)
	if err != nil {
		return Metadata{}, err
	}
	defer archive.Close()
	review, err := verifyExpectedArchive(ctx, archive, expected)
	return review.Metadata, err
}

func verifyExpectedArchive(ctx context.Context, archive *os.File, expected archiveExpectation) (verifiedReview, error) {
	if _, err := reviewArchiveSize(archive); err != nil {
		return verifiedReview{}, err
	}

	// Verify the same private snapshot that was hashed, including if the
	// original download is replaced or modified during verification.
	snapshot, err := os.CreateTemp("", "kubewiser-verify-*.zip")
	if err != nil {
		return verifiedReview{}, fmt.Errorf("create review ZIP snapshot: %w", err)
	}
	defer os.Remove(snapshot.Name())
	defer snapshot.Close()
	hash := sha256.New()
	limit := reviewArchiveLimit()
	reader := archiveContextReader{ctx: ctx, Reader: io.LimitReader(archive, limit+1)}
	size, err := io.Copy(io.MultiWriter(snapshot, hash), reader)
	if err != nil {
		return verifiedReview{}, fmt.Errorf("read review ZIP snapshot: %w", err)
	}
	if size > limit {
		return verifiedReview{}, fmt.Errorf("invalid review ZIP archive size")
	}
	if fmt.Sprintf("%x", hash.Sum(nil)) != expected.ArchiveSHA256 {
		return verifiedReview{}, fmt.Errorf("review ZIP SHA-256 differs from the expected archive digest")
	}
	review, err := verifyArchiveFile(snapshot, func(string, []byte) error { return CheckContext(ctx) })
	if err != nil {
		return verifiedReview{}, err
	}
	if err := expected.match(review.Metadata); err != nil {
		return verifiedReview{}, err
	}
	return review, nil
}

func readArchiveExpectation(root *os.Root, name string) (archiveExpectation, error) {
	var expected archiveExpectation
	raw, err := readRegular(root, name, maxSettings)
	if err != nil {
		return expected, fmt.Errorf("read review expectation file: %w", err)
	}
	if err := strictJSON(raw, &expected); err != nil {
		return expected, fmt.Errorf("invalid review expectation JSON: %w", err)
	}
	if expected.SchemaVersion != SchemaVersion {
		return expected, fmt.Errorf("review expectation schema_version must be v1")
	}
	expected.ArchiveSHA256 = strings.TrimPrefix(strings.ToLower(expected.ArchiveSHA256), "sha256:")
	if !validDigest(expected.ArchiveSHA256) {
		return expected, fmt.Errorf("review expectation requires an archive_sha256 digest")
	}
	if !expected.GitHub.valid() || !refPattern.MatchString(expected.BeforeRef) || !refPattern.MatchString(expected.AfterRef) {
		return expected, fmt.Errorf("review expectation requires GitHub repository, PR, run and attempt and full before_ref and after_ref")
	}
	if expected.ToolCommit != "" && !refPattern.MatchString(expected.ToolCommit) {
		return expected, fmt.Errorf("review expectation tool_commit must be a full Git commit ID")
	}
	return expected, nil
}

func (a archiveExpectation) match(review Metadata) error {
	switch {
	case review.GitHub == nil:
		return fmt.Errorf("review ZIP does not record a GitHub run")
	case !strings.EqualFold(a.GitHub.Repository, review.GitHub.Repository):
		return fmt.Errorf("review ZIP repository differs from the expected repository")
	case a.GitHub.PullRequest != review.GitHub.PullRequest:
		return fmt.Errorf("review ZIP pull request differs from the expected pull request")
	case a.GitHub.RunID != review.GitHub.RunID || a.GitHub.RunAttempt != review.GitHub.RunAttempt:
		return fmt.Errorf("review ZIP run or attempt differs from the expected run or attempt")
	case a.BeforeRef != review.BeforeRef:
		return fmt.Errorf("review ZIP before_ref differs from the expected base commit")
	case a.AfterRef != review.AfterRef:
		return fmt.Errorf("review ZIP after_ref differs from the expected candidate commit")
	case a.ToolCommit != "" && a.ToolCommit != review.ToolCommit:
		return fmt.Errorf("review ZIP tool_commit differs from the expected build commit")
	default:
		return nil
	}
}

type archiveContextReader struct {
	ctx context.Context
	io.Reader
}

func (r archiveContextReader) Read(p []byte) (int, error) {
	if err := CheckContext(r.ctx); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}
