package network

import (
	"context"
	"fmt"
	"strings"

	"github.com/uknowpro/kubewiser/internal/manifest"
	"github.com/uknowpro/kubewiser/internal/scan"
	"github.com/uknowpro/kubewiser/internal/sourcecode"
)

type GoSourceInput struct {
	Path       string
	WorkloadID string
}

func attachGoSource(ctx context.Context, report *Discovery, set manifest.Set, input GoSourceInput) error {
	parts := strings.Split(input.WorkloadID, "/")
	if len(parts) != 4 {
		return fmt.Errorf("Go source binding must be group/kind/namespace/name")
	}
	w := Workload{Group: parts[0], Kind: parts[1], Namespace: parts[2], Name: parts[3]}
	found := 0
	for _, r := range set.Resources {
		if spec, _ := scan.PodSpec(r); spec != nil && resourceIdentity(r, report.Scope.Namespace) == w {
			found++
		}
	}
	if !validWorkload(w) || found != 1 || report.Scope.Namespace != "" && w.Namespace != report.Scope.Namespace {
		return fmt.Errorf("Go source binding requires one matching in-scope workload")
	}
	hints, skipped, err := sourcecode.ScanGoHTTP(ctx, input.Path)
	if err != nil {
		return err
	}
	deps := map[dependencyKey]*Dependency{}
	for _, d := range report.Dependencies {
		copy := d
		deps[d.key()] = &copy
	}
	services := indexDiscovery(set, report.Scope.Namespace).services
	for _, hint := range hints {
		if err := ctx.Err(); err != nil {
			return err
		}
		endpoint, scheme, portSource, ok := parseEndpoint(hint.Address, w.Namespace, services)
		if !ok || (scheme != "http" && scheme != "https") {
			skipped++
			continue
		}
		d := Dependency{Workload: w, Destination: endpoint}
		if deps[d.key()] == nil {
			if len(deps) == maxDependencies {
				return fmt.Errorf("dependency inventory exceeds %d unique paths", maxDependencies)
			}
			deps[d.key()] = &d
		}
		deps[d.key()].Evidence = append(deps[d.key()].Evidence, Evidence{Kind: "go_http_literal", Resource: w.ID(), File: hint.File, Line: hint.Line, Scheme: scheme, PortSource: portSource})
	}
	if skipped > 0 {
		report.Unchecked = append(report.Unchecked, fmt.Sprintf("unresolved_go_source_pattern: %d", skipped))
	}
	report.Dependencies = sortedDependencies(deps)
	return nil
}
