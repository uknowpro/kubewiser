package analyze

import (
	"context"
	"strings"
	"testing"
)

func TestStorageClassMappingReportsAmbiguityAndClaimConflict(t *testing.T) {
	const claim = "apiVersion: v1\nkind: PersistentVolumeClaim\nmetadata: {namespace: app, name: data}\nspec: {storageClassName: fast}\n---\n"
	const storage = "apiVersion: storage.k8s.io/v1\nkind: StorageClass\nmetadata: {name: fast}\nprovisioner: csi.example\n"
	before := decode(t, claim+storage)
	after := decode(t, strings.ReplaceAll(claim, "fast", "other")+strings.ReplaceAll(storage+"---\n"+storage, "fast", "mapped"))
	result, err := ReviewAssurance(context.Background(), before, after, "app", AssuranceEvidence{
		StorageClasses: []StorageClassMapping{{"fast", "mapped"}},
	})
	if err != nil || len(result.Matrix) != 2 {
		t.Fatalf("storage mapping review: %+v, %v", result, err)
	}
	mapping, claimRow := result.Matrix[0], result.Matrix[1]
	if mapping.Topic != "storage-class-mapping" || mapping.Status != "input_missing" || !strings.Contains(mapping.Evidence, "target StorageClass mapped has duplicate declarations") ||
		claimRow.Topic != "storage-portability" || claimRow.Status != "action_required" || !strings.Contains(claimRow.Evidence, "differs from explicit StorageClass mapping") {
		t.Fatalf("expected both ambiguous mapping and conflicting claim: %+v %+v", mapping, claimRow)
	}
}

func TestRestoreResultNamesFailedAndUnavailableEvidence(t *testing.T) {
	age, duration := 21, 30
	for _, tc := range []struct {
		name, wantStatus string
		restore          RestoreRehearsal
		reasons          []string
	}{
		{"objectives met", "baseline_met", RestoreRehearsal{RPOSeconds: age, RTOSeconds: duration, DataAgeSeconds: &age, RecoverySeconds: &duration, Integrity: "passed"},
			[]string{"met RPO, RTO and integrity checks"}},
		{"both time objectives exceeded", "action_required", RestoreRehearsal{RPOSeconds: age - 1, RTOSeconds: duration - 1, DataAgeSeconds: &age, RecoverySeconds: &duration, Integrity: "passed"},
			[]string{"RPO exceeded", "RTO exceeded"}},
		{"integrity failure with partial timing evidence", "action_required", RestoreRehearsal{RTOSeconds: duration, RecoverySeconds: &duration, Integrity: "failed"},
			[]string{"integrity check failed", "measured data age unavailable"}},
		{"evidence missing", "input_missing", RestoreRehearsal{RPOSeconds: age, RTOSeconds: duration, DataAgeSeconds: &age, Integrity: "unknown"},
			[]string{"measured recovery duration unavailable", "integrity result unavailable"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, evidence := restoreResult(tc.restore)
			if status != tc.wantStatus {
				t.Fatalf("status %q, want %q (%s)", status, tc.wantStatus, evidence)
			}
			for _, reason := range tc.reasons {
				if !strings.Contains(evidence, reason) {
					t.Errorf("missing %q in %q", reason, evidence)
				}
			}
		})
	}
}

