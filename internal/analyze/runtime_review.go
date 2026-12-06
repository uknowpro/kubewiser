package analyze

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/uknowpro/kubewiser/internal/manifest"
	"github.com/uknowpro/kubewiser/internal/scan"
)

type NodeRuntime struct {
	Node           string `json:"node"`
	Pool           string `json:"pool,omitempty"`
	OS             string `json:"os,omitempty"`
	Architecture   string `json:"architecture,omitempty"`
	Kernel         string `json:"kernel,omitempty"`
	Runtime        string `json:"runtime,omitempty"`
	RuntimeVersion string `json:"runtime_version,omitempty"`
	Cgroup         string `json:"cgroup"`
}

type NodeCgroupEvidence struct {
	Node string `json:"node"`
	Mode string `json:"mode"`
}

type ImageDockerfile struct {
	Image       string `json:"image"`
	Dockerfile  string `json:"dockerfile"`
	BuildTarget string `json:"build_target,omitempty"`
}

type RuntimeRehearsal struct {
	Environment  string `json:"environment"`
	Image        string `json:"image"`
	Runtime      string `json:"runtime"`
	Result       string `json:"result"`
	ImagePresent bool   `json:"image_present"`
}

type RuntimeEvidence struct {
	TargetPlatform *Platform            `json:"target_platform,omitempty"`
	Images         []ImageEvidence      `json:"image_indexes,omitempty"`
	Dockerfiles    []ImageDockerfile    `json:"dockerfiles,omitempty"`
	CurrentCgroups []NodeCgroupEvidence `json:"current_cgroups,omitempty"`
	TargetCgroups  []NodeCgroupEvidence `json:"target_cgroups,omitempty"`
	Rehearsals     []RuntimeRehearsal   `json:"rehearsals,omitempty"`
}

type RuntimeReview struct {
	Before     []NodeRuntime      `json:"current_nodes"`
	After      []NodeRuntime      `json:"target_nodes"`
	Actions    []Action           `json:"actions"`
	Matrix     []MatrixRow        `json:"matrix"`
	Rehearsals []RuntimeRehearsal `json:"rehearsals"`
	Unchecked  []string           `json:"unchecked"`
}

func ReviewRuntime(ctx context.Context, before, after manifest.Set, evidence RuntimeEvidence) (RuntimeReview, error) {
	report := RuntimeReview{Actions: []Action{}, Matrix: []MatrixRow{}, Rehearsals: []RuntimeRehearsal{}}
	report.Unchecked = []string{
		"Container runtime and cgroup inventory describe supplied evidence; cgroup mode is unavailable without node-specific evidence.",
		"Only supplied target image indexes and rehearsal results are reviewed. Runtime name and version do not establish application compatibility.",
	}
	var err error
	report.Before, err = nodeRuntimeInventory(before, evidence.CurrentCgroups)
	if err != nil {
		return report, err
	}
	report.After, err = nodeRuntimeInventory(after, evidence.TargetCgroups)
	if err != nil {
		return report, err
	}
	targetImages := workloadImages(after)
	currentImages := workloadImages(before)
	profile := ProjectProfile{TargetPlatform: evidence.TargetPlatform, Images: evidence.Images}
	if len(evidence.Images) > 0 && evidence.TargetPlatform == nil {
		return report, fmt.Errorf("runtime image index review requires target_platform")
	}
	targetWorkloads := manifest.Set{}
	for _, r := range after.Resources {
		if spec, _ := scan.PodSpec(r); spec != nil {
			targetWorkloads.Resources = append(targetWorkloads.Resources, r)
		}
	}
	if profile.TargetPlatform != nil {
		report.Actions, _, err = runtimeActions(targetWorkloads, profile)
		if err != nil {
			return report, err
		}
		for _, action := range report.Actions {
			if action.Requirement == "required" {
				report.Matrix = append(report.Matrix, MatrixRow{"image-platform", action.Resource, action.Current, action.Recommended, "action_required", action.Message, action.Verification})
			} else {
				report.Matrix = append(report.Matrix, MatrixRow{"image-platform", action.Resource, action.Current, action.Recommended, "review_required", action.Message, action.Verification})
			}
		}
	}
	for _, side := range []struct {
		name  string
		nodes []NodeRuntime
	}{{"current", report.Before}, {"target", report.After}} {
		for _, node := range side.nodes {
			state := fmt.Sprintf("%s/%s · %s %s · kernel %s · cgroup %s", node.OS, node.Architecture, node.Runtime, node.RuntimeVersion, node.Kernel, node.Cgroup)
			row := MatrixRow{Topic: "runtime", Resource: side.name + "/" + node.Node, Status: "review_required", Evidence: "supplied Node inventory", Action: "Verify application behavior on the selected node pool"}
			if side.name == "current" {
				row.Current, row.Target = state, "see target node inventory"
			} else {
				row.Current, row.Target = "see current node inventory", state
			}
			report.Matrix = append(report.Matrix, row)
		}
	}
	seen := map[string]bool{}
	for _, link := range evidence.Dockerfiles {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		if link.Image == "" || link.Dockerfile == "" || seen[link.Image] || !targetImages[link.Image] {
			return report, fmt.Errorf("Dockerfile evidence must be unique and explicitly linked to a supplied target workload image")
		}
		seen[link.Image] = true
		var plan Plan
		if err := attachDockerfile(&plan, link.Dockerfile, link.BuildTarget); err != nil {
			return report, err
		}
		for _, row := range plan.ApplicationSources {
			_, position, _ := strings.Cut(row.Resource, "#")
			row.Resource = link.Image
			if position != "" {
				row.Resource += "#" + position
			}
			row.Evidence += " · user-supplied Dockerfile-to-image binding"
			report.Matrix = append(report.Matrix, row)
		}
	}
	for _, r := range evidence.Rehearsals {
		if (r.Environment != "current" && r.Environment != "target") || r.Image == "" || r.Runtime == "" ||
			(r.Result != "passed" && r.Result != "failed" && r.Result != "inconclusive") {
			return report, fmt.Errorf("invalid runtime rehearsal evidence")
		}
		r.ImagePresent = r.Environment == "current" && currentImages[r.Image] || r.Environment == "target" && targetImages[r.Image]
		report.Rehearsals = append(report.Rehearsals, r)
	}
	return report, nil
}

