// Package reviewbundle implements offline PR review and report storage.
package reviewbundle

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/uknowpro/kubewiser/internal/manifest"
	"github.com/uknowpro/kubewiser/internal/network"
)

const (
	SchemaVersion   = "v1"
	extendedProfile = "v2"
	maxSettings     = 64 << 10
)

var (
	labelPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	refPattern   = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
)

type source struct {
	Manifest        string         `json:"manifest,omitempty"`
	Manifests       []string       `json:"manifests,omitempty"`
	Helm            *helmInput     `json:"helm,omitempty"`
	RenderedWith    *externalInput `json:"rendered_with,omitempty"`
	Flows           string         `json:"flows,omitempty"`
	FlowCapture     string         `json:"flow_capture,omitempty"`
	PolicyInventory bool           `json:"policy_inventory_complete"`
}

func (s source) requiresV2() bool {
	return s.Manifests != nil || s.Helm != nil || s.RenderedWith != nil
}

type profile struct {
	SchemaVersion string `json:"schema_version"`
	Project       string `json:"project"`
	Namespace     string `json:"namespace"`
	Before        source `json:"before"`
	After         source `json:"after"`
	Gate          string `json:"gate"`
}

type InputDigest struct {
	Role   string `json:"role"`
	SHA256 string `json:"sha256"`
}

type Prepared struct {
	profile       profile
	gate          network.GatePolicy
	before, after network.EvaluatedEnvironment
	inputs        []InputDigest
	helm          []HelmEvidence
	external      []ExternalRenderEvidence
}

func Prepare(ctx context.Context, filename, beforeRoot, afterRoot string) (Prepared, error) {
	var run Prepared
	root, err := os.OpenRoot(filepath.Dir(filename))
	if err != nil {
		return run, fmt.Errorf("open review profile directory")
	}
	defer root.Close()
	raw, err := run.readInput(root, filepath.Base(filename), "profile", maxSettings)
	if err != nil {
		return run, err
	}
	if strictJSON(raw, &run.profile) != nil {
		return run, fmt.Errorf("invalid review profile JSON")
	}
	p := run.profile
	if (p.SchemaVersion != SchemaVersion && p.SchemaVersion != extendedProfile) ||
		!labelPattern.MatchString(p.Project) || !labelPattern.MatchString(p.Namespace) {
		return run, fmt.Errorf("review profile requires schema_version v1 or v2 and valid project and namespace labels")
	}
	if p.SchemaVersion == SchemaVersion && (p.Before.requiresV2() || p.After.requiresV2()) {
		return run, fmt.Errorf("manifest lists, Helm input and external rendering provenance require review profile schema_version v2")
	}
	raw, err = run.readInput(root, p.Gate, "gate", manifest.MaxFile)
	if err != nil {
		return run, err
	}
	run.gate, err = readGate(raw, p.Namespace)
	if err != nil {
		return run, err
	}
	run.before, err = run.inspect(ctx, beforeRoot, "before", p.Before)
	if err == nil {
		run.after, err = run.inspect(ctx, afterRoot, "after", p.After)
	}
	return run, err
}

func (run Prepared) ProfileVersion() string {
	return run.profile.SchemaVersion
}