func TestStorageReviewReportsChangedConstraintsAndUnsupportedModes(t *testing.T) {
	const before = `apiVersion: v1
kind: PersistentVolumeClaim
metadata: {namespace: demo, name: data}
spec: {storageClassName: old-class, accessModes: [ReadWriteOnce], volumeName: old-volume}
---
apiVersion: storage.k8s.io/v1
kind: StorageClass
metadata: {name: old-class}
provisioner: kubernetes.io/no-provisioner
allowedTopologies:
- matchLabelExpressions: [{key: topology.kubernetes.io/zone, values: [east-b, east-a]}]
---
apiVersion: v1
kind: PersistentVolume
metadata: {name: old-volume}
spec:
  accessModes: [ReadWriteOnce]
  local: {path: /fixture/private}
  nodeAffinity:
    required:
      nodeSelectorTerms:
      - matchExpressions: [{key: kubernetes.io/hostname, operator: In, values: [node-a]}]
`
	const after = `apiVersion: v1
kind: PersistentVolumeClaim
metadata: {namespace: demo, name: data}
spec: {storageClassName: new-class, accessModes: [ReadWriteMany], volumeName: new-volume}
---
apiVersion: storage.k8s.io/v1
kind: StorageClass
metadata: {name: new-class}
provisioner: csi.example
volumeBindingMode: WaitForFirstConsumer
allowedTopologies:
- matchLabelExpressions: [{key: topology.kubernetes.io/zone, values: [west-a]}]
---
apiVersion: v1
kind: PersistentVolume
metadata: {name: new-volume}
spec:
  accessModes: [ReadOnlyMany]
  csi: {driver: csi.example, volumeHandle: fixture-private-handle}
  nodeAffinity:
    required:
      nodeSelectorTerms:
      - matchFields: [{key: metadata.name, operator: In, values: [node-b]}]
`
	review, err := ReviewAssurance(context.Background(), decode(t, before), decode(t, after), "demo",
		AssuranceEvidence{StorageClasses: []StorageClassMapping{{"old-class", "new-class"}}})
	if err != nil || len(review.Matrix) != 2 {
		t.Fatalf("storage comparison: %+v %v", review, err)
	}
	class, claim := review.Matrix[0], review.Matrix[1]
	if class.Status != "review_required" || !strings.Contains(class.Current, "Immediate (Kubernetes default)") ||
		!strings.Contains(class.Target, "WaitForFirstConsumer") || !strings.Contains(class.Target, "west-a") ||
		!strings.Contains(class.Evidence, "StorageClass volume binding mode changed") {
		t.Fatalf("class comparison: %+v", class)
	}
	for _, evidence := range []string{
		"target PV lacks requested access modes ReadWriteMany", "StorageClass provisioner changed",
		"StorageClass allowed topologies changed", "requested PVC access modes changed", "bound PV access modes changed",
		"bound PV CSI driver declaration changed", "bound PV node affinity changed", "bound PV node-local storage requirement changed",
	} {
		if claim.Status != "action_required" || !strings.Contains(claim.Evidence, evidence) {
			t.Errorf("expected %q in claim comparison: %+v", evidence, claim)
		}
	}
	if !strings.Contains(claim.Current, "kubernetes.io/hostname In [node-a]") ||
		!strings.Contains(claim.Target, "field metadata.name In [node-b]") ||
		strings.Contains(claim.Current, "/fixture/private") || strings.Contains(claim.Target, "fixture-private-handle") {
		t.Fatalf("node topology or path privacy: %+v", claim)
	}
}

func TestStorageReviewIgnoresOrderingAndExplicitDefault(t *testing.T) {
	const before = `apiVersion: v1
kind: PersistentVolumeClaim
metadata: {namespace: demo, name: data}
spec: {storageClassName: fast, volumeName: volume, accessModes: [ReadOnlyMany, ReadWriteOnce]}
---
apiVersion: storage.k8s.io/v1
kind: StorageClass
metadata: {name: fast}
provisioner: csi.example
allowedTopologies:
- matchLabelExpressions: [{key: topology.kubernetes.io/zone, values: [a, b]}]
- matchLabelExpressions: [{key: topology.kubernetes.io/region, values: [c]}]
---
apiVersion: v1
kind: PersistentVolume
metadata: {name: volume}
spec:
  accessModes: [ReadOnlyMany, ReadWriteOnce]
  nodeAffinity:
    required:
      nodeSelectorTerms:
      - matchExpressions:
        - {key: topology.kubernetes.io/region, operator: In, values: [c]}
        - {key: topology.kubernetes.io/zone, operator: In, values: [a, b]}
`
	after := strings.ReplaceAll(before, "[ReadOnlyMany, ReadWriteOnce]", "[ReadWriteOnce, ReadOnlyMany]")
	after = strings.ReplaceAll(after, "[a, b]", "[b, a]")
	after = strings.Replace(after, "provisioner: csi.example", "provisioner: csi.example\nvolumeBindingMode: Immediate", 1)
	review, err := ReviewAssurance(context.Background(), decode(t, before), decode(t, after), "demo", AssuranceEvidence{})
	if err != nil || len(review.Matrix) != 1 || review.Matrix[0].Status != "review_required" ||
		strings.Contains(review.Matrix[0].Evidence, "changed") || !strings.Contains(review.Matrix[0].Current, ") OR (") ||
		!strings.Contains(review.Matrix[0].Target, " AND ") {
		t.Fatalf("equivalent declaration compared as a change: %+v %v", review, err)
	}
}

