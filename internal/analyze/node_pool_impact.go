package analyze

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/uknowpro/kubewiser/internal/manifest"
	core "k8s.io/api/core/v1"
)

type NodePoolImpactContext struct {
	Pools   []CgroupPool
	Cgroups *CgroupReport
	Actions []Action
}

type NodePoolImpact struct {
	Pool    string             `json:"pool"`
	Changes []string           `json:"changes"`
	Cgroup  *CgroupComparison  `json:"cgroup,omitempty"`
	Paths   []NodePoolWorkload `json:"workload_paths"`
}

type NodePoolWorkload struct {
	Workload         string      `json:"workload"`
	CurrentPlacement []MatrixRow `json:"current_placement,omitempty"`
	TargetPlacement  []MatrixRow `json:"target_placement,omitempty"`
	CurrentDrain     []MatrixRow `json:"current_drain_and_pdb,omitempty"`
	TargetDrain      []MatrixRow `json:"target_drain_and_pdb,omitempty"`
}

func addNodePoolImpact(ctx context.Context, result *ImpactReview, before, after manifest.Set, ns string, declared []string, support NodePoolImpactContext) error {
	changed := map[string][]string{}
	for _, name := range declared {
		if name == "" || len(name) > 128 || name != strings.TrimSpace(name) || strings.ContainsAny(name, "\r\n") || changed[name] != nil {
			return fmt.Errorf("changed node pools must be distinct, nonempty names")
		}
		changed[name] = []string{"user_declared_pool_change"}
	}
	if support.Cgroups != nil {
		for _, c := range support.Cgroups.Pools {
			switch c.Status {
			case "mode_change", "hybrid_review", "conflicting_evidence":
				changed[c.Pool] = append(changed[c.Pool], "cgroup_"+c.Status)
			}
		}
	}
	old, oldReady := nodePoolInventory(before, support.Pools)
	next, nextReady := nodePoolInventory(after, support.Pools)
	if oldReady && nextReady {
		union := make(map[string]bool, len(old)+len(next))
		for name := range old {
			union[name] = true
		}
		for name := range next {
			union[name] = true
		}
		for name := range union {
			if !reflect.DeepEqual(old[name], next[name]) {
				changed[name] = append(changed[name], "supplied_node_inventory_changed")
			}
		}
	}
	if len(changed) == 0 {
		return nil
	}
	if !oldReady || !nextReady {
		result.Unchecked = append(result.Unchecked, "Complete, unambiguous before/after Nodes are needed to infer pool inventory changes")
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	placements := map[string]map[string]*NodePoolWorkload{}
	current := workloadPoolPlacements(before, support.Pools, support.Cgroups, support.Actions)
	target := workloadPoolPlacements(after, support.Pools, support.Cgroups, nil)
	for _, side := range []struct {
		rows   []workloadPoolPlacement
		target bool
	}{{current, false}, {target, true}} {
		for _, item := range side.rows {
			if item.Resource == "" && item.Status == "input_missing" {
				result.Unchecked = append(result.Unchecked, "Pool placement evidence is partial: "+item.Evidence)
			}
			if changed[item.Pool] == nil || item.Resource == "" || item.Pool == "ambiguous pool" || item.Pool == "unidentified pool" {
				continue
			}
			byWorkload := placements[item.Pool]
			if byWorkload == nil {
				byWorkload = map[string]*NodePoolWorkload{}
				placements[item.Pool] = byWorkload
			}
			path := byWorkload[item.Resource]
			if path == nil {
				path = &NodePoolWorkload{Workload: item.Resource}
				byWorkload[item.Resource] = path
			}
			if side.target {
				path.TargetPlacement = append(path.TargetPlacement, item.MatrixRow)
			} else {
				path.CurrentPlacement = append(path.CurrentPlacement, item.MatrixRow)
			}
		}
	}
	var oldDrain, newDrain map[string][]MatrixRow
	if len(placements) != 0 {
		oldDrain = impactDrainIndex(before, ns)
		newDrain = impactDrainIndex(after, ns)
	}
	cgroups := map[string]*CgroupComparison{}
	if support.Cgroups != nil {
		for i := range support.Cgroups.Pools {
			entry := &support.Cgroups.Pools[i]
			cgroups[entry.Pool] = entry
		}
	}

	remaining := 1000
	pathTruncated, drainTruncated := false, false
	for _, name := range slices.Sorted(maps.Keys(changed)) {
		if err := ctx.Err(); err != nil {
			return err
		}
		entry := NodePoolImpact{Pool: name, Changes: changed[name], Cgroup: cgroups[name], Paths: []NodePoolWorkload{}}
		for _, workload := range slices.Sorted(maps.Keys(placements[name])) {
			if remaining == 0 {
				break
			}
			path := placements[name][workload]
			path.CurrentDrain, path.TargetDrain = oldDrain[workload], newDrain[workload]
			if len(path.CurrentDrain) > 25 || len(path.TargetDrain) > 25 {
				drainTruncated = true
				path.CurrentDrain = path.CurrentDrain[:min(25, len(path.CurrentDrain))]
				path.TargetDrain = path.TargetDrain[:min(25, len(path.TargetDrain))]
			}
			entry.Paths = append(entry.Paths, *path)
			remaining--
		}
		if len(entry.Paths) < len(placements[name]) {
			pathTruncated = true
		}
		result.NodePools = append(result.NodePools, entry)
		result.Matrix = append(result.Matrix, poolImpactMatrix(entry))
	}
	if pathTruncated {
		result.Unchecked = append(result.Unchecked, "Node-pool impact report truncated at 1000 workload paths")
	}
	if drainTruncated {
		result.Unchecked = append(result.Unchecked, "Some node-pool paths contain only the first 25 drain/PDB findings per environment")
	}
	return nil
}

type poolNodeState struct {
	Labels        map[string]string
	Unschedulable bool
	Taints        []core.Taint
	Info          core.NodeSystemInfo
}

func nodePoolInventory(set manifest.Set, pools []CgroupPool) (map[string]map[string]poolNodeState, bool) {
	inventory := map[string]map[string]poolNodeState{}
	names := map[string]bool{}
	complete := len(set.Issues) == 0
	for _, r := range set.Resources {
		if manifest.String(r.Object, "apiVersion") != "v1" || manifest.String(r.Object, "kind") != "Node" {
			continue
		}
		var node core.Node
		if !typed(r.Object, &node) || node.Name == "" || names[node.Name] {
			complete = false
			continue
		}
		names[node.Name] = true
		pool, ok := poolForNode(node, pools)
		if !ok {
			complete = false
			continue
		}
		if inventory[pool] == nil {
			inventory[pool] = map[string]poolNodeState{}
		}
		inventory[pool][node.Name] = poolNodeState{node.Labels, node.Spec.Unschedulable, node.Spec.Taints, node.Status.NodeInfo}
	}
	return inventory, complete && len(inventory) != 0
}

func impactDrainIndex(set manifest.Set, ns string) map[string][]MatrixRow {
	result := map[string][]MatrixRow{}
	for _, finding := range workloadDrainFindings(set, ns) {
		ids := finding.SelectedWorkloads
		if len(ids) == 0 {
			ids = []string{finding.Resource}
		}
		for _, id := range ids {
			result[id] = append(result[id], finding.MatrixRow)
		}
	}
	return result
}

func poolImpactMatrix(entry NodePoolImpact) MatrixRow {
	row := MatrixRow{Topic: "node-pool-impact", Resource: entry.Pool, Status: "review_required",
		Current: "cgroup evidence unavailable", Target: "cgroup evidence unavailable",
		Evidence: strings.Join(entry.Changes, " · "),
		Action:   "Review the linked placement and disruption evidence and validate rescheduling in the target pool"}
	if entry.Cgroup != nil {
		row.Current, row.Target = entry.Cgroup.Current, entry.Cgroup.Target
	}
	if len(entry.Paths) == 0 {
		row.Evidence += " · no affected workload placement could be established from supplied Nodes"
		row.Status = "input_missing"
		return row
	}
	for i, path := range entry.Paths {
		details := []string{path.Workload}
		for _, item := range []struct {
			name string
			rows []MatrixRow
		}{
			{"current placement", path.CurrentPlacement}, {"target placement", path.TargetPlacement},
			{"current drain/PDB", path.CurrentDrain}, {"target drain/PDB", path.TargetDrain},
		} {
			if len(item.rows) == 0 {
				details = append(details, item.name+" unavailable")
				continue
			}
			var items []string
			for _, r := range item.rows {
				items = append(items, r.Resource+" ("+r.Status+")")
				if r.Status == "action_required" {
					row.Status = r.Status
				}
			}
			details = append(details, item.name+": "+strings.Join(items, ", "))
		}
		if i < 20 {
			row.Evidence += " · " + strings.Join(details, " · ")
		}
	}
	if len(entry.Paths) > 20 {
		row.Evidence += " · additional workload paths are available in the JSON report"
	}
	return row
}
