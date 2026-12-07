package analyze

import (
	"slices"
	"strings"

	"github.com/uknowpro/kubewiser/internal/manifest"
)

func storageBindingMode(class map[string]any) string {
	if class == nil {
		return ""
	}
	if class["volumeBindingMode"] == nil {
		return "Immediate"
	}
	return manifest.String(class, "volumeBindingMode")
}

func storageStrings(value any) []string {
	var out []string
	for _, entry := range manifest.Slice(value) {
		s, ok := entry.(string)
		if !ok || s == "" {
			return nil
		}
		out = append(out, s)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// topologyTerms preserves the OR between terms and the AND within each term.
func topologyTerms(raw any, fields ...string) []string {
	var terms []string
	for _, item := range manifest.Slice(raw) {
		term := manifest.Map(item)
		var expressions []string
		for _, field := range fields {
			for _, expr := range manifest.Slice(term[field]) {
				requirement := manifest.Map(expr)
				key := manifest.String(requirement, "key")
				if key == "" {
					continue
				}
				operator := manifest.String(requirement, "operator")
				switch field {
				case "matchLabelExpressions":
					operator = "In"
				case "matchFields":
					key = "field " + key
				}
				display := key + " " + operator
				if values := storageStrings(requirement["values"]); len(values) > 0 {
					display += " [" + strings.Join(values, ", ") + "]"
				}
				expressions = append(expressions, display)
			}
		}
		slices.Sort(expressions)
		if len(expressions) == 0 {
			terms = append(terms, "(empty term)")
		} else {
			terms = append(terms, "("+strings.Join(slices.Compact(expressions), " AND ")+")")
		}
	}
	slices.Sort(terms)
	return slices.Compact(terms)
}

func classTopology(class map[string]any) []string {
	return topologyTerms(class["allowedTopologies"], "matchLabelExpressions")
}

func volumeTopology(pvSpec map[string]any) []string {
	return topologyTerms(manifest.At(pvSpec, "nodeAffinity", "required", "nodeSelectorTerms"), "matchExpressions", "matchFields")
}

func storageClassEvidence(class map[string]any) []string {
	var details []string
	if provisioner := manifest.String(class, "provisioner"); provisioner != "" {
		details = append(details, "provisioner "+provisioner)
	}
	if binding := storageBindingMode(class); binding != "" {
		if class["volumeBindingMode"] == nil {
			binding += " (Kubernetes default)"
		}
		details = append(details, "binding "+binding)
	}
	if topology := classTopology(class); len(topology) > 0 {
		details = append(details, "topology constrained by StorageClass allowed topologies "+strings.Join(topology, " OR "))
	}
	return details
}

func storageClassChanges(old, next map[string]any) []string {
	if old == nil || next == nil {
		return nil
	}
	var changes []string
	from, to := manifest.String(old, "provisioner"), manifest.String(next, "provisioner")
	if from != "" && to != "" && from != to {
		changes = append(changes, "StorageClass provisioner changed")
	}
	from, to = storageBindingMode(old), storageBindingMode(next)
	if from != "" && to != "" && from != to {
		changes = append(changes, "StorageClass volume binding mode changed")
	}
	if !slices.Equal(classTopology(old), classTopology(next)) {
		changes = append(changes, "StorageClass allowed topologies changed")
	}
	return changes
}

func storageClaimChanges(old, next map[string]any, current, target storageInventory) []string {
	if old == nil || next == nil {
		return nil
	}
	changes := storageClassChanges(current.classes[claimStorageClass(old)], target.classes[claimStorageClass(next)])
	a, b := storageStrings(manifest.At(old, "spec", "accessModes")), storageStrings(manifest.At(next, "spec", "accessModes"))
	if len(a) > 0 && len(b) > 0 && !slices.Equal(a, b) {
		changes = append(changes, "requested PVC access modes changed")
	}
	sourcePV := manifest.Map(current.volumes[claimVolumeName(old)]["spec"])
	targetPV := manifest.Map(target.volumes[claimVolumeName(next)]["spec"])
	if sourcePV != nil && targetPV != nil {
		a, b := storageStrings(sourcePV["accessModes"]), storageStrings(targetPV["accessModes"])
		if len(a) > 0 && len(b) > 0 && !slices.Equal(a, b) {
			changes = append(changes, "bound PV access modes changed")
		}
		from, to := manifest.String(manifest.Map(sourcePV["csi"]), "driver"), manifest.String(manifest.Map(targetPV["csi"]), "driver")
		if from != to && (from != "" || to != "") {
			changes = append(changes, "bound PV CSI driver declaration changed")
		}
		if !slices.Equal(volumeTopology(sourcePV), volumeTopology(targetPV)) {
			changes = append(changes, "bound PV node affinity changed")
		}
		if (sourcePV["local"] != nil || sourcePV["hostPath"] != nil) != (targetPV["local"] != nil || targetPV["hostPath"] != nil) {
			changes = append(changes, "bound PV node-local storage requirement changed")
		}
	}
	return changes
}

func unsupportedClaimAccessModes(pvc map[string]any, volumes map[string]map[string]any) []string {
	targetVolume := volumes[claimVolumeName(pvc)]
	supported := storageStrings(manifest.At(targetVolume, "spec", "accessModes"))
	if len(supported) == 0 {
		return nil
	}
	var missing []string
	for _, mode := range storageStrings(manifest.At(pvc, "spec", "accessModes")) {
		if !slices.Contains(supported, mode) {
			missing = append(missing, mode)
		}
	}
	return missing
}
