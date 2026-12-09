package reviewbundle

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/uknowpro/kubewiser/internal/buildinfo"
	"github.com/uknowpro/kubewiser/internal/manifest"
	"github.com/uknowpro/kubewiser/internal/network"
)

const (
	metadataFile        = "review.json"
	pendingMetadataFile = ".review.pending"
)

var reportNames = []string{"baseline.json", "candidate.json", "review.ko.html", "review.en.html", "summary.md"}
var errArtifactSize = errors.New("review file exceeds its size limit")
var errUnsupportedBundle = errors.New("unsupported review bundle schema")
var errMissingReviewMetadata = errors.New("missing review file " + metadataFile)

type Outcome struct {
	Status   string `json:"status"`
	Blocking int    `json:"blocking"`
	Required int    `json:"required"`
}

type Artifact struct {
	Name   string `json:"name"`
	Bytes  int    `json:"bytes"`
	SHA256 string `json:"sha256"`
}

type Metadata struct {
	SchemaVersion   string                   `json:"schema_version"`
	ID              string                   `json:"id"`
	EvaluatedAt     time.Time                `json:"evaluated_at"`
	Project         string                   `json:"project"`
	Namespace       string                   `json:"namespace"`
	BeforeRef       string                   `json:"before_ref"`
	AfterRef        string                   `json:"after_ref"`
	ToolVersion     string                   `json:"tool_version"`
	ToolCommit      string                   `json:"tool_commit"`
	Baseline        Outcome                  `json:"baseline"`
	Candidate       Outcome                  `json:"candidate"`
	ExitCode        int                      `json:"exit_code"`
	Inputs          []InputDigest            `json:"inputs"`
	Artifacts       []Artifact               `json:"artifacts"`
	GitHub          *GitHubRun               `json:"github,omitempty"`
	InputSetSHA256  string                   `json:"input_set_sha256,omitempty"`
	Helm            []HelmEvidence           `json:"helm,omitempty"`
	ExternalRenders []ExternalRenderEvidence `json:"external_renders,omitempty"`
}

type Result struct {
	Metadata
	BaselineReport    network.Comparison
	CandidateReport   network.Comparison
	pathChanges       blockingPathChanges
	blockingRows      []PathChange
	candidatePathRows []int
}

func newResult(run Prepared, beforeRef, afterRef string, now time.Time, baseline, candidate network.Comparison) Result {
	beforeBlocked, afterBlocked := blockingPaths(baseline), blockingPaths(candidate)
	changes := countBlockingPathChanges(beforeBlocked, afterBlocked)
	rows := policyPathRows(run.gate.Required, candidate.Rows)
	var blockingRows []PathChange
	if changes.new+changes.remaining+changes.resolved > 0 {
		beforeRows := policyPathRows(run.gate.Required, baseline.Rows)
		blockingRows = reviewPathChanges(run.gate.Required, beforeRows, rows, beforeBlocked, afterBlocked, 8)
	}
	network.RedactComparisonAddresses(&baseline)
	network.RedactComparisonAddresses(&candidate)
	return Result{
		Metadata: Metadata{
			SchemaVersion: SchemaVersion, ID: strings.ToLower(rand.Text()), EvaluatedAt: now,
			Project: run.profile.Project, Namespace: run.profile.Namespace,
			BeforeRef: beforeRef, AfterRef: afterRef, ToolVersion: buildinfo.Version, ToolCommit: buildinfo.Commit,
			Baseline: outcome(baseline.Gate), Candidate: outcome(candidate.Gate),
			ExitCode: exitCode(baseline.Gate.Blocking, candidate.Gate.Blocking),
			Inputs:   slices.Clone(run.inputs), Helm: slices.Clone(run.helm), ExternalRenders: slices.Clone(run.external),
		},
		BaselineReport: baseline, CandidateReport: candidate, pathChanges: changes,
		blockingRows: blockingRows, candidatePathRows: rows,
	}
}

func outcome(gate *network.GateReport) Outcome {
	return Outcome{Status: gate.Status, Blocking: gate.Blocking, Required: gate.RequiredRows}
}

func exitCode(baseline, candidate int) int {
	if baseline > 0 || candidate > 0 {
		return 1
	}
	return 0
}

