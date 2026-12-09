package workloadreview

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/uknowpro/kubewiser/internal/cluster"
	"github.com/uknowpro/kubewiser/internal/manifest"
	"github.com/uknowpro/kubewiser/internal/network"
	"github.com/uknowpro/kubewiser/internal/render"
)

type Input struct {
	Source          string
	Snapshot        string
	Chart           string
	Values          string
	Release         string
	TargetVersion   string
	Project         string
	Environment     string
	Namespace       string
	Flows           string
	FlowCapture     string
	PolicyInventory bool
	SourceCode      *network.GoSourceInput
}

func Load(ctx context.Context, id string, source Input) (network.EnvironmentInput, error) {
	count := 0
	for _, value := range []string{source.Source, source.Snapshot, source.Chart} {
		if value != "" {
			count++
		}
	}
	if count != 1 || (source.Values != "" && source.Chart == "") {
		return network.EnvironmentInput{}, fmt.Errorf("choose exactly one manifest source, snapshot or chart; values require a chart")
	}
	input := network.EnvironmentInput{FlowFile: source.Flows, CaptureFile: source.FlowCapture, SourceCode: source.SourceCode, Scope: network.InputScope{
		Project: source.Project, Environment: cmp.Or(source.Environment, id), Namespace: source.Namespace, PoliciesKnown: source.PolicyInventory,
	}}
	var err error
	switch {
	case source.Source != "":
		input.Scope.InputKind = "manifest"
		input.Set, err = manifest.Load(ctx, source.Source)
	case source.Snapshot != "":
		input.Scope.InputKind = "snapshot"
		var snap cluster.Snapshot
		snap, err = cluster.Read(source.Snapshot)
		input.Set.Resources = snap.Resources
		input.Scope.SnapshotSource = snap.Source()
		if input.Scope.Namespace == "" {
			input.Scope.Namespace = snap.Namespace
		}
		if snap.Namespace != "" && input.Scope.Namespace != snap.Namespace {
			return input, fmt.Errorf("requested namespace differs from the snapshot namespace")
		}
		if len(snap.Gaps) > 0 {
			input.Scope.CoverageIssues = append(input.Scope.CoverageIssues, "snapshot_collection_gaps")
			input.Scope.PoliciesKnown = false
		}
		if len(snap.Redacted) > 0 {
			input.Scope.CoverageIssues = append(input.Scope.CoverageIssues, "snapshot_redacted_fields")
			input.Scope.PoliciesKnown = false
		}
	case source.Chart != "":
		input.Scope.InputKind = "helm"
		if input.Scope.Namespace == "" {
			input.Scope.Namespace = "default"
		}
		if source.Release == "" {
			source.Release = "kubewiser"
		}
		var result render.Result
		result, err = render.Render(ctx, render.Options{Chart: source.Chart, Values: source.Values, Release: source.Release, Namespace: input.Scope.Namespace, Target: source.TargetVersion})
		input.Set = result.Set
		input.Scope.CoverageIssues = append(input.Scope.CoverageIssues, result.Unchecked...)
	}
	return input, err
}

func ReadJSON(path string, field string, dst any) error {
	b, err := manifest.ReadBounded(path, manifest.MaxFile)
	if err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(b))
	decoder.DisallowUnknownFields()
	if decoder.Decode(dst) != nil || decoder.Decode(new(any)) != io.EOF {
		return fmt.Errorf("invalid %s JSON", field)
	}
	return nil
}
