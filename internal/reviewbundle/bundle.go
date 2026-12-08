package reviewbundle

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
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
	SchemaVersion  string         `json:"schema_version"`
	ID             string         `json:"id"`
	EvaluatedAt    time.Time      `json:"evaluated_at"`
	Project        string         `json:"project"`
	Namespace      string         `json:"namespace"`
	BeforeRef      string         `json:"before_ref"`
	AfterRef       string         `json:"after_ref"`
	ToolVersion    string         `json:"tool_version"`
	ToolCommit     string         `json:"tool_commit"`
	Baseline       Outcome        `json:"baseline"`
	Candidate      Outcome        `json:"candidate"`
	ExitCode       int            `json:"exit_code"`
	Inputs         []InputDigest  `json:"inputs"`
	Artifacts      []Artifact     `json:"artifacts"`
	GitHub         *GitHubRun     `json:"github,omitempty"`
	InputSetSHA256 string         `json:"input_set_sha256,omitempty"`
	Helm           []HelmEvidence `json:"helm,omitempty"`
}

type Result struct {
	Metadata
	BaselineReport  network.Comparison
	CandidateReport network.Comparison
	pathChanges     blockingPathChanges
}

func newResult(run Prepared, beforeRef, afterRef string, now time.Time, baseline, candidate network.Comparison) Result {
	changes := compareBlockingPaths(baseline, candidate)
	network.RedactComparisonAddresses(&baseline)
	network.RedactComparisonAddresses(&candidate)
	return Result{
		Metadata: Metadata{
			SchemaVersion: SchemaVersion, ID: strings.ToLower(rand.Text()), EvaluatedAt: now,
			Project: run.profile.Project, Namespace: run.profile.Namespace,
			BeforeRef: beforeRef, AfterRef: afterRef, ToolVersion: buildinfo.Version, ToolCommit: buildinfo.Commit,
			Baseline: outcome(baseline.Gate), Candidate: outcome(candidate.Gate),
			ExitCode: exitCode(baseline.Gate.Blocking, candidate.Gate.Blocking),
			Inputs:   slices.Clone(run.inputs), Helm: slices.Clone(run.helm),
		},
		BaselineReport: baseline, CandidateReport: candidate, pathChanges: changes,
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

func (r Result) Save(dirname string, koreanHTML, englishHTML []byte) (Metadata, error) {
	m := r.Metadata
	baseline, err := encodeJSON(r.BaselineReport)
	if err != nil {
		return m, err
	}
	candidate, err := encodeJSON(r.CandidateReport)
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
	return m, persistBundle(dirname, payloads, data, func(file *os.File, contents []byte) error {
		_, err := file.Write(contents)
		return err
	})
}

func persistBundle(dirname string, payloads [][]byte, metadata []byte, writePayload func(*os.File, []byte) error) error {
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
		f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		created = append(created, name)
		err = writePayload(f, data)
		closeErr := f.Close()
		if err != nil {
			return err
		}
		return closeErr
	}
	for i, payload := range payloads {
		if err := write(reportNames[i], payload); err != nil {
			return err
		}
	}
	if err := write(pendingMetadataFile, metadata); err != nil {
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
	if r.Candidate.Blocking > 0 {
		fmt.Fprint(&summary, "\n| Candidate row | Gate condition | Next check |\n| ---: | --- | --- |\n")
		const limit = 8
		written := 0
		for _, decision := range r.CandidateReport.Gate.Decisions {
			if !blocks(decision) {
				continue
			}
			if written == limit {
				break
			}
			fmt.Fprintf(&summary, "| %d | `%s` | `%s` |\n", decision.Row,
				decision.Condition, r.CandidateReport.Rows[decision.Row-1].NextCheck)
			written++
		}
		if remaining := r.Candidate.Blocking - written; remaining > 0 {
			fmt.Fprintf(&summary, "\n%d more blocking decisions in the candidate report.\n", remaining)
		}
	}
	writeEvidenceSummary(&summary, r.CandidateReport)
	fmt.Fprint(&summary, "\nOpen `review.en.html` or `review.ko.html` for the candidate's evidence. Row numbers above are one-based in `candidate.json`. Review `baseline.json` for existing baseline findings.\n")
	return summary.Bytes()
}

func Verify(dirname string) (Metadata, error) {
	root, err := os.OpenRoot(dirname)
	if err != nil {
		return Metadata{}, err
	}
	defer root.Close()
	return verify(root)
}

func verify(root *os.Root) (Metadata, error) {
	dir, err := root.Open(".")
	if err != nil {
		return Metadata{}, err
	}
	entries, err := dir.ReadDir(len(reportNames) + 2)
	_ = dir.Close()
	if err != nil || len(entries) != len(reportNames)+1 {
		return Metadata{}, fmt.Errorf("unexpected directory contents or missing review artifact")
	}
	return verifyFiles(func(name string, limit int) ([]byte, error) { return readBundleFile(root, name, limit) })
}

func verifyFiles(read func(name string, limit int) ([]byte, error)) (Metadata, error) {
	var m Metadata
	raw, err := read(metadataFile, maxSettings)
	if err != nil || strictJSON(raw, &m) != nil {
		return m, fmt.Errorf("missing or invalid review metadata")
	}
	if err := m.validate(); err != nil {
		return m, err
	}
	for _, artifact := range m.Artifacts {
		raw, err := read(artifact.Name, artifact.Bytes)
		if err != nil || len(raw) != artifact.Bytes || digest(raw) != artifact.SHA256 {
			return m, fmt.Errorf("missing or modified review artifact %s", artifact.Name)
		}
		switch artifact.Name {
		case "baseline.json":
			err = m.checkReport(raw, m.Baseline, "before")
		case "candidate.json":
			err = m.checkReport(raw, m.Candidate, "after")
		}
		if err != nil {
			return m, fmt.Errorf("report metadata mismatch in %s", artifact.Name)
		}
	}
	return m, nil
}

func readBundleFile(root *os.Root, name string, limit int) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("invalid bundle file")
	}
	return readRegular(root, filepath.FromSlash(name), limit)
}

func (m Metadata) checkReport(raw []byte, want Outcome, target string) error {
	var report struct {
		Version string              `json:"schema_version"`
		Before  network.InputScope  `json:"before_scope"`
		After   network.InputScope  `json:"after_scope"`
		Gate    *network.GateReport `json:"gate"`
	}
	if json.Unmarshal(raw, &report) != nil || report.Version != network.DependencyReportVersion ||
		report.Gate == nil || outcome(report.Gate) != want ||
		report.Before.Project != m.Project || report.After.Project != m.Project ||
		report.Before.Namespace != m.Namespace || report.After.Namespace != m.Namespace ||
		report.Before.Environment != "before" || report.After.Environment != target ||
		report.Before.InputKind != m.inputKind("before") || report.After.InputKind != m.inputKind(target) {
		return fmt.Errorf("report differs from metadata")
	}
	return nil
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
		if m.GitHub != nil || m.InputSetSHA256 != "" || len(m.Helm) != 0 {
			return fmt.Errorf("invalid v1 review provenance")
		}
	case extendedBundleVersion:
		if (m.GitHub != nil && !m.GitHub.valid()) || !validDigest(m.InputSetSHA256) {
			return fmt.Errorf("invalid v2 review provenance")
		}
	default:
		return fmt.Errorf("unsupported review bundle schema")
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
		"before.helm.chart", "after.helm.chart", "before.helm.values", "after.helm.values"}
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