type comparisonArtifact struct {
	network.Comparison
	AnalysisRuleset string `json:"analysis_ruleset"`
	PathRows        []int  `json:"review_required_path_rows,omitempty"`
}

func (r Result) Save(dirname string, koreanHTML, englishHTML []byte) (Metadata, error) {
	return r.SaveContext(context.Background(), dirname, koreanHTML, englishHTML)
}

func (r Result) SaveContext(ctx context.Context, dirname string, koreanHTML, englishHTML []byte) (Metadata, error) {
	m := r.Metadata
	if err := CheckContext(ctx); err != nil {
		return m, err
	}
	baseline, err := encodeJSON(comparisonArtifact{
		Comparison: r.BaselineReport, AnalysisRuleset: network.ReviewRuleset,
	})
	if err != nil {
		return m, err
	}
	candidate, err := encodeJSON(comparisonArtifact{
		Comparison: r.CandidateReport, AnalysisRuleset: network.ReviewRuleset, PathRows: r.candidatePathRows,
	})
	if err != nil {
		return m, err
	}
	payloads := [][]byte{baseline, candidate, koreanHTML, englishHTML, r.summary()}
	for i, payload := range payloads {
		m.Artifacts = append(m.Artifacts, Artifact{Name: reportNames[i], Bytes: len(payload), SHA256: digest(payload)})
	}
	if err := m.validate(); err != nil {
		return m, err
	}
	data, err := encodeJSON(m)
	if err != nil {
		return m, err
	}
	return m, persistBundle(ctx, dirname, payloads, data, writeBundleBytes)
}

func writeBundleBytes(ctx context.Context, file io.Writer, contents []byte) error {
	for len(contents) > 0 {
		if err := CheckContext(ctx); err != nil {
			return err
		}
		chunk := min(len(contents), bundleIOChunk)
		n, err := file.Write(contents[:chunk])
		if err != nil {
			return err
		}
		if n != chunk {
			return io.ErrShortWrite
		}
		contents = contents[n:]
	}
	return CheckContext(ctx)
}

func persistBundle(ctx context.Context, dirname string, payloads [][]byte, metadata []byte, writePayload func(context.Context, io.Writer, []byte) error) error {
	return publishBundleDirectory(ctx, dirname, writePayload, func(write func(string, []byte) error) ([]byte, error) {
		for i, payload := range payloads {
			if err := write(reportNames[i], payload); err != nil {
				return nil, err
			}
		}
		return metadata, nil
	})
}

func publishBundleDirectory(ctx context.Context, dirname string, writePayload func(context.Context, io.Writer, []byte) error,
	populate func(write func(string, []byte) error) ([]byte, error)) error {
	if err := CheckContext(ctx); err != nil {
		return err
	}
	if err := os.Mkdir(dirname, 0700); err != nil {
		return fmt.Errorf("create a new output directory: %w", err)
	}
	root, err := os.OpenRoot(dirname)
	if err != nil {
		_ = os.Remove(dirname)
		return err
	}
	created := make([]string, 0, len(reportNames)+1)
	complete := false
	defer func() {
		if !complete {
			for _, name := range created {
				_ = root.Remove(name)
			}
		}
		_ = root.Close()
		if !complete {
			_ = os.Remove(dirname)
		}
	}()
	write := func(name string, data []byte) error {
		if err := CheckContext(ctx); err != nil {
			return err
		}
		f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		created = append(created, name)
		err = writePayload(ctx, f, data)
		closeErr := f.Close()
		if err != nil {
			return err
		}
		return closeErr
	}
	metadata, err := populate(write)
	if err != nil {
		return err
	}
	if err := write(pendingMetadataFile, metadata); err != nil {
		return err
	}
	if err := CheckContext(ctx); err != nil {
		return err
	}
	if err := root.Rename(pendingMetadataFile, metadataFile); err != nil {
		return err
	}
	complete = true
	return nil
}

func encodeJSON(value any) ([]byte, error) {
	data, err := json.MarshalIndent(value, "", "  ")
	return append(data, '\n'), err
}