func TestStatefulStorageCombinesTemplateAndSuppliedClaims(t *testing.T) {
	const workload = `apiVersion: apps/v1
kind: StatefulSet
metadata: {namespace: demo, name: db}
spec:
  replicas: REPLICAS
  ordinals: {start: 5}
  volumeClaimTemplates:
  - metadata: {name: data}
    spec: {storageClassName: fast, accessModes: [ReadWriteOnce]}
`
	const inventory = `---
apiVersion: storage.k8s.io/v1
kind: StorageClass
metadata: {name: fast}
provisioner: csi.example
volumeBindingMode: WaitForFirstConsumer
---
apiVersion: v1
kind: PersistentVolumeClaim
metadata: {namespace: demo, name: data-db-5, uid: matching-pvc}
spec: {storageClassName: fast, accessModes: [ReadWriteOnce], volumeName: replica-5}
---
apiVersion: v1
kind: PersistentVolumeClaim
metadata: {namespace: demo, name: data-db-6}
spec: {storageClassName: fast, accessModes: [ReadWriteOnce], volumeName: retained-volume}
---
apiVersion: v1
kind: PersistentVolumeClaim
metadata: {namespace: demo, name: data-db-05}
spec: {storageClassName: fast}
---
apiVersion: v1
kind: PersistentVolume
metadata: {name: replica-5}
spec:
  claimRef: {namespace: demo, name: data-db-5, uid: matching-pvc}
  csi: {driver: csi.example, volumeHandle: provider-private-handle}
  nodeAffinity: {required: {nodeSelectorTerms: [{matchExpressions: [{key: topology.kubernetes.io/zone, operator: In, values: [a]}]}]}}
`
	before := decode(t, strings.ReplaceAll(workload, "REPLICAS", "2")+inventory)
	targetInventory := strings.ReplaceAll(inventory, "claimRef: {namespace: demo, name: data-db-5, uid: matching-pvc}",
		"claimRef: {namespace: demo, name: data-db-5, uid: prior-pvc-uid}")
	after := decode(t, strings.ReplaceAll(workload, "REPLICAS", "1")+targetInventory)
	review, err := ReviewAssurance(context.Background(), before, after, "demo", AssuranceEvidence{})
	if err != nil {
		t.Fatal(err)
	}
	if len(review.Matrix) != 6 {
		t.Fatalf("unexpected storage rows: %+v", review.Matrix)
	}
	summary, bound, retained := review.Matrix[3], review.Matrix[4], review.Matrix[5]
	if summary.Topic != "statefulset-storage" || !strings.HasSuffix(summary.Resource, "/demo/db#data") ||
		!strings.Contains(summary.Current, "supplied 2 of 2 expected claims") ||
		!strings.Contains(summary.Target, "desired ordinals 5–5") || !strings.Contains(summary.Target, "supplied 1 of 1 expected claims") ||
		!strings.Contains(summary.Target, "WaitForFirstConsumer") {
		t.Fatalf("ordinal or class comparison: %+v", summary)
	}
	if bound.Status != "action_required" || !strings.Contains(bound.Target, "CSI csi.example") ||
		!strings.Contains(bound.Target, "volume replica-5") || !strings.Contains(bound.Target, "topology constrained") ||
		!strings.Contains(bound.Evidence, "claimRef conflicts") || strings.Contains(bound.Target, "provider-private-handle") {
		t.Fatalf("claim to PV evidence: %+v", bound)
	}
	if retained.Status != "input_missing" || !strings.Contains(retained.Target, "outside desired ordinals") ||
		!strings.Contains(retained.Target, "bound PV evidence unavailable") || strings.Contains(retained.Current, "outside desired ordinals") {
		t.Fatalf("retained claim evidence: %+v", retained)
	}
}

