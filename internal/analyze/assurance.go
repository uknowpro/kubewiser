package analyze

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/uknowpro/kubewiser/internal/manifest"
	"github.com/uknowpro/kubewiser/internal/scan"
)

type ShutdownRehearsal struct {
	Workload        string             `json:"workload"`
	Environment     string             `json:"environment"`
	Protocol        string             `json:"protocol"`
	SIGTERM         string             `json:"sigterm,omitempty"`
	EndpointRemoved string             `json:"endpoint_removed,omitempty"`
	ProcessExited   string             `json:"process_exited,omitempty"`
	InFlight        int                `json:"in_flight"`
	Completed       int                `json:"completed"`
	Failed          int                `json:"failed"`
	TimedOut        int                `json:"timed_out"`
	NewAfterSignal  int                `json:"new_after_signal"`
	SharedClock     bool               `json:"shared_clock"`
	Transport       *ShutdownTransport `json:"transport,omitempty"`
}

type ShutdownTransport struct {
	SSE       *SSEShutdownCounters       `json:"sse,omitempty"`
	WebSocket *WebSocketShutdownCounters `json:"websocket,omitempty"`
	GRPC      *GRPCShutdownCounters      `json:"grpc,omitempty"`
}

type SSEShutdownCounters struct {
	FinalEventStreams *int `json:"final_event_streams"`
	EventGapStreams   *int `json:"event_gap_streams"`
}

type WebSocketShutdownCounters struct {
	CloseHandshakes     *int `json:"close_handshakes"`
	AbnormalDisconnects *int `json:"abnormal_disconnects"`
}

type GRPCShutdownCounters struct {
	TerminalStatuses *int `json:"terminal_statuses"`
	TransportResets  *int `json:"transport_resets"`
}

type RestoreRehearsal struct {
	PVC             string `json:"pvc"`
	RPOSeconds      int    `json:"rpo_seconds"`
	RTOSeconds      int    `json:"rto_seconds"`
	DataAgeSeconds  *int   `json:"data_age_seconds"`
	RecoverySeconds *int   `json:"recovery_seconds"`
	Integrity       string `json:"integrity"`
}

type StorageClassMapping struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type AssuranceEvidence struct {
	Shutdown       []ShutdownRehearsal   `json:"shutdown,omitempty"`
	Restore        []RestoreRehearsal    `json:"restore,omitempty"`
	StorageClasses []StorageClassMapping `json:"storage_classes,omitempty"`
}

type AssuranceReview struct {
	Matrix    []MatrixRow `json:"matrix"`
	Unchecked []string    `json:"unchecked"`
}