func (r Result) summary() []byte {
	var summary bytes.Buffer
	overall := "passed"
	if r.ExitCode != 0 {
		overall = "blocked"
	}
	fmt.Fprintf(&summary, "## Kubewiser network review\n\nProject: `%s` · Review: `%s` · Overall gate: **%s**\n\nBase: `%s` · Head: `%s`\n\n| Comparison | Gate | Blocking | Required |\n| --- | --- | ---: | ---: |\n| Baseline | %s | %d | %d |\n| Candidate | %s | %d | %d |\n",
		r.Project, r.ID, overall, r.BeforeRef, r.AfterRef,
		r.Baseline.Status, r.Baseline.Blocking, r.Baseline.Required,
		r.Candidate.Status, r.Candidate.Blocking, r.Candidate.Required)
	if g := r.GitHub; g != nil {
		fmt.Fprintf(&summary, "\n[Pull request #%d](https://github.com/%s/pull/%d) · [Actions run %d, attempt %d](https://github.com/%s/actions/runs/%d/attempts/%d)\n",
			g.PullRequest, g.Repository, g.PullRequest, g.RunID, g.RunAttempt, g.Repository, g.RunID, g.RunAttempt)
	}
	fmt.Fprintf(&summary, "\n**Blocking required paths:** %d new, %d still blocking, %d resolved.\n",
		r.pathChanges.new, r.pathChanges.remaining, r.pathChanges.resolved)
	writeBlockingDecisionSummary(&summary, "Candidate", "candidate.json", r.CandidateReport)
	writeBlockingDecisionSummary(&summary, "Baseline", "baseline.json", r.BaselineReport)
	writeAcceptedExceptionSummary(&summary, "Candidate", "candidate.json", r.CandidateReport)
	writeAcceptedExceptionSummary(&summary, "Baseline", "baseline.json", r.BaselineReport)
	r.writeBlockingPathSummary(&summary)
	writeEvidenceSummary(&summary, r.CandidateReport)
	fmt.Fprint(&summary, "\nOpen `review.en.html` or `review.ko.html` for the candidate's evidence. Candidate and baseline row numbers are one-based in `candidate.json` and `baseline.json`, respectively.\n")
	r.writeProvenanceSummary(&summary)
	return summary.Bytes()
}

func (r Result) writeBlockingPathSummary(out io.Writer) {
	if len(r.blockingRows) == 0 {
		return
	}
	fmt.Fprint(out, "\n### Required path changes\n\n",
		"| Required path | Change | Baseline row | Candidate row |\n| ---: | --- | ---: | ---: |\n")
	for _, entry := range r.blockingRows {
		fmt.Fprintf(out, "| %d | `%s` | %d | %d |\n", entry.PolicyPath, entry.State, entry.BeforeRow, entry.AfterRow)
	}
	fmt.Fprint(out, "\nPath numbers follow the gate's `required` list. Baseline rows refer to `baseline.json` and candidate rows to `candidate.json`.\n")
	if hidden := r.pathChanges.new + r.pathChanges.remaining + r.pathChanges.resolved - len(r.blockingRows); hidden > 0 {
		fmt.Fprintf(out, "\n%d more required paths changed status. See the full gate decisions in the reports.\n", hidden)
	}
}

func Verify(dirname string) (Metadata, error) {
	return VerifyContext(context.Background(), dirname)
}

func VerifyContext(ctx context.Context, dirname string) (Metadata, error) {
	review, err := verifyDirectory(ctx, dirname)
	return review.Metadata, err
}

func verifyDirectory(ctx context.Context, dirname string) (verifiedReview, error) {
	if err := CheckContext(ctx); err != nil {
		return verifiedReview{}, err
	}
	root, err := os.OpenRoot(dirname)
	if err != nil {
		return verifiedReview{}, err
	}
	defer root.Close()
	return verifyDirectoryFiles(ctx, root, nil)
}

func verifyDirectoryFiles(ctx context.Context, root *os.Root, visit func(string, []byte) error) (verifiedReview, error) {
	var buffer []byte
	return verifyFiles(ctx, func(name string, limit int) ([]byte, error) {
		return readBundleFile(ctx, root, name, limit)
	}, func(Metadata) error {
		return checkBundleDirectory(root)
	}, visit, func(artifact Artifact) error {
		if buffer == nil {
			buffer = make([]byte, 16<<10)
		}
		return verifyDirectoryArtifact(ctx, root, artifact, buffer)
	})
}