func TestStatefulStorageMissingAndAmbiguousTemplateEvidence(t *testing.T) {
	const fixture = `apiVersion: apps/v1
kind: StatefulSet
metadata: {namespace: demo, name: archive-db}
spec:
  replicas: 1000000000
  ordinals: {start: 7}
  volumeClaimTemplates:
  - metadata: {name: archive}
    spec: {storageClassName: durable}
`
	ctx := context.Background()
	set := decode(t, fixture)
	result, err := ReviewAssurance(ctx, set, set, "demo", AssuranceEvidence{})
	if err != nil || len(result.Matrix) != 1 || result.Matrix[0].Status != "input_missing" ||
		!strings.Contains(result.Matrix[0].Target, "supplied 0 of 1000000000 expected claims") {
		t.Fatalf("large template should report an unexpanded range: %+v %v", result, err)
	}
	other := strings.ReplaceAll(strings.ReplaceAll(fixture, "name: archive-db", "name: db"), "name: archive}", "name: archive-archive}")
	combined := decode(t, fixture+"---\n"+other)
	result, err = ReviewAssurance(ctx, combined, combined, "demo", AssuranceEvidence{})
	if err != nil || len(result.Matrix) != 2 ||
		!strings.Contains(result.Matrix[0].Target, "prefix is shared") || !strings.Contains(result.Matrix[1].Target, "prefix is shared") {
		t.Fatalf("colliding PVC name prefixes should have unresolved evidence: %+v %v", result, err)
	}
}

func TestAssuranceShutdownAndStorage(t *testing.T) {
	set := decode(t, `apiVersion: apps/v1
kind: Deployment
metadata: {name: demo, namespace: app}
spec:
  replicas: 1
  selector: {matchLabels: {app: demo}}
  template:
    metadata: {labels: {app: demo}}
    spec:
      terminationGracePeriodSeconds: 30
      containers:
        - name: app
          image: demo:1
          readinessProbe: {tcpSocket: {port: 8080}}
          lifecycle: {preStop: {exec: {command: ["sleep", "1"]}}}
      volumes: [{name: data, persistentVolumeClaim: {claimName: data}}]
---
apiVersion: v1
kind: PersistentVolumeClaim
metadata: {name: data, namespace: app}
spec: {storageClassName: fast, volumeName: volume-data, accessModes: [ReadWriteOnce]}
---
apiVersion: v1
kind: PersistentVolume
metadata: {name: volume-data}
spec:
  accessModes: [ReadWriteOnce]
  csi: {driver: csi.example, volumeHandle: example-handle}
---
apiVersion: storage.k8s.io/v1
kind: StorageClass
metadata: {name: fast}
provisioner: csi.example
volumeBindingMode: WaitForFirstConsumer
allowedTopologies: [{matchLabelExpressions: [{key: topology.kubernetes.io/zone, values: [a]}]}]
---
apiVersion: policy/v1
kind: PodDisruptionBudget
metadata: {name: demo, namespace: app}
spec: {minAvailable: 1, selector: {matchLabels: {app: demo}}}
`)
	rehearsal := ShutdownRehearsal{Environment: "target", Protocol: "http", Workload: set.Resources[0].ID(), SharedClock: true,
		SIGTERM: "2026-12-01T00:00:01Z", EndpointRemoved: "2026-12-01T00:00:00Z", ProcessExited: "2026-12-01T00:00:04Z", InFlight: 2, Completed: 1, TimedOut: 1}
	prior := rehearsal
	prior.Environment, prior.Completed, prior.TimedOut = "current", 2, 0
	age, recovery := 8, 20
	result, err := ReviewAssurance(context.Background(), set, set, "app", AssuranceEvidence{Shutdown: []ShutdownRehearsal{prior, rehearsal},
		Restore: []RestoreRehearsal{{PVC: "app/data", RPOSeconds: 10, RTOSeconds: 30, DataAgeSeconds: &age, RecoverySeconds: &recovery, Integrity: "passed"}}})
	if err != nil || len(result.Matrix) != 3 || result.Matrix[0].Current != "baseline_met" || result.Matrix[0].Status != "action_required" ||
		result.Matrix[1].Status != "baseline_met" || !strings.Contains(result.Matrix[1].Target, "csi.example") {
		t.Fatalf("review: %+v %v", result, err)
	}
	for _, want := range []string{"1 timed out", "grace 30", "preStop containers 1", "readiness containers 1", "One desired replica", set.Resources[4].ID()} {
		if !strings.Contains(result.Matrix[0].Evidence, want) {
			t.Errorf("missing %q in shutdown evidence: %s", want, result.Matrix[0].Evidence)
		}
	}
	for _, want := range []string{"app/data", "volume volume-data", "CSI csi.example", "WaitForFirstConsumer",
		"topology constrained", "RPO 10s", "RTO 30s", "data age 8s", "recovery 20s", "integrity passed"} {
		if !strings.Contains(result.Matrix[1].Resource+" "+result.Matrix[1].Target+" "+result.Matrix[1].Evidence, want) {
			t.Errorf("missing %q in storage evidence: %+v", want, result.Matrix[1])
		}
	}
	if result.Matrix[2].Target != "app/data" {
		t.Errorf("workload did not link to claim: %+v", result.Matrix[2])
	}
}