func ReviewAssurance(ctx context.Context, before, after manifest.Set, ns string, evidence AssuranceEvidence) (AssuranceReview, error) {
	result := AssuranceReview{Matrix: []MatrixRow{}, Unchecked: []string{
		"Shutdown timings and restore objectives are evaluated only for supplied staging observations.",
		"Storage portability comparison uses declared claims, volumes and StorageClasses; it does not transfer data or provision storage.",
	}}
	oldWorkloads, newWorkloads := assuranceWorkloads(before), assuranceWorkloads(after)
	shutdown := map[string]map[string]map[string]ShutdownRehearsal{"current": {}, "target": {}}
	for _, item := range evidence.Shutdown {
		side, ok := shutdown[item.Environment]
		workloads := oldWorkloads
		if item.Environment == "target" {
			workloads = newWorkloads
		}
		if !ok || workloads[item.Workload].Object == nil || side[item.Workload][item.Protocol].Workload != "" ||
			!reasonableShutdownCounts(item) || !validTransportCounters(item) {
			return result, fmt.Errorf("invalid, duplicate or unmatched shutdown rehearsal")
		}
		if side[item.Workload] == nil {
			side[item.Workload] = make(map[string]ShutdownRehearsal)
		}
		side[item.Workload][item.Protocol] = item
	}
	var oldDrain, newDrain map[string][]MatrixRow
	if len(evidence.Shutdown) > 0 {
		oldDrain = workloadDrainIndex(before, ns)
		newDrain = workloadDrainIndex(after, ns)
	}
	for _, r := range after.Resources {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		id := r.ID()
		if newWorkloads[id].Object == nil {
			continue
		}
		previous, proposed := shutdown["current"][id], shutdown["target"][id]
		if len(previous) == 0 && len(proposed) == 0 {
			continue
		}
		details := "current declarations: " + shutdownWorkloadContext(oldWorkloads[id], oldDrain[id]) +
			" · target declarations: " + shutdownWorkloadContext(r, newDrain[id])
		for _, protocol := range []string{"http", "sse", "websocket", "grpc"} {
			if previous[protocol].Workload != "" || proposed[protocol].Workload != "" {
				result.Matrix = append(result.Matrix, shutdownMatrixRow(id, protocol, previous[protocol], proposed[protocol], details))
			}
		}
	}
	var removed []string
	for id := range shutdown["current"] {
		if newWorkloads[id].Object == nil {
			removed = append(removed, id)
		}
	}
	slices.Sort(removed)
	for _, id := range removed {
		for _, protocol := range []string{"http", "sse", "websocket", "grpc"} {
			if previous, ok := shutdown["current"][id][protocol]; ok {
				details := "current declarations: " + shutdownWorkloadContext(oldWorkloads[id], oldDrain[id]) + " · target workload evidence is unavailable"
				result.Matrix = append(result.Matrix, shutdownMatrixRow(id, protocol, previous, ShutdownRehearsal{}, details))
			}
		}
	}
	oldPVC := platformIndex(before, "PersistentVolumeClaim", "v1", ns)
	newPVC := platformIndex(after, "PersistentVolumeClaim", "v1", ns)
	oldClasses := clusterResourceIndex(before, "storage.k8s.io/v1", "StorageClass")
	newClasses := clusterResourceIndex(after, "storage.k8s.io/v1", "StorageClass")
	oldVolumes := clusterResourceIndex(before, "v1", "PersistentVolume")
	newVolumes := clusterResourceIndex(after, "v1", "PersistentVolume")
	currentStorage := storageInventory{claims: oldPVC, classes: oldClasses, volumes: oldVolumes}
	targetStorage := storageInventory{claims: newPVC, classes: newClasses, volumes: newVolumes}
	mappings := map[string]string{}
	for _, m := range evidence.StorageClasses {
		if m.From == "" || m.To == "" {
			return result, fmt.Errorf("StorageClass mapping requires source and target names")
		}
		if mappings[m.From] != "" {
			return result, fmt.Errorf("duplicate StorageClass mapping for %q", m.From)
		}
		mappings[m.From] = m.To
		currentClass, targetClass := oldClasses[m.From], newClasses[m.To]
		row := MatrixRow{Topic: "storage-class-mapping", Resource: m.From,
			Current: strings.Join(append([]string{m.From}, storageClassEvidence(currentClass)...), " · "),
			Target:  strings.Join(append([]string{m.To}, storageClassEvidence(targetClass)...), " · "), Status: "review_required",
			Evidence: "explicit StorageClass mapping and supplied class declarations", Action: "Verify provisioner, binding mode and restore on the target platform"}
		if changes := storageClassChanges(currentClass, targetClass); len(changes) > 0 {
			row.Evidence += " · " + strings.Join(changes, " · ")
		}
		for _, issue := range []string{mappingResourceIssue(oldClasses, m.From, "source StorageClass"), mappingResourceIssue(newClasses, m.To, "target StorageClass")} {
			if issue != "" {
				row.Status = "input_missing"
				row.Evidence += " · " + issue
			}
		}
		result.Matrix = append(result.Matrix, row)
	}
	restore := map[string]RestoreRehearsal{}
	for _, r := range evidence.Restore {
		if newPVC[r.PVC] == nil || restore[r.PVC].PVC != "" || !validObjective(r.RPOSeconds, r.DataAgeSeconds) ||
			!validObjective(r.RTOSeconds, r.RecoverySeconds) || !slices.Contains([]string{"passed", "failed", "unknown"}, r.Integrity) {
			return result, fmt.Errorf("invalid, duplicate or unmatched restore rehearsal")
		}
		restore[r.PVC] = r
	}
	for _, id := range sortedPlatformIDs(oldPVC, newPVC) {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		old, next := oldPVC[id], newPVC[id]
		a := storageSummary(old, oldClasses, oldVolumes)
		b := storageSummary(next, newClasses, newVolumes)
		status, finding := "review_required", "verify target CSI, access modes, topology and restore"
		from, to := claimStorageClass(old), claimStorageClass(next)
		if expected := mappings[from]; expected != "" && expected != to {
			status, finding = "action_required", "target claim differs from explicit StorageClass mapping"
		} else if claimVolumeConflict(id, old, oldVolumes) || claimVolumeConflict(id, next, newVolumes) {
			status, finding = "action_required", "supplied PersistentVolume claimRef conflicts with its referenced PVC"
		} else if missing := unsupportedClaimAccessModes(next, newVolumes); len(missing) > 0 {
			status, finding = "action_required", "target PV lacks requested access modes "+strings.Join(missing, ", ")
		} else if old == nil || next == nil || from != "" && oldClasses[from] == nil ||
			to != "" && newClasses[to] == nil || to == "" && claimVolumeName(next) == "" {
			status, finding = "input_missing", "claim or StorageClass evidence missing or ambiguous"
		} else if claimVolumeMissing(old, oldVolumes) {
			status, finding = "input_missing", "current bound PersistentVolume evidence missing or ambiguous"
		} else if claimVolumeMissing(next, newVolumes) {
			status, finding = "input_missing", "target bound PersistentVolume evidence missing or ambiguous"
		}
		changes := storageClaimChanges(old, next, currentStorage, targetStorage)
		if len(changes) > 0 {
			finding += " · " + strings.Join(changes, " · ")
		}
		if r, ok := restore[id]; ok {
			restoreStatus, restoreFinding := restoreResult(r)
			if restoreStatus == "action_required" || status == "review_required" &&
				(restoreStatus != "baseline_met" || len(changes) == 0) {
				status = restoreStatus
			}
			finding += " · " + restoreFinding
		}
		result.Matrix = append(result.Matrix, MatrixRow{Topic: "storage-portability", Resource: id, Current: a, Target: b, Status: status,
			Evidence: finding, Action: "Verify workload access and data recovery on the target platform"})
	}
	statefulRows, err := statefulStorageRows(ctx, before, after, ns, currentStorage, targetStorage, mappings)
	if err != nil {
		return result, err
	}
	result.Matrix = append(result.Matrix, statefulRows...)
	for _, r := range after.Resources {
		spec, _ := scan.PodSpec(r)
		if spec == nil {
			continue
		}
		for _, raw := range manifest.Slice(spec["volumes"]) {
			vol := manifest.Map(raw)
			if claim := manifest.String(manifest.Map(vol["persistentVolumeClaim"]), "claimName"); claim != "" {
				id := resourceNamespace(r, ns) + "/" + claim
				status := "review_required"
				if newPVC[id] == nil {
					status = "input_missing"
				}
				result.Matrix = append(result.Matrix, MatrixRow{Topic: "storage-portability", Resource: r.ID(), Target: id, Status: status, Evidence: "declared Pod-to-PVC reference", Action: "Confirm target claim binding"})
			}
		}
	}
	return result, nil
}