func checkBundleDirectory(root *os.Root) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	entries, err := dir.ReadDir(len(reportNames) + 2)
	_ = dir.Close()
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("cannot read review bundle directory")
	}
	for _, entry := range entries {
		if entry.Name() != metadataFile && !slices.Contains(reportNames, entry.Name()) {
			return fmt.Errorf("unexpected entry in review bundle directory")
		}
	}
	return nil
}

type verifiedReview struct {
	Metadata
	analysisRuleset          string
	candidatePolicyInventory [2]bool
	paths                    []verifiedPath
	gates                    [2]*network.GateReport
	candidateBlock           *HistoryFinding
}

func verifyFiles(ctx context.Context, read func(name string, limit int) ([]byte, error), checkBundle func(Metadata) error,
	visit func(string, []byte) error, verifyArtifact func(Artifact) error) (verifiedReview, error) {
	var review verifiedReview
	if err := CheckContext(ctx); err != nil {
		return review, err
	}
	raw, err := read(metadataFile, maxSettings)
	if errors.Is(err, fs.ErrNotExist) {
		return review, errMissingReviewMetadata
	}
	if err != nil {
		return review, describeReadError(metadataFile, err)
	}
	review.Metadata, err = decodeReviewMetadata(raw)
	if err != nil {
		return review, err
	}
	if err := review.validate(); err != nil {
		return review, err
	}
	if checkBundle != nil {
		if err := checkBundle(review.Metadata); err != nil {
			return review, err
		}
	}
	if visit != nil {
		if err := visit(metadataFile, raw); err != nil {
			return review, err
		}
	}
	for _, artifact := range review.Artifacts {
		if err := CheckContext(ctx); err != nil {
			return review, err
		}
		if visit == nil && verifyArtifact != nil && artifact.Name != "baseline.json" && artifact.Name != "candidate.json" {
			if err := verifyArtifact(artifact); err != nil {
				return review, err
			}
			continue
		}
		raw, err := read(artifact.Name, artifact.Bytes)
		if err != nil {
			return review, describeReadError(artifact.Name, err)
		}
		if err := CheckContext(ctx); err != nil {
			return review, err
		}
		if len(raw) != artifact.Bytes {
			return review, describeReadError(artifact.Name, errArtifactSize)
		}
		if digest(raw) != artifact.SHA256 {
			return review, fmt.Errorf("checksum mismatch in review file %s", artifact.Name)
		}
		if artifact.Name == "baseline.json" || artifact.Name == "candidate.json" {
			side, target, want := 0, "before", review.Baseline
			if artifact.Name == "candidate.json" {
				side, target, want = 1, "after", review.Candidate
			}
			report, err := review.checkReport(raw, want, target)
			if err != nil {
				return review, fmt.Errorf("report metadata mismatch in %s: %w", artifact.Name, err)
			}
			paths, err := report.verifiedPaths()
			if err != nil {
				return review, fmt.Errorf("report metadata mismatch in %s: %w", artifact.Name, err)
			}
			review.gates[side] = report.Gate
			if side == 0 {
				review.analysisRuleset = report.AnalysisRuleset
			} else {
				if report.AnalysisRuleset != review.analysisRuleset {
					return review, fmt.Errorf("analysis ruleset differs between baseline and candidate reports")
				}
				review.candidatePolicyInventory = [2]bool{report.Before.PoliciesKnown, report.After.PoliciesKnown}
				review.paths, review.candidateBlock = paths, firstHistoryBlock(report)
			}
		}
		if visit != nil {
			if err := visit(artifact.Name, raw); err != nil {
				return review, err
			}
		}
	}
	return review, CheckContext(ctx)
}

func decodeReviewMetadata(raw []byte) (Metadata, error) {
	var metadata Metadata
	if err := strictJSON(raw, &metadata); err != nil {
		// Future bundles may add fields or change their representation.
		var header struct {
			SchemaVersion string `json:"schema_version"`
		}
		if json.Unmarshal(raw, &header) == nil && header.SchemaVersion != "" &&
			header.SchemaVersion != SchemaVersion && header.SchemaVersion != extendedBundleVersion {
			if duplicate := uniqueJSONFields(raw); duplicate != nil {
				return Metadata{}, fmt.Errorf("invalid review metadata JSON: %w", duplicate)
			}
			return Metadata{}, errUnsupportedBundle
		}
		return Metadata{}, fmt.Errorf("invalid review metadata JSON: %w", err)
	}
	switch metadata.SchemaVersion {
	case "":
		return Metadata{}, fmt.Errorf("invalid review metadata JSON: schema_version is required")
	case SchemaVersion, extendedBundleVersion:
		return metadata, nil
	default:
		return Metadata{}, errUnsupportedBundle
	}
}

