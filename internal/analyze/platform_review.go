package analyze

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/uknowpro/kubewiser/internal/manifest"
	"github.com/uknowpro/kubewiser/internal/scan"
)

type PlatformEnvironment struct {
	Distribution string `json:"distribution"`
	Version      string `json:"version"`
}

type RouteMapping struct {
	Route         string `json:"route"`
	TargetService string `json:"target_service"`
}

type SCCReviewBinding struct {
	Workload string `json:"workload"`
	SCC      string `json:"scc"`
}

type PlatformEvidence struct {
	Current     PlatformEnvironment `json:"current"`
	Target      PlatformEnvironment `json:"target"`
	Routes      []RouteMapping      `json:"route_mappings,omitempty"`
	SCCBindings []SCCReviewBinding  `json:"scc_bindings,omitempty"`
}

type PlatformReview struct {
	Current   PlatformEnvironment `json:"current"`
	Target    PlatformEnvironment `json:"target"`
	Matrix    []MatrixRow         `json:"matrix"`
	Unchecked []string            `json:"unchecked"`
}

func ReviewPlatform(ctx context.Context, before, after manifest.Set, ns string, evidence PlatformEvidence) (PlatformReview, error) {
	result := PlatformReview{Current: evidence.Current, Target: evidence.Target, Matrix: []MatrixRow{}, Unchecked: []string{
		"Route review links supplied Services and TLS configuration; ingress controller behavior and routing require target evidence.",
		"SCC review evaluates the explicitly named candidate's selected fields. Service-account authorization, admission mutations and SCC selection are outside static coverage.",
	}}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	for _, item := range []PlatformEnvironment{evidence.Current, evidence.Target} {
		if !slices.Contains([]string{"kubernetes", "openshift", "aks", "eks", "gke"}, item.Distribution) || item.Version == "" {
			return result, fmt.Errorf("platform review requires a supported distribution and version for each side")
		}
	}
	oldRoutes := platformIndex(before, "Route", "route.openshift.io/v1", ns)
	newRoutes := platformIndex(after, "Route", "route.openshift.io/v1", ns)
	currentServices := platformIndex(before, "Service", "v1", ns)
	targetServices := platformIndex(after, "Service", "v1", ns)
	mapping := map[string]string{}
	for _, m := range evidence.Routes {
		if !validNamespacedRef(m.Route) || !validNamespacedRef(m.TargetService) || mapping[m.Route] != "" || oldRoutes[m.Route] == nil {
			return result, fmt.Errorf("invalid, duplicate or unmatched Route mapping")
		}
		mapping[m.Route] = m.TargetService
	}
	for _, route := range sortedPlatformIDs(oldRoutes, newRoutes) {
		old, next := oldRoutes[route], newRoutes[route]
		oldState := routeState(old, route, currentServices, "")
		newState := routeState(next, route, targetServices, mapping[route])
		result.Matrix = append(result.Matrix, MatrixRow{Topic: "openshift-route", Resource: route, Current: oldState, Target: newState, Status: "review_required",
			Evidence: "declared service references and TLS termination", Action: "Verify target routing, backend port, TLS termination and service reachability"})
	}
	bindings := map[string]string{}
	for _, binding := range evidence.SCCBindings {
		if binding.Workload == "" || binding.SCC == "" || bindings[binding.Workload] != "" {
			return result, fmt.Errorf("invalid or duplicate SCC review binding")
		}
		bindings[binding.Workload] = binding.SCC
	}
	sccs := platformIndex(after, "SecurityContextConstraints", "security.openshift.io/v1", ns)
	workloadCounts := map[string]int{}
	for _, r := range after.Resources {
		if spec, _ := scan.PodSpec(r); spec != nil {
			workloadCounts[r.ID()]++
		}
	}
	for _, r := range after.Resources {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		spec, _ := scan.PodSpec(r)
		if spec == nil {
			continue
		}
		id := r.ID()
		sccName, exists := bindings[id]
		if !exists {
			continue
		}
		if workloadCounts[id] != 1 {
			return result, fmt.Errorf("ambiguous SCC workload identity")
		}
		delete(bindings, id)
		row := MatrixRow{Topic: "openshift-scc", Resource: id, Current: "supplied workload security context", Target: sccName, Status: "review_required",
			Evidence: "selected declared constraints", Action: "Verify service-account access, generated defaults and target admission"}
		if scc := sccs[sccName]; scc == nil {
			row.Status, row.Evidence = "input_missing", "named SCC unavailable or ambiguous"
		} else if conflicts := sccConflicts(spec, scc); len(conflicts) > 0 {
			row.Status, row.Evidence = "action_required", strings.Join(conflicts, " · ")
		}
		result.Matrix = append(result.Matrix, row)
	}
	if len(bindings) > 0 {
		return result, fmt.Errorf("SCC binding references an unavailable workload")
	}
	for _, r := range after.Resources {
		if manifest.String(r.Object, "apiVersion") != "v1" || manifest.String(r.Object, "kind") != "Namespace" {
			continue
		}
		m := manifest.Map(r.Object["metadata"])
		if level := manifest.String(manifest.Map(m["labels"]), "pod-security.kubernetes.io/enforce"); level != "" {
			result.Matrix = append(result.Matrix, MatrixRow{Topic: "pod-security-admission", Resource: manifest.String(m, "name"), Target: level, Status: "review_required",
				Evidence: "target namespace enforce label", Action: "Verify target admission against the applicable Pod Security Standard version"})
		}
	}
	return result, nil
}