func assuranceWorkloads(set manifest.Set) map[string]manifest.Resource {
	found := map[string]manifest.Resource{}
	for _, r := range set.Resources {
		if spec, _ := scan.PodSpec(r); spec != nil {
			found[r.ID()] = r
		}
	}
	return found
}

func shutdownWorkloadContext(r manifest.Resource, drain []MatrixRow) string {
	if r.Object == nil {
		return "workload unavailable"
	}
	spec, _ := scan.PodSpec(r)
	grace := spec["terminationGracePeriodSeconds"]
	if grace == nil {
		grace = "unspecified"
	}
	preStop, readiness := 0, 0
	for _, raw := range manifest.Slice(spec["containers"]) {
		c := manifest.Map(raw)
		if manifest.At(c, "lifecycle", "preStop") != nil {
			preStop++
		}
		if c["readinessProbe"] != nil {
			readiness++
		}
	}
	details := fmt.Sprintf("grace %v · preStop containers %d · readiness containers %d", grace, preStop, readiness)
	for _, row := range drain[:min(len(drain), 5)] {
		details += " · " + row.Resource + ": " + row.Current
	}
	if len(drain) > 5 {
		details += fmt.Sprintf(" · %d additional drain/PDB findings", len(drain)-5)
	}
	return details
}

