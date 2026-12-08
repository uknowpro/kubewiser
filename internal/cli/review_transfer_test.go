package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uknowpro/kubewiser/internal/reviewbundle"
)

func TestReviewPilotPackAndMove(t *testing.T) {
	_, _, input := pilotInputs(t)
	scratch := t.TempDir()
	saved := filepath.Join(scratch, "검토 원본")
	want := pilotCommand(t, 1, append(append([]string{"run"}, input...),
		"--before-ref", strings.Repeat("a", 40), "--after-ref", strings.Repeat("b", 40),
		"--github-repository", "example/kubewiser", "--github-pr", "17", "--github-run-id", "103", "--github-run-attempt", "1",
		"--output", saved)...)

	archive := filepath.Join(scratch, "검토 전달.zip")
	raw := pilotCommand(t, 0, "pack", "--bundle", saved, "--output", archive)
	var packed reviewbundle.PackedBundle
	originalZIP := pilotRead(t, archive)
	if err := json.Unmarshal(raw, &packed); err != nil || packed.Review.ExitCode != 1 || packed.Review.SchemaVersion != "v2" ||
		packed.ArchiveSHA256 != fmt.Sprintf("%x", sha256.Sum256(originalZIP)) {
		t.Fatalf("incorrect ZIP digest or review metadata: %s", raw)
	}
	if result := pilotCommand(t, 0, "verify", "--archive", archive); !bytes.Equal(result, want) {
		t.Fatalf("archive review metadata changed: %s", result)
	}
	pilotFailure(t, "publish a new review ZIP", "pack", "--bundle", saved, "--output", archive)
	if !bytes.Equal(pilotRead(t, archive), originalZIP) {
		t.Fatal("pack modified an existing output")
	}

	history := filepath.Join(scratch, "이력")
	if err := os.Mkdir(history, 0700); err != nil {
		t.Fatal(err)
	}
	const bundleName = "이관 검토"
	extracted := filepath.Join(history, bundleName)
	if unpacked := pilotCommand(t, 0, "unpack", "--archive", archive, "--output", extracted); !bytes.Equal(unpacked, want) {
		t.Fatalf("unpacked review metadata changed: %s", unpacked)
	}
	pilotFailure(t, "create a new output directory", "unpack", "--archive", archive, "--output", extracted)
	for _, file := range append(packed.Review.Artifacts, reviewbundle.Artifact{Name: "review.json"}) {
		if !bytes.Equal(pilotRead(t, filepath.Join(saved, file.Name)), pilotRead(t, filepath.Join(extracted, file.Name))) {
			t.Fatalf("unpack changed the bytes in %s", file.Name)
		}
	}
	second := filepath.Join(scratch, "repacked.zip")
	pilotCommand(t, 0, "pack", "--bundle", extracted, "--output", second)
	if !bytes.Equal(pilotRead(t, second), originalZIP) {
		t.Fatal("repacking the same contents changed the ZIP")
	}
	index := pilotCommand(t, 0, "list", "--root", history, "--format", "html")
	entry := url.URL{Path: "./" + bundleName + "/review.ko.html"}
	finding := url.URL{Path: entry.Path, Fragment: "review-row-2"}
	var reviews reviewbundle.History
	listed := pilotCommand(t, 0, "list", "--root", history)
	if err := json.Unmarshal(listed, &reviews); err != nil || len(reviews.Entries) != 1 ||
		reviews.Entries[0].CandidateFinding == nil {
		t.Fatalf("missing history finding: %s (%v)", listed, err)
	}
	block := reviews.Entries[0].CandidateFinding
	if block.Row != 2 || block.Condition != "target_policy_block" || block.NextCheck != "review_target_network_policy" ||
		block.Report != finding.String() || reviews.Entries[0].BaselineReport != "" {
		t.Fatalf("unexpected candidate finding: %+v", block)
	}
	if !bytes.Contains(index, []byte("href=\""+finding.String()+"\"")) ||
		!bytes.Contains(index, []byte(block.NextCheck)) {
		t.Fatalf("history index did not link to the reason and next check: %s", index)
	}
	if !bytes.Contains(index, []byte("href=\""+entry.String()+"\"")) {
		t.Fatalf("history link missing from HTML index: %s", index)
	}
	pilotWrite(t, filepath.Join(history, "index.html"), index)
	moved := filepath.Join(scratch, "옮긴 이력")
	if err := os.Rename(history, moved); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(index, pilotRead(t, filepath.Join(moved, "index.html"))) ||
		!bytes.Equal(pilotRead(t, filepath.Join(saved, "review.ko.html")), pilotRead(t, filepath.Join(moved, filepath.FromSlash(entry.Path)))) {
		t.Fatal("the relative history link did not survive moving the directory")
	}
	movedReport := pilotRead(t, filepath.Join(moved, filepath.FromSlash(finding.Path)))
	if !bytes.Contains(movedReport, []byte(`id="`+finding.Fragment+`"`)) {
		t.Fatal("the candidate finding link lost its HTML target when the history moved")
	}
	pilotCommand(t, 0, "verify", "--bundle", filepath.Join(moved, bundleName))

	summary := filepath.Join(saved, "summary.md")
	data := pilotRead(t, summary)
	data[0] ^= 1
	pilotWrite(t, summary, data)
	rejected := filepath.Join(scratch, "corrupt.zip")
	pilotFailure(t, "checksum mismatch in review file summary.md", "pack", "--bundle", saved, "--output", rejected)
	if _, err := os.Stat(rejected); !os.IsNotExist(err) {
		t.Fatalf("an invalid bundle exposed ZIP output: %v", err)
	}
	if files, err := filepath.Glob(filepath.Join(scratch, ".kubewiser-pack-*")); err != nil || len(files) != 0 {
		t.Fatalf("staged archive was not cleaned up: %v %v", files, err)
	}
}