func TestShutdownProtocolsHaveSeparateEvidence(t *testing.T) {
	set := decode(t, "apiVersion: v1\nkind: Pod\nmetadata: {name: demo, namespace: app}\nspec: {containers: [{name: app, image: demo:1}]}")
	baseline := ShutdownRehearsal{Environment: "target", Workload: set.Resources[0].ID(), SharedClock: true,
		SIGTERM: "2026-12-01T00:00:01Z", EndpointRemoved: "2026-12-01T00:00:00Z", ProcessExited: "2026-12-01T00:00:04Z", InFlight: 2, Completed: 2}
	all, one, none := 2, 1, 0
	sse, ws, grpc := baseline, baseline, baseline
	sse.Protocol, sse.Transport = "sse", &ShutdownTransport{SSE: &SSEShutdownCounters{&all, &none}}
	ws.Protocol, ws.Transport = "websocket", &ShutdownTransport{WebSocket: &WebSocketShutdownCounters{&one, &one}}
	grpc.Protocol, grpc.Transport = "grpc", &ShutdownTransport{GRPC: &GRPCShutdownCounters{&all, nil}}
	review, err := ReviewAssurance(context.Background(), set, set, "app", AssuranceEvidence{Shutdown: []ShutdownRehearsal{sse, ws, grpc}})
	if err != nil || len(review.Matrix) != 3 {
		t.Fatalf("review = %+v, %v", review, err)
	}
	statuses := []string{"baseline_met", "action_required", "input_missing"}
	counters := []string{"final expected event", "close handshakes", "protocol counters unavailable"}
	for i, row := range review.Matrix {
		if row.Status != statuses[i] || !strings.Contains(row.Evidence, counters[i]) {
			t.Errorf("protocol row %d = %+v", i, row)
		}
	}
	ws.Transport.WebSocket.CloseHandshakes = &all
	if _, err := ReviewAssurance(context.Background(), set, set, "app", AssuranceEvidence{Shutdown: []ShutdownRehearsal{ws}}); err == nil {
		t.Fatal("accepted overlapping completed and abnormal WebSocket cohorts")
	}
}