func platformIndex(set manifest.Set, kind, api, fallback string) map[string]map[string]any {
	items := map[string]map[string]any{}
	for _, r := range set.Resources {
		if manifest.String(r.Object, "kind") != kind || manifest.String(r.Object, "apiVersion") != api {
			continue
		}
		name := manifest.String(manifest.Map(r.Object["metadata"]), "name")
		if name == "" {
			continue
		}
		if kind != "SecurityContextConstraints" {
			name = resourceNamespace(r, fallback) + "/" + name
		}
		if _, exists := items[name]; exists {
			items[name] = nil
		} else {
			items[name] = r.Object
		}
	}
	return items
}

func sortedPlatformIDs(indexes ...map[string]map[string]any) []string {
	unique := map[string]bool{}
	for _, index := range indexes {
		for k := range index {
			unique[k] = true
		}
	}
	keys := make([]string, 0, len(unique))
	for k := range unique {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func validNamespacedRef(s string) bool {
	ns, name, ok := strings.Cut(s, "/")
	return ok && ns != "" && name != "" && !strings.Contains(name, "/")
}

func routeState(route map[string]any, id string, services map[string]map[string]any, mapped string) string {
	if route == nil {
		if mapped != "" {
			if services[mapped] == nil {
				return "mapped Service missing or ambiguous"
			}
			return "mapped Service " + mapped + " · target ingress and TLS require verification"
		}
		return "no matching Route supplied"
	}
	ns, _, _ := strings.Cut(id, "/")
	spec := manifest.Map(route["spec"])
	to := manifest.Map(spec["to"])
	target := ns + "/" + manifest.String(to, "name")
	if kind := manifest.String(to, "kind"); kind != "" && kind != "Service" {
		return "unsupported Route backend kind"
	}
	tls := manifest.String(manifest.Map(spec["tls"]), "termination")
	if tls == "" {
		tls = "undeclared"
	}
	port := manifest.Map(spec["port"])["targetPort"]
	state := fmt.Sprintf("%s · port %v · TLS %s", target, port, tls)
	if services[target] == nil {
		state += " · Service missing or ambiguous"
	} else if len(manifest.Slice(spec["alternateBackends"])) > 0 {
		state += " · alternate backends require review"
	}
	return state
}

func sccConflicts(spec, policy map[string]any) []string {
	var issues []string
	for _, f := range [][2]string{{"hostNetwork", "allowHostNetwork"}, {"hostIPC", "allowHostIPC"}, {"hostPID", "allowHostPID"}} {
		if spec[f[0]] == true && policy[f[1]] != true {
			issues = append(issues, f[0]+" prohibited by supplied SCC")
		}
	}
	sccUID := manifest.Map(policy["runAsUser"])
	for _, group := range []string{"containers", "initContainers", "ephemeralContainers"} {
		for _, raw := range manifest.Slice(spec[group]) {
			c := manifest.Map(raw)
			sc := manifest.Map(c["securityContext"])
			if sc["privileged"] == true && policy["allowPrivilegedContainer"] != true {
				issues = append(issues, "privileged container prohibited by supplied SCC")
			}
			uid, ok := sc["runAsUser"].(float64)
			if !ok {
				uid, ok = manifest.At(spec, "securityContext", "runAsUser").(float64)
			}
			if ok {
				switch manifest.String(sccUID, "type") {
				case "MustRunAsNonRoot":
					if uid == 0 {
						issues = append(issues, "explicit root UID conflicts with supplied SCC")
					}
				case "MustRunAsRange":
					min, minOK := sccUID["uidRangeMin"].(float64)
					max, maxOK := sccUID["uidRangeMax"].(float64)
					if minOK && maxOK && (uid < min || uid > max) {
						issues = append(issues, "explicit UID is outside supplied SCC range")
					}
				}
			}
			for _, rawCap := range manifest.Slice(manifest.At(sc, "capabilities", "add")) {
				capability, ok := rawCap.(string)
				if !ok {
					continue
				}
				allowed := manifest.Slice(policy["allowedCapabilities"])
				defaults := manifest.Slice(policy["defaultAddCapabilities"])
				if !slices.Contains(allowed, any("*")) && !slices.Contains(allowed, any(capability)) && !slices.Contains(defaults, any(capability)) {
					issues = append(issues, "added capability outside supplied SCC allow list")
				}
			}
		}
	}
	for _, raw := range manifest.Slice(spec["volumes"]) {
		volume := manifest.Map(raw)
		if volume["hostPath"] != nil && policy["allowHostDirVolumePlugin"] != true {
			issues = append(issues, "hostPath prohibited by supplied SCC")
		}
	}
	slices.Sort(issues)
	return slices.Compact(issues)
}
