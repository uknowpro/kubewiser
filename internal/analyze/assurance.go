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
		if !ok || !workloads[item.Workload] || side[item.Workload][item.Protocol].Workload != "" ||
			!reasonableShutdownCounts(item) || !validTransportCounters(item) {
			return result, fmt.Errorf("invalid, duplicate or unmatched shutdown rehearsal")
		}
		if side[item.Workload] == nil {
			side[item.Workload] = make(map[string]ShutdownRehearsal)
		}
		side[item.Workload][item.Protocol] = item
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
		previous, proposed := shutdown["current"][id], shutdown["target"][id]
		if len(previous) == 0 && len(proposed) == 0 {
			continue
		}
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
		for _, protocol := range []string{"http", "sse", "websocket", "grpc"} {
			if previous[protocol].Workload != "" || proposed[protocol].Workload != "" {
				result.Matrix = append(result.Matrix, shutdownMatrixRow(id, protocol, previous[protocol], proposed[protocol],
					fmt.Sprintf("grace %v · preStop containers %d · readiness containers %d", grace, preStop, readiness)))
			}
		}
	}
	var removed []string
	for id := range shutdown["current"] {
		if !newWorkloads[id] {
			removed = append(removed, id)
		}
	}
	slices.Sort(removed)
	for _, id := range removed {
		for _, protocol := range []string{"http", "sse", "websocket", "grpc"} {
			if previous, ok := shutdown["current"][id][protocol]; ok {
				result.Matrix = append(result.Matrix, shutdownMatrixRow(id, protocol, previous, ShutdownRehearsal{}, "target workload evidence is unavailable"))
			}
		}
	}
	oldPVC := platformIndex(before, "PersistentVolumeClaim", "v1", ns)
	newPVC := platformIndex(after, "PersistentVolumeClaim", "v1", ns)
	oldClasses := storageInventory(before, "storage.k8s.io/v1", "StorageClass")
	newClasses := storageInventory(after, "storage.k8s.io/v1", "StorageClass")
	oldVolumes := storageInventory(before, "v1", "PersistentVolume")
	newVolumes := storageInventory(after, "v1", "PersistentVolume")
	mappings := map[string]string{}
	for _, m := range evidence.StorageClasses {
		if m.From == "" || m.To == "" || mappings[m.From] != "" || oldClasses[m.From] == nil || newClasses[m.To] == nil {
			return result, fmt.Errorf("invalid, duplicate or unmatched StorageClass mapping")
		}
		mappings[m.From] = m.To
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
		old, next := oldPVC[id], newPVC[id]
		a := storageSummary(old, oldClasses, oldVolumes)
		b := storageSummary(next, newClasses, newVolumes)
		status, finding := "review_required", "verify target CSI, access modes, topology and restore"
		from := manifest.String(manifest.Map(old["spec"]), "storageClassName")
		to := manifest.String(manifest.Map(next["spec"]), "storageClassName")
		if expected := mappings[from]; expected != "" && expected != to {
			status, finding = "action_required", "target claim differs from explicit StorageClass mapping"
		} else if old == nil || next == nil || newClasses[to] == nil {
			status, finding = "input_missing", "claim or target StorageClass evidence missing"
		}
		if r, ok := restore[id]; ok {
			restoreStatus, restoreFinding := restoreResult(r)
			if restoreStatus == "action_required" || status == "review_required" {
				status = restoreStatus
			}
			finding += " · " + restoreFinding
		}
		result.Matrix = append(result.Matrix, MatrixRow{Topic: "storage-portability", Resource: id, Current: a, Target: b, Status: status,
			Evidence: finding, Action: "Verify workload access and data recovery on the target platform"})
	}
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

func assuranceWorkloads(set manifest.Set) map[string]bool {
	found := map[string]bool{}
	for _, r := range set.Resources {
		if spec, _ := scan.PodSpec(r); spec != nil {
			found[r.ID()] = true
		}
	}
	return found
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
	evidence := fmt.Sprintf("endpoint %+d ms · exit %d ms · %d/%d requests completed · %d new after SIGTERM", endpoint.Sub(signal).Milliseconds(), exited.Sub(signal).Milliseconds(), s.Completed, s.InFlight, s.NewAfterSignal)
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

func storageInventory(set manifest.Set, api, kind string) map[string]map[string]any {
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
	name := manifest.String(spec, "storageClassName")
	sc := classes[name]
	pv := manifest.Map(pvs[manifest.String(spec, "volumeName")]["spec"])
	parts := []string{"class " + name, "provisioner " + manifest.String(sc, "provisioner"),
		"binding " + manifest.String(sc, "volumeBindingMode"), fmt.Sprintf("access modes %v", spec["accessModes"])}
	if len(manifest.Slice(sc["allowedTopologies"])) > 0 || pv["nodeAffinity"] != nil {
		parts = append(parts, "topology constrained")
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
	if r.Integrity == "failed" || r.DataAgeSeconds != nil && *r.DataAgeSeconds > r.RPOSeconds ||
		r.RecoverySeconds != nil && *r.RecoverySeconds > r.RTOSeconds {
		return "action_required", "supplied rehearsal missed recovery or integrity objective"
	}
	if r.DataAgeSeconds == nil || r.RecoverySeconds == nil || r.Integrity != "passed" {
		return "input_missing", "restore timing or integrity evidence incomplete"
	}
	return "baseline_met", "supplied rehearsal met RPO, RTO and integrity checks"
}