func TestReviewPilotVerifyArchiveExpectation(t *testing.T) {
	_, _, inputs := pilotInputs(t)
	root := t.TempDir()
	temp := filepath.Join(root, "검증 작업 사본")
	if err := os.Mkdir(temp, 0700); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, temp)
	}

	base, head := strings.Repeat("a", 40), strings.Repeat("b", 40)
	fixtureRun := reviewbundle.GitHubRun{Repository: "example/kubewiser", PullRequest: 17, RunID: 103, RunAttempt: 2}
	run := append(append([]string{"run"}, inputs...), "--before-ref", base, "--after-ref", head)
	bundle := filepath.Join(root, "hosted")
	content := pilotCommand(t, 1, append(run, "--output", bundle,
		"--github-repository", fixtureRun.Repository, "--github-pr", "17", "--github-run-id", "103", "--github-run-attempt", "2")...)
	archive := filepath.Join(root, "다운로드.zip")
	pilotCommand(t, 0, "pack", "--bundle", bundle, "--output", archive)

	type expectation struct {
		SchemaVersion string                 `json:"schema_version"`
		ArchiveSHA256 string                 `json:"archive_sha256"`
		BeforeRef     string                 `json:"before_ref"`
		AfterRef      string                 `json:"after_ref"`
		ToolCommit    string                 `json:"tool_commit,omitempty"`
		GitHub        reviewbundle.GitHubRun `json:"github"`
	}
	expected := expectation{
		SchemaVersion: "v1",
		ArchiveSHA256: fmt.Sprintf("sha256:%X", sha256.Sum256(pilotRead(t, archive))),
		BeforeRef:     base, AfterRef: head, GitHub: fixtureRun,
	}
	expected.GitHub.Repository = "Example/Kubewiser"
	path := filepath.Join(root, "기대 실행.json")
	writeExpectation := func(t *testing.T, expected expectation) {
		t.Helper()
		raw, err := json.Marshal(expected)
		if err != nil {
			t.Fatal(err)
		}
		pilotWrite(t, path, raw)
	}
	writeExpectation(t, expected)
	if verified := pilotCommand(t, 0, "verify", "--archive", archive, "--expect", path); !bytes.Equal(content, verified) {
		t.Fatalf("expectation verification changed the established metadata output: %s", verified)
	}
	pilotFailure(t, "--expect requires --archive", "verify", "--bundle", bundle, "--expect", path)
	pilotFailure(t, "a review expectation file is required", "verify", "--archive", archive, "--expect=")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var canceledOut, canceledErr bytes.Buffer
	if code := RunContext(ctx, []string{"review", "verify", "--archive", archive, "--expect", path}, &canceledOut, &canceledErr); code != 2 ||
		canceledOut.Len() != 0 || !strings.Contains(canceledErr.String(), "review canceled") {
		t.Fatalf("expected cancellation before verification, got %d: %s", code, canceledErr.String())
	}

	for _, test := range []struct {
		name, want string
		change     func(*expectation)
	}{
		{"different download", "SHA-256 differs", func(e *expectation) { e.ArchiveSHA256 = strings.Repeat("0", 64) }},
		{"invalid digest", "requires an archive_sha256 digest", func(e *expectation) { e.ArchiveSHA256 = "invalid" }},
		{"different repository", "repository differs", func(e *expectation) { e.GitHub.Repository = "example/other" }},
		{"different pull request", "pull request differs", func(e *expectation) { e.GitHub.PullRequest++ }},
		{"different run", "run or attempt differs", func(e *expectation) { e.GitHub.RunID++ }},
		{"different attempt", "run or attempt differs", func(e *expectation) { e.GitHub.RunAttempt++ }},
		{"different base", "before_ref differs", func(e *expectation) { e.BeforeRef = strings.Repeat("c", 40) }},
		{"different head", "after_ref differs", func(e *expectation) { e.AfterRef = strings.Repeat("d", 40) }},
		{"different engine", "tool_commit differs", func(e *expectation) { e.ToolCommit = strings.Repeat("e", 40) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			changed := expected
			test.change(&changed)
			writeExpectation(t, changed)
			var out, stderr bytes.Buffer
			code := Run([]string{"review", "verify", "--archive", archive, "--expect", path}, &out, &stderr)
			if code != 2 || out.Len() != 0 || !strings.Contains(stderr.String(), test.want) {
				t.Fatalf("mismatch returned %d, stdout %q and stderr %q", code, out.String(), stderr.String())
			}
		})
	}

	invalid := filepath.Join(root, "invalid.zip")
	pilotWrite(t, invalid, []byte("this is not a ZIP"))
	changed := expected
	changed.ArchiveSHA256 = fmt.Sprintf("%x", sha256.Sum256(pilotRead(t, invalid)))
	writeExpectation(t, changed)
	pilotFailure(t, "invalid review ZIP", "verify", "--archive", invalid, "--expect", path)

	local := filepath.Join(root, "local")
	pilotCommand(t, 1, append(run, "--output", local)...)
	localArchive := filepath.Join(root, "local.zip")
	pilotCommand(t, 0, "pack", "--bundle", local, "--output", localArchive)
	changed.ArchiveSHA256 = fmt.Sprintf("%x", sha256.Sum256(pilotRead(t, localArchive)))
	writeExpectation(t, changed)
	pilotFailure(t, "does not record a GitHub run", "verify", "--archive", localArchive, "--expect", path)

	files, err := os.ReadDir(temp)
	if err != nil || len(files) != 0 {
		t.Fatalf("archive verification left temporary snapshots: %v (%v)", files, err)
	}
}