func workloadImages(set manifest.Set) map[string]bool {
	images := map[string]bool{}
	for _, r := range set.Resources {
		spec, _ := scan.PodSpec(r)
		for _, field := range []string{"containers", "initContainers", "ephemeralContainers"} {
			for _, c := range manifest.Slice(spec[field]) {
				if image := manifest.String(manifest.Map(c), "image"); image != "" {
					images[image] = true
				}
			}
		}
	}
	return images
}

func nodeRuntimeInventory(set manifest.Set, supplied []NodeCgroupEvidence) ([]NodeRuntime, error) {
	modes := map[string]string{}
	for _, c := range supplied {
		if c.Node == "" || modes[c.Node] != "" || (c.Mode != "v1" && c.Mode != "v2" && c.Mode != "hybrid") {
			return nil, fmt.Errorf("invalid or duplicate node cgroup evidence")
		}
		modes[c.Node] = c.Mode
	}
	nodes := []NodeRuntime{}
	seen := map[string]bool{}
	for _, r := range set.Resources {
		if manifest.String(r.Object, "apiVersion") != "v1" || manifest.String(r.Object, "kind") != "Node" {
			continue
		}
		meta := manifest.Map(r.Object["metadata"])
		name := manifest.String(meta, "name")
		if name == "" || seen[name] {
			return nil, fmt.Errorf("invalid or duplicate Node identity")
		}
		seen[name] = true
		ni := manifest.Map(manifest.At(r.Object, "status", "nodeInfo"))
		runtime, version, _ := strings.Cut(manifest.String(ni, "containerRuntimeVersion"), "://")
		labels := manifest.Map(meta["labels"])
		pool := cmp.Or(manifest.String(labels, "kubernetes.azure.com/agentpool"), manifest.String(labels, "agentpool"), manifest.String(labels, "eks.amazonaws.com/nodegroup"), manifest.String(labels, "cloud.google.com/gke-nodepool"))
		nodes = append(nodes, NodeRuntime{Node: name, Pool: pool, OS: manifest.String(ni, "operatingSystem"), Architecture: manifest.String(ni, "architecture"), Kernel: manifest.String(ni, "kernelVersion"), Runtime: runtime, RuntimeVersion: version, Cgroup: cmp.Or(modes[name], "unknown")})
	}
	for node := range modes {
		if !seen[node] {
			return nil, fmt.Errorf("node cgroup evidence requires a matching supplied Node")
		}
	}
	slices.SortFunc(nodes, func(a, b NodeRuntime) int { return cmp.Compare(a.Node, b.Node) })
	return nodes, nil
}