func describeReadError(name string, err error) error {
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("missing review file %s", name)
	case errors.Is(err, errArtifactSize):
		return fmt.Errorf("size mismatch or limit exceeded in review file %s", name)
	default:
		return fmt.Errorf("cannot read review file %s", name)
	}
}

func readBundleFile(ctx context.Context, root *os.Root, name string, limit int) ([]byte, error) {
	file, size, err := openBundleFile(root, name, limit)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data := make([]byte, size+1)
	n, err := io.ReadFull(bundleContextReader{ctx, file}, data)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, err
	}
	if int64(n) != size {
		return nil, errArtifactSize
	}
	return data[:n], nil
}

func openBundleFile(root *os.Root, name string, limit int) (*os.File, int64, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, 0, err
	}
	if !info.Mode().IsRegular() {
		return nil, 0, fmt.Errorf("invalid bundle file")
	}
	if info.Size() > int64(limit) {
		return nil, 0, errArtifactSize
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, 0, err
	}
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, 0, fmt.Errorf("invalid open bundle file")
	}
	if info.Size() > int64(limit) {
		_ = file.Close()
		return nil, 0, errArtifactSize
	}
	return file, info.Size(), nil
}

func verifyDirectoryArtifact(ctx context.Context, root *os.Root, artifact Artifact, buffer []byte) error {
	file, size, err := openBundleFile(root, artifact.Name, artifact.Bytes)
	if err != nil {
		return describeReadError(artifact.Name, err)
	}
	defer file.Close()
	if size != int64(artifact.Bytes) {
		return describeReadError(artifact.Name, errArtifactSize)
	}
	return verifyArtifactDigest(ctx, file, artifact, buffer)
}

func verifyArtifactDigest(ctx context.Context, reader io.Reader, artifact Artifact, buffer []byte) error {
	hash := sha256.New()
	read, err := io.CopyBuffer(hash, io.LimitReader(bundleContextReader{ctx, reader}, int64(artifact.Bytes)+1), buffer)
	if err != nil {
		return describeReadError(artifact.Name, err)
	}
	if read != int64(artifact.Bytes) {
		return describeReadError(artifact.Name, errArtifactSize)
	}
	if fmt.Sprintf("%x", hash.Sum(nil)) != artifact.SHA256 {
		return fmt.Errorf("checksum mismatch in review file %s", artifact.Name)
	}
	return nil
}

func (m Metadata) checkReport(raw []byte, want Outcome, target string) (bundleReport, error) {
	var report bundleReport
	if json.Unmarshal(raw, &report) != nil || report.Version != network.DependencyReportVersion ||
		report.Gate == nil || outcome(report.Gate) != want ||
		report.Before.Project != m.Project || report.After.Project != m.Project ||
		report.Before.Namespace != m.Namespace || report.After.Namespace != m.Namespace ||
		report.Before.Environment != "before" || report.After.Environment != target ||
		report.Before.InputKind != m.inputKind("before") || report.After.InputKind != m.inputKind(target) {
		return bundleReport{}, fmt.Errorf("report differs from metadata")
	}
	if report.AnalysisRuleset != "" && !analysisRulesetPattern.MatchString(report.AnalysisRuleset) {
		return bundleReport{}, fmt.Errorf("invalid analysis ruleset")
	}
	return report, nil
}

func (m Metadata) inputKind(side string) string {
	for _, item := range m.Helm {
		if item.Environment == side {
			return "helm"
		}
	}
	return "manifest"
}

