package reviewbundle

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/uknowpro/kubewiser/internal/manifest"
	"github.com/uknowpro/kubewiser/internal/render"
)

type helmInput struct {
	Chart   string `json:"chart"`
	Values  string `json:"values,omitempty"`
	Release string `json:"release"`
	Target  string `json:"target_version"`
}

type HelmEvidence struct {
	Environment    string `json:"environment"`
	Chart          string `json:"chart"`
	ChartVersion   string `json:"chart_version"`
	Release        string `json:"release"`
	Target         string `json:"target_version"`
	RenderedSHA256 string `json:"rendered_sha256"`
}

func (run *Prepared) readHelm(ctx context.Context, root *os.Root, role string, source helmInput) (render.Result, error) {
	var result render.Result
	if !relativePath(source.Chart) || source.Release == "" || source.Target == "" {
		return result, fmt.Errorf("%s Helm input requires a relative chart directory, release name and target version", role)
	}
	path := filepath.FromSlash(source.Chart)
	info, err := root.Lstat(path)
	if err != nil || !info.IsDir() {
		return result, fmt.Errorf("%s Helm chart must be a local unpacked directory", role)
	}
	chart, err := root.OpenRoot(path)
	if err != nil {
		return result, fmt.Errorf("open %s Helm chart within the input root", role)
	}
	defer chart.Close()
	snapshot, err := render.SnapshotChart(ctx, chart)
	if err != nil {
		return result, fmt.Errorf("%s Helm chart: %w", role, err)
	}
	run.inputs = append(run.inputs, InputDigest{Role: role + ".helm.chart", SHA256: snapshot.SHA256})
	var values []byte
	if source.Values != "" {
		values, err = run.readInput(root, source.Values, role+".helm.values", manifest.MaxFile)
		if err != nil {
			return result, err
		}
	}
	result, err = snapshot.Render(ctx, render.Options{
		Release: source.Release, Target: source.Target, Namespace: run.profile.Namespace,
	}, values)
	if err != nil {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		return result, fmt.Errorf("%s Helm rendering failed: %w", role, err)
	}
	if len(result.Set.Resources) == 0 || len(result.Set.Issues) > 0 {
		return result, fmt.Errorf("%s Helm output is empty or malformed", role)
	}
	renderedInputs := make([]InputDigest, 0, len(result.Set.Inputs))
	for _, input := range result.Set.Inputs {
		renderedInputs = append(renderedInputs, InputDigest{Role: input.File, SHA256: input.SHA256})
	}
	run.helm = append(run.helm, HelmEvidence{
		Environment: role, Chart: result.ChartName, ChartVersion: result.ChartVersion, Release: result.Release,
		Target: result.Target, RenderedSHA256: inputSetDigest(renderedInputs),
	})
	return result, nil
}