func reasonableShutdownCounts(s ShutdownRehearsal) bool {
	return s.InFlight >= 0 && s.InFlight <= 1000000000 && s.Completed >= 0 && s.Completed <= s.InFlight && s.Failed >= 0 &&
		s.Failed <= s.InFlight-s.Completed && s.TimedOut >= 0 && s.TimedOut <= s.InFlight-s.Completed-s.Failed && s.NewAfterSignal >= 0
}

func shutdownMatrixRow(id, protocol string, previous, proposed ShutdownRehearsal, details string) MatrixRow {
	oldStatus, oldEvidence := shutdownResult(previous)
	newStatus, newEvidence := shutdownResult(proposed)
	if protocol != "http" {
		id += " (" + protocol + ")"
	}
	return MatrixRow{Topic: "shutdown", Resource: id, Current: oldStatus, Target: newStatus, Status: newStatus,
		Evidence: fmt.Sprintf("%s → %s · %s", oldEvidence, newEvidence, details),
		Action:   "Confirm protocol behavior during target rollout and correlate with the drain/PDB rows"}
}

func validTransportCounters(s ShutdownRehearsal) bool {
	switch s.Protocol {
	case "http":
		return s.Transport == nil
	case "sse", "websocket", "grpc":
	default:
		return false
	}
	if s.Transport == nil {
		return true
	}
	transport := s.Transport
	switch s.Protocol {
	case "sse":
		if transport.WebSocket != nil || transport.GRPC != nil {
			return false
		}
	case "websocket":
		if transport.SSE != nil || transport.GRPC != nil {
			return false
		}
	case "grpc":
		if transport.SSE != nil || transport.WebSocket != nil {
			return false
		}
	}
	_, _, completed, abnormal := transportCounters(s)
	if completed != nil && (*completed < 0 || *completed > s.InFlight) ||
		abnormal != nil && (*abnormal < 0 || *abnormal > s.InFlight) {
		return false
	}
	return s.Protocol == "sse" || completed == nil || abnormal == nil || *completed <= s.InFlight-*abnormal
}

func transportCounters(s ShutdownRehearsal) (string, string, *int, *int) {
	if s.Transport != nil {
		switch s.Protocol {
		case "sse":
			if x := s.Transport.SSE; x != nil {
				return "streams receiving final expected event", "streams with event gaps", x.FinalEventStreams, x.EventGapStreams
			}
		case "websocket":
			if x := s.Transport.WebSocket; x != nil {
				return "completed close handshakes", "abnormal disconnects", x.CloseHandshakes, x.AbnormalDisconnects
			}
		case "grpc":
			if x := s.Transport.GRPC; x != nil {
				return "terminal statuses received", "transport resets before status", x.TerminalStatuses, x.TransportResets
			}
		}
	}
	return "", "", nil, nil
}

func shutdownResult(s ShutdownRehearsal) (string, string) {
	signal, e1 := time.Parse(time.RFC3339Nano, s.SIGTERM)
	endpoint, e2 := time.Parse(time.RFC3339Nano, s.EndpointRemoved)
	exited, e3 := time.Parse(time.RFC3339Nano, s.ProcessExited)
	if !s.SharedClock || e1 != nil || e2 != nil || e3 != nil || exited.Before(signal) {
		return "input_missing", "comparable timestamp evidence unavailable"
	}
	evidence := fmt.Sprintf("endpoint %+d ms · exit %d ms · %d/%d requests completed · %d failed · %d timed out · %d new after SIGTERM",
		endpoint.Sub(signal).Milliseconds(), exited.Sub(signal).Milliseconds(), s.Completed, s.InFlight, s.Failed, s.TimedOut, s.NewAfterSignal)
	completedName, abnormalName, completed, abnormal := transportCounters(s)
	if completed != nil {
		evidence += fmt.Sprintf(" · %d %s", *completed, completedName)
	}
	if abnormal != nil {
		evidence += fmt.Sprintf(" · %d %s", *abnormal, abnormalName)
	}
	if s.Failed > 0 || s.TimedOut > 0 || s.NewAfterSignal > 0 || abnormal != nil && *abnormal > 0 {
		return "action_required", evidence
	}
	if s.Protocol != "http" && (completed == nil || abnormal == nil) {
		return "input_missing", evidence + " · protocol counters unavailable"
	}
	if s.InFlight == 0 || s.Completed != s.InFlight || completed != nil && *completed != s.InFlight {
		return "review_required", evidence
	}
	return "baseline_met", evidence
}