func (run *Prepared) inspect(ctx context.Context, dirname, role string, src source) (network.EvaluatedEnvironment, error) {
	var empty network.EvaluatedEnvironment
	root, err := os.OpenRoot(dirname)
	if err != nil {
		return empty, fmt.Errorf("open %s input root", role)
	}
	defer root.Close()
	input := network.EnvironmentInput{Scope: network.InputScope{
		InputKind: "manifest", Project: run.profile.Project, Environment: role,
		Namespace: run.profile.Namespace, PoliciesKnown: src.PolicyInventory,
	}}
	if src.Helm != nil {
		if src.Manifest != "" || src.Manifests != nil {
			return empty, fmt.Errorf("%s requires one manifest, a list of manifests, or a Helm chart", role)
		}
		if src.RenderedWith != nil {
			return empty, fmt.Errorf("%s rendered_with requires manifest input", role)
		}
		rendered, err := run.readHelm(ctx, root, role, *src.Helm)
		if err != nil {
			return empty, err
		}
		input.Set = rendered.Set
		input.Scope.InputKind = "helm"
		input.Scope.CoverageIssues = rendered.Unchecked
	} else {
		input.Set, err = run.readManifests(ctx, root, role, src)
		if err != nil {
			return empty, err
		}
		if src.RenderedWith != nil {
			if err := run.recordExternalRender(root, role, *src.RenderedWith, input.Set.Inputs); err != nil {
				return empty, err
			}
			input.Scope.CoverageIssues = append(input.Scope.CoverageIssues, "external renderer metadata declared by the input profile")
		}
	}
	if src.FlowCapture != "" && src.Flows == "" {
		return empty, fmt.Errorf("%s flow capture requires saved flows", role)
	}
	if src.Flows != "" {
		input.FlowData, err = run.readInput(root, src.Flows, role+".flows", manifest.MaxFile)
		if err != nil {
			return empty, err
		}
	}
	if src.FlowCapture != "" {
		input.CaptureData, err = run.readInput(root, src.FlowCapture, role+".flow_capture", maxSettings)
		if err != nil {
			return empty, err
		}
	}
	report, err := network.Inspect(ctx, input)
	if err != nil {
		if err := CheckContext(ctx); err != nil {
			return empty, err
		}
		var flowErr *network.FlowInputError
		if errors.As(err, &flowErr) {
			return empty, fmt.Errorf("%s %w", role, flowErr)
		}
		return empty, fmt.Errorf("%s network inputs could not be analyzed; check manifest and flow evidence format and limits", role)
	}
	return report, nil
}

func (run *Prepared) readInput(root *os.Root, path, role string, limit int) ([]byte, error) {
	if !relativePath(path) {
		return nil, fmt.Errorf("%s requires a relative file inside its input root", role)
	}
	data, err := readRegular(root, filepath.FromSlash(path), limit)
	if errors.Is(err, errRegularSizeLimit) {
		return nil, fmt.Errorf("%s exceeds the %d-byte read limit: %w", role, limit, err)
	}
	if err != nil {
		return nil, fmt.Errorf("%s must be a readable regular file within the input root and at most %d bytes", role, limit)
	}
	run.inputs = append(run.inputs, InputDigest{Role: role, SHA256: digest(data)})
	return data, nil
}

func relativePath(path string) bool {
	return len(path) <= 512 && path != "." && fs.ValidPath(path) && filepath.IsLocal(filepath.FromSlash(path)) &&
		!strings.ContainsAny(path, `<>:"\|?*`) && strings.IndexFunc(path, unicode.IsControl) == -1
}

var errRegularSizeLimit = errors.New("file size limit exceeded")

func readRegular(root *os.Root, name string, limit int) ([]byte, error) {
	info, err := root.Stat(name)
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("invalid file")
	}
	if info.Size() > int64(limit) {
		return nil, errRegularSizeLimit
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err = f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("invalid open file")
	}
	if info.Size() > int64(limit) {
		return nil, errRegularSizeLimit
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return nil, fmt.Errorf("file read error")
	}
	if len(data) > limit {
		return nil, errRegularSizeLimit
	}
	return data, nil
}

func strictJSON(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(target) != nil || decoder.Decode(new(any)) != io.EOF {
		return fmt.Errorf("invalid JSON")
	}
	return nil
}

func digest(data []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func (run Prepared) Compare(beforeRef, afterRef string, github GitHubRun, now time.Time) (Result, error) {
	if !refPattern.MatchString(beforeRef) || !refPattern.MatchString(afterRef) {
		return Result{}, fmt.Errorf("enter full lower-case Git commit IDs with --before-ref and --after-ref")
	}
	if github != (GitHubRun{}) && !github.valid() {
		return Result{}, fmt.Errorf("GitHub review metadata requires a repository, pull request, run ID and attempt")
	}
	options := network.CompareOptions{Required: run.gate.Required}
	baseline, err := network.CompareInventory(run.before, run.before, options)
	if err != nil {
		return Result{}, err
	}
	candidate, err := network.CompareInventory(run.before, run.after, options)
	if err != nil {
		return Result{}, err
	}
	for _, report := range []*network.Comparison{&baseline, &candidate} {
		network.ApplyGate(report, run.gate, now)
	}
	result := newResult(run, beforeRef, afterRef, now.UTC(), baseline, candidate)
	if run.profile.SchemaVersion == extendedProfile || github != (GitHubRun{}) {
		result.SchemaVersion = extendedBundleVersion
		result.InputSetSHA256 = inputSetDigest(result.Inputs)
	}
	if github != (GitHubRun{}) {
		result.GitHub = &github
	}
	return result, nil
}
