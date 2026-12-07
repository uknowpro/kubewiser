package analyze

import (
	"fmt"
	"slices"

	"github.com/uknowpro/kubewiser/internal/manifest"
)

type sccAssessment struct {
	conflicts []string
	missing   []string
}

func reviewSCC(spec, policy map[string]any) sccAssessment {
	var result sccAssessment
	for _, f := range [][2]string{{"hostNetwork", "allowHostNetwork"}, {"hostIPC", "allowHostIPC"}, {"hostPID", "allowHostPID"}} {
		if spec[f[0]] == true && policy[f[1]] != true {
			result.conflicts = append(result.conflicts, f[0]+" prohibited by supplied SCC")
		}
	}
	podSecurity := manifest.Map(spec["securityContext"])
	result.reviewGroups("fsGroup", []any{podSecurity["fsGroup"]}, manifest.Map(policy["fsGroup"]))
	result.reviewGroups("supplementalGroups", manifest.Slice(podSecurity["supplementalGroups"]), manifest.Map(policy["supplementalGroups"]))
	allowed := manifest.Slice(policy["allowedCapabilities"])
	defaults := manifest.Slice(policy["defaultAddCapabilities"])
	for _, kind := range []string{"containers", "initContainers", "ephemeralContainers"} {
		for _, raw := range manifest.Slice(spec[kind]) {
			container := manifest.Map(raw)
			sc := manifest.Map(container["securityContext"])
			if sc["privileged"] == true && policy["allowPrivilegedContainer"] != true {
				result.conflicts = append(result.conflicts, "privileged container prohibited by supplied SCC")
			}
			declaredUID := sc["runAsUser"]
			if declaredUID == nil {
				declaredUID = podSecurity["runAsUser"]
			}
			result.reviewUID(declaredUID, manifest.Map(policy["runAsUser"]))
			for _, rawCap := range manifest.Slice(manifest.At(sc, "capabilities", "add")) {
				if capName, ok := rawCap.(string); ok && !slices.Contains(allowed, any("*")) &&
					!slices.Contains(allowed, any(capName)) && !slices.Contains(defaults, any(capName)) {
					result.conflicts = append(result.conflicts, "added capability "+capName+" outside supplied SCC allow list")
				}
			}
		}
	}
	result.reviewVolumes(manifest.Slice(spec["volumes"]), policy)
	slices.Sort(result.conflicts)
	slices.Sort(result.missing)
	result.conflicts = slices.Compact(result.conflicts)
	result.missing = slices.Compact(result.missing)
	return result
}

func sccID(value any) (int64, bool) {
	number, ok := value.(float64)
	if !ok || number < 0 || number > (1<<53)-1 || float64(int64(number)) != number {
		return 0, false
	}
	return int64(number), true
}

func (a *sccAssessment) reviewUID(declared any, strategy map[string]any) {
	if declared == nil {
		return
	}
	uid, ok := sccID(declared)
	if !ok {
		a.missing = append(a.missing, "runAsUser is not an exact nonnegative integer in the supplied manifest")
		return
	}
	switch manifest.String(strategy, "type") {
	case "MustRunAsNonRoot":
		if uid == 0 {
			a.conflicts = append(a.conflicts, "explicit root UID conflicts with supplied SCC")
		}
	case "MustRunAs":
		if required, ok := sccID(strategy["uid"]); !ok {
			a.missing = append(a.missing, "explicit SCC UID unavailable")
		} else if uid != required {
			a.conflicts = append(a.conflicts, fmt.Sprintf("runAsUser %d differs from required SCC UID %d", uid, required))
		}
	case "MustRunAsRange":
		min, minOK := sccID(strategy["uidRangeMin"])
		max, maxOK := sccID(strategy["uidRangeMax"])
		if !minOK || !maxOK || min > max {
			a.missing = append(a.missing, "SCC UID range unavailable or invalid; verify target namespace allocation")
		} else if uid < min || uid > max {
			a.conflicts = append(a.conflicts, "explicit UID is outside supplied SCC range")
		}
	}
}

func (a *sccAssessment) reviewGroups(field string, declared []any, strategy map[string]any) {
	if manifest.String(strategy, "type") != "MustRunAs" {
		return
	}
	var ranges [][2]int64
	for _, raw := range manifest.Slice(strategy["ranges"]) {
		bounds := manifest.Map(raw)
		min, minOK := sccID(bounds["min"])
		max, maxOK := sccID(bounds["max"])
		if bounds == nil || !minOK && bounds["min"] != nil || !maxOK && bounds["max"] != nil || min > max {
			a.missing = append(a.missing, field+" SCC ranges are invalid")
			return
		}
		ranges = append(ranges, [2]int64{min, max})
	}
	if len(ranges) == 0 {
		a.missing = append(a.missing, field+" SCC ranges unavailable; verify target namespace allocation")
		return
	}
	for _, value := range declared {
		if value == nil {
			continue
		}
		group, ok := sccID(value)
		if !ok {
			a.missing = append(a.missing, field+" contains an invalid group ID")
			continue
		}
		if !slices.ContainsFunc(ranges, func(r [2]int64) bool { return r[0] <= group && group <= r[1] }) {
			a.conflicts = append(a.conflicts, fmt.Sprintf("%s %d is outside supplied SCC ranges", field, group))
		}
	}
}

func (a *sccAssessment) reviewVolumes(volumes []any, policy map[string]any) {
	allowed, listPresent := policy["volumes"].([]any)
	for _, raw := range volumes {
		volume := manifest.Map(raw)
		name := manifest.String(volume, "name")
		var kinds []string
		for kind, value := range volume {
			if kind != "name" && value != nil {
				kinds = append(kinds, kind)
			}
		}
		if len(kinds) != 1 {
			a.missing = append(a.missing, fmt.Sprintf("volume %q has no unambiguous volume source", name))
			continue
		}
		kind := kinds[0]
		switch {
		case kind == "hostPath":
			if policy["allowHostDirVolumePlugin"] != true {
				a.conflicts = append(a.conflicts, fmt.Sprintf("hostPath volume %q prohibited by supplied SCC", name))
			}
		case !listPresent:
			a.missing = append(a.missing, "SCC volume allow list unavailable")
		case slices.Contains(allowed, any("*")) || slices.Contains(allowed, any(kind)):
		case kind == "projected" && slices.Contains(allowed, any("secret")):
			a.missing = append(a.missing, fmt.Sprintf("projected volume %q requires service-account projection verification", name))
		default:
			a.conflicts = append(a.conflicts, fmt.Sprintf("%s volume %q outside supplied SCC allow list", kind, name))
		}
	}
}
