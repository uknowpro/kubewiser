package network

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/uknowpro/kubewiser/internal/manifest"
	"github.com/uknowpro/kubewiser/internal/scan"
	"github.com/uknowpro/kubewiser/internal/sourcecode"
)

type GoSourceInput struct {
	Path             string
	WorkloadID       string
	Container        string
	IncludeTests     bool
	IncludeVendor    bool
	IncludeGenerated bool
}

func attachGoSource(ctx context.Context, report *Discovery, set manifest.Set, input GoSourceInput) error {
	parts := strings.Split(input.WorkloadID, "/")
	if len(parts) != 4 {
		return fmt.Errorf("Go source binding must be group/kind/namespace/name")
	}
	w := Workload{Group: parts[0], Kind: parts[1], Namespace: parts[2], Name: parts[3]}
	found := 0
	var resource manifest.Resource
	for _, r := range set.Resources {
		if spec, _ := scan.PodSpec(r); spec != nil && resourceIdentity(r, report.Scope.Namespace) == w {
			found++
			resource = r
		}
	}
	if !validWorkload(w) || found != 1 || report.Scope.Namespace != "" && w.Namespace != report.Scope.Namespace {
		return fmt.Errorf("Go source binding requires one matching in-scope workload")
	}
	hints, skipped, err := sourcecode.ScanGoHTTP(ctx, input.Path, sourcecode.GoHTTPOptions{
		IncludeTests: input.IncludeTests, IncludeVendor: input.IncludeVendor, IncludeGenerated: input.IncludeGenerated,
	})
	if err != nil {
		return err
	}
	deps := map[dependencyKey]*Dependency{}
	for _, d := range report.Dependencies {
		copy := d
		deps[d.key()] = &copy
	}
	index := indexDiscovery(set, report.Scope.Namespace)
	keys := map[string]bool{}
	for _, hint := range hints {
		if hint.Environment != "" {
			keys[hint.Environment] = true
		}
	}
	var env map[string]configuredValue
	container, base := sourceContainer(resource, input.Container)
	if input.Container != "" && container == nil {
		return fmt.Errorf("Go source binding requires a unique container with the supplied name")
	}
	if len(keys) != 0 && container != nil {
		entries := 0
		env, err = discoverEnvironmentMatching(container, resource, base, w, index, map[string]int{}, &entries, keys)
		if err != nil {
			return err
		}
	}
	containerName := manifest.String(container, "name")
	for _, hint := range hints {
		if err := ctx.Err(); err != nil {
			return err
		}
		address, kind := hint.Address, "go_http_literal"
		var configured configuredValue
		if hint.Environment != "" {
			var ok bool
			configured, ok = env[hint.Environment]
			if !ok {
				skipped++
				continue
			}
			address, kind = configured.value, "go_http_environment"
		}
		endpoint, scheme, portSource, ok := parseEndpoint(address, w.Namespace, index.services)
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
		if hint.Environment != "" {
			binding := configured.evidence
			binding.Container, binding.Scheme, binding.PortSource = containerName, scheme, portSource
			deps[d.key()].Evidence = append(deps[d.key()].Evidence, binding)
		}
		deps[d.key()].Evidence = append(deps[d.key()].Evidence, Evidence{Kind: kind, Resource: w.ID(), Container: containerName, Key: hint.Environment, File: hint.File, Line: hint.Line, Scheme: scheme, PortSource: portSource})
	}
	if skipped > 0 {
		report.Unchecked = append(report.Unchecked, fmt.Sprintf("unresolved_go_source_pattern: %d", skipped))
	}
	report.Dependencies = sortedDependencies(deps)
	return nil
}

func sourceContainer(resource manifest.Resource, name string) (map[string]any, string) {
	spec, path := scan.PodSpec(resource)
	regular := manifest.Slice(spec["containers"])
	if name == "" {
		if len(regular) == 1 {
			return manifest.Map(regular[0]), path + "/containers/0"
		}
		return nil, ""
	}
	var selected map[string]any
	var base string
	for _, field := range []string{"containers", "initContainers"} {
		for i, raw := range manifest.Slice(spec[field]) {
			container := manifest.Map(raw)
			if manifest.String(container, "name") != name {
				continue
			}
			if selected != nil {
				return nil, ""
			}
			selected, base = container, path+"/"+field+"/"+strconv.Itoa(i)
		}
	}
	return selected, base
}