func clusterResourceIndex(set manifest.Set, api, kind string) map[string]map[string]any {
	index := map[string]map[string]any{}
	for _, r := range set.Resources {
		if manifest.String(r.Object, "apiVersion") == api && manifest.String(r.Object, "kind") == kind {
			name := manifest.String(manifest.Map(r.Object["metadata"]), "name")
			if _, exists := index[name]; exists {
				index[name] = nil
			} else if name != "" {
				index[name] = r.Object
			}
		}
	}
	return index
}

func storageSummary(pvc map[string]any, classes, pvs map[string]map[string]any) string {
	if pvc == nil {
		return "claim missing or ambiguous"
	}
	spec := manifest.Map(pvc["spec"])
	name := claimStorageClass(pvc)
	sc := classes[name]
	pvName := claimVolumeName(pvc)
	pv := manifest.Map(pvs[pvName]["spec"])
	parts := []string{"requested access modes unavailable"}
	if modes := storageStrings(spec["accessModes"]); len(modes) != 0 {
		parts[0] = "requested access modes [" + strings.Join(modes, ", ") + "]"
	}
	if name != "" {
		parts = append(parts, "class "+name)
	}
	parts = append(parts, storageClassEvidence(sc)...)
	if pvName != "" {
		parts = append(parts, "volume "+pvName)
	}
	if modes := storageStrings(pv["accessModes"]); len(modes) > 0 {
		parts = append(parts, "PV access modes ["+strings.Join(modes, ", ")+"]")
	}
	if topology := volumeTopology(pv); len(topology) > 0 {
		parts = append(parts, "topology constrained by PV node affinity "+strings.Join(topology, " OR "))
	}
	if pv["local"] != nil || pv["hostPath"] != nil {
		parts = append(parts, "node-local volume")
	}
	if driver := manifest.String(manifest.Map(pv["csi"]), "driver"); driver != "" {
		parts = append(parts, "CSI "+driver)
	}
	return strings.Join(parts, " · ")
}

func validObjective(limit int, actual *int) bool {
	return limit >= 0 && (actual == nil || *actual >= 0)
}

func restoreResult(r RestoreRehearsal) (string, string) {
	details := fmt.Sprintf("RPO %ds · RTO %ds · integrity %s", r.RPOSeconds, r.RTOSeconds, r.Integrity)
	if r.DataAgeSeconds != nil {
		details += fmt.Sprintf(" · data age %ds", *r.DataAgeSeconds)
	}
	if r.RecoverySeconds != nil {
		details += fmt.Sprintf(" · recovery %ds", *r.RecoverySeconds)
	}
	var failures, missing []string
	switch {
	case r.DataAgeSeconds == nil:
		missing = append(missing, "measured data age unavailable")
	case *r.DataAgeSeconds > r.RPOSeconds:
		failures = append(failures, "RPO exceeded")
	}
	switch {
	case r.RecoverySeconds == nil:
		missing = append(missing, "measured recovery duration unavailable")
	case *r.RecoverySeconds > r.RTOSeconds:
		failures = append(failures, "RTO exceeded")
	}
	switch r.Integrity {
	case "failed":
		failures = append(failures, "integrity check failed")
	case "unknown":
		missing = append(missing, "integrity result unavailable")
	}
	if len(failures) > 0 {
		return "action_required", strings.Join(append(append(failures, missing...), details), " · ")
	}
	if len(missing) > 0 {
		return "input_missing", strings.Join(append(missing, details), " · ")
	}
	return "baseline_met", "supplied rehearsal met RPO, RTO and integrity checks · " + details
}