func (m Metadata) validate() error {
	_, offset := m.EvaluatedAt.Zone()
	switch m.SchemaVersion {
	case SchemaVersion:
		if m.GitHub != nil || m.InputSetSHA256 != "" || len(m.Helm) != 0 || len(m.ExternalRenders) != 0 {
			return fmt.Errorf("invalid v1 review provenance")
		}
	case extendedBundleVersion:
		if (m.GitHub != nil && !m.GitHub.valid()) || !validDigest(m.InputSetSHA256) {
			return fmt.Errorf("invalid v2 review provenance")
		}
	default:
		return errUnsupportedBundle
	}
	if len(m.ID) != 26 || !labelPattern.MatchString(m.ID) ||
		m.EvaluatedAt.IsZero() || offset != 0 || !labelPattern.MatchString(m.Project) || !labelPattern.MatchString(m.Namespace) ||
		!refPattern.MatchString(m.BeforeRef) || !refPattern.MatchString(m.AfterRef) ||
		len(m.ToolVersion) == 0 || len(m.ToolVersion) > 128 || (m.ToolCommit != "unknown" && !refPattern.MatchString(m.ToolCommit)) ||
		!m.Baseline.valid() || !m.Candidate.valid() || m.ExitCode != exitCode(m.Baseline.Blocking, m.Candidate.Blocking) {
		return fmt.Errorf("invalid review metadata fields")
	}
	helmSides := map[string]bool{}
	for _, item := range m.Helm {
		if (item.Environment != "before" && item.Environment != "after") || helmSides[item.Environment] ||
			item.Chart == "" || len(item.Chart) > 256 || item.ChartVersion == "" || len(item.ChartVersion) > 256 ||
			item.Release == "" || len(item.Release) > 53 || item.Target == "" || len(item.Target) > 32 || !validDigest(item.RenderedSHA256) {
			return fmt.Errorf("invalid Helm review metadata")
		}
		helmSides[item.Environment] = true
	}
	allowed := []string{"profile", "gate", "before.manifest", "after.manifest", "before.flows", "after.flows", "before.flow_capture", "after.flow_capture",
		"before.helm.chart", "after.helm.chart", "before.helm.values", "after.helm.values", "before.rendered.args", "after.rendered.args"}
	seen := map[string]bool{}
	indexed := map[string]int{}
	for _, input := range m.Inputs {
		if seen[input.Role] || !validDigest(input.SHA256) {
			return fmt.Errorf("invalid review input digests")
		}
		if !slices.Contains(allowed, input.Role) {
			side, rest, _ := strings.Cut(input.Role, ".")
			suffix, matched := strings.CutPrefix(rest, "manifest.")
			index, err := strconv.Atoi(suffix)
			if m.SchemaVersion != extendedBundleVersion || (side != "before" && side != "after") || !matched ||
				err != nil || strconv.Itoa(index) != suffix || index < 1 || index > maxManifestFiles {
				return fmt.Errorf("invalid review input role")
			}
			indexed[side]++
		}
		seen[input.Role] = true
	}
	if !seen["profile"] || !seen["gate"] {
		return fmt.Errorf("missing review input digests")
	}
	for _, side := range []string{"before", "after"} {
		if seen[side+".flow_capture"] && !seen[side+".flows"] {
			return fmt.Errorf("flow capture is missing its flow input digest")
		}
		if helmSides[side] {
			if !seen[side+".helm.chart"] || seen[side+".manifest"] || indexed[side] != 0 {
				return fmt.Errorf("inconsistent Helm and manifest input digests")
			}
		} else if seen[side+".helm.chart"] || seen[side+".helm.values"] || !manifestRoles(side, seen, indexed[side]) {
			return fmt.Errorf("missing or inconsistent manifest input digests")
		}
	}
	if m.SchemaVersion == extendedBundleVersion && m.InputSetSHA256 != inputSetDigest(m.Inputs) {
		return fmt.Errorf("review input set digest mismatch")
	}
	if err := m.validateExternalRenders(seen); err != nil {
		return err
	}
	if len(m.Artifacts) != len(reportNames) {
		return fmt.Errorf("invalid review artifact list")
	}
	for i, artifact := range m.Artifacts {
		if artifact.Name != reportNames[i] || artifact.Bytes <= 0 || artifact.Bytes > manifest.MaxTotal || !validDigest(artifact.SHA256) {
			return fmt.Errorf("invalid review artifact metadata or artifact exceeds size limit")
		}
	}
	return nil
}

func (o Outcome) valid() bool {
	return o.Required > 0 && (o.Status == "passed" && o.Blocking == 0 || o.Status == "failed" && o.Blocking > 0)
}

func validDigest(s string) bool {
	return len(s) == 64 && refPattern.MatchString(s)
}
