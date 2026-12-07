package analyze

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/uknowpro/kubewiser/internal/manifest"
	"github.com/uknowpro/kubewiser/internal/scan"
	core "k8s.io/api/core/v1"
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
	Before             []NodeRuntime       `json:"current_nodes"`
	After              []NodeRuntime       `json:"target_nodes"`
	Actions            []Action            `json:"actions"`
	Matrix             []MatrixRow         `json:"matrix"`
	Rehearsals         []RuntimeRehearsal  `json:"rehearsals"`
	DockerfileBindings []DockerfileBinding `json:"dockerfile_bindings,omitempty"`
	Unchecked          []string            `json:"unchecked"`
}

type DockerfileBinding struct {
	Image       string                `json:"image"`
	BuildTarget string                `json:"build_target,omitempty"`
	Workload    string                `json:"workload"`
	Placements  []DockerfilePlacement `json:"target_placements"`
}

type DockerfilePlacement struct {
	Pool        string   `json:"pool"`
	Kind        string   `json:"kind"`
	Nodes       []string `json:"nodes"`
	CgroupModes []string `json:"cgroup_modes"`
}

func ReviewRuntime(ctx context.Context, before, after manifest.Set, evidence RuntimeEvidence, pools []CgroupPool) (RuntimeReview, error) {
	report := RuntimeReview{Actions: []Action{}, Matrix: []MatrixRow{}, Rehearsals: []RuntimeRehearsal{}}
	report.Unchecked = []string{
		"Container runtime and cgroup inventory describe supplied evidence; cgroup mode is unavailable without node-specific evidence.",
		"Only supplied target image indexes and rehearsal results are reviewed. Runtime name and version do not establish application compatibility.",
	}
	var err error
	report.Before, err = nodeRuntimeInventory(before, evidence.CurrentCgroups, pools)
	if err != nil {
		return report, err
	}
	report.After, err = nodeRuntimeInventory(after, evidence.TargetCgroups, pools)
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
				report.Matrix = append(report.Matrix, MatrixRow{Topic: "image-platform", Resource: action.Resource, Current: action.Current,
					Target: action.Recommended, Status: "action_required", Evidence: action.Message, Action: action.Verification})
			} else {
				report.Matrix = append(report.Matrix, MatrixRow{Topic: "image-platform", Resource: action.Resource, Current: action.Current,
					Target: action.Recommended, Status: "review_required", Evidence: action.Message, Action: action.Verification})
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
	var placements map[string][]DockerfilePlacement
	if len(evidence.Dockerfiles) > 0 {
		targetIDs := map[string]bool{}
		for _, link := range evidence.Dockerfiles {
			maps.Copy(targetIDs, targetImages[link.Image])
		}
		var placementInputs manifest.Set
		for _, r := range after.Resources {
			if targetIDs[r.ID()] || manifest.String(r.Object, "kind") == "Node" {
				placementInputs.Resources = append(placementInputs.Resources, r)
			}
		}
		placements = dockerfilePlacements(placementInputs, pools, report.After)
	}
	for _, link := range evidence.Dockerfiles {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		if link.Image == "" || link.Dockerfile == "" || seen[link.Image] || len(targetImages[link.Image]) == 0 {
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
		for _, workload := range slices.Sorted(maps.Keys(targetImages[link.Image])) {
			binding := DockerfileBinding{Image: link.Image, Workload: workload, BuildTarget: link.BuildTarget,
				Placements: append([]DockerfilePlacement{}, placements[workload]...)}
			report.DockerfileBindings = append(report.DockerfileBindings, binding)
			report.Matrix = append(report.Matrix, dockerfilePlacementRow(binding))
		}
	}
	for _, r := range evidence.Rehearsals {
		if (r.Environment != "current" && r.Environment != "target") || r.Image == "" || r.Runtime == "" ||
			(r.Result != "passed" && r.Result != "failed" && r.Result != "inconclusive") {
			return report, fmt.Errorf("invalid runtime rehearsal evidence")
		}
		r.ImagePresent = r.Environment == "current" && len(currentImages[r.Image]) > 0 || r.Environment == "target" && len(targetImages[r.Image]) > 0
		report.Rehearsals = append(report.Rehearsals, r)
	}
	return report, nil
}

func workloadImages(set manifest.Set) map[string]map[string]bool {
	images := map[string]map[string]bool{}
	for _, r := range set.Resources {
		spec, _ := scan.PodSpec(r)
		for _, field := range []string{"containers", "initContainers", "ephemeralContainers"} {
			for _, c := range manifest.Slice(spec[field]) {
				if image := manifest.String(manifest.Map(c), "image"); image != "" {
					if images[image] == nil {
						images[image] = map[string]bool{}
					}
					images[image][r.ID()] = true
				}
			}
		}
	}
	return images
}

func dockerfilePlacements(set manifest.Set, pools []CgroupPool, nodes []NodeRuntime) map[string][]DockerfilePlacement {
	nodeModes := make(map[string]string, len(nodes))
	for _, node := range nodes {
		nodeModes[node.Node] = node.Cgroup
	}
	result := map[string][]DockerfilePlacement{}
	for _, placement := range workloadPoolPlacements(set, pools, nil, nil) {
		if len(placement.Nodes) == 0 {
			continue
		}
		kind := "candidate"
		if placement.Observed {
			kind = "supplied_node_binding"
		}
		modes := map[string]bool{}
		for _, node := range placement.Nodes {
			modes[cmp.Or(nodeModes[node], "unknown")] = true
		}
		result[placement.Resource] = append(result[placement.Resource], DockerfilePlacement{Pool: placement.Pool, Kind: kind,
			Nodes: placement.Nodes, CgroupModes: slices.Sorted(maps.Keys(modes))})
	}
	return result
}

func dockerfilePlacementRow(binding DockerfileBinding) MatrixRow {
	row := MatrixRow{Topic: "dockerfile-placement", Resource: binding.Workload, Current: binding.Image, Status: "review_required",
		Evidence: "explicit Dockerfile-to-image binding and supplied workload and Node declarations", Action: "Verify the deployed image and effective JVM or cgroup behavior on the target pool"}
	if len(binding.Placements) == 0 {
		row.Status, row.Target = "input_missing", "No placement established from supplied target Nodes"
		return row
	}
	var summary []string
	for _, p := range binding.Placements {
		summary = append(summary, fmt.Sprintf("%s (%s, cgroup %s)", p.Pool, p.Kind, strings.Join(p.CgroupModes, "/")))
		if p.Pool == "ambiguous pool" || p.Pool == "unidentified pool" || slices.Contains(p.CgroupModes, "unknown") {
			row.Status = "input_missing"
		}
	}
	row.Target = strings.Join(summary, " · ")
	return row
}

func nodeRuntimeInventory(set manifest.Set, supplied []NodeCgroupEvidence, pools []CgroupPool) ([]NodeRuntime, error) {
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
		var node core.Node
		var pool string
		if typed(r.Object, &node) {
			if name, ok := poolForNode(node, pools); ok {
				pool = name
			}
		}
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
