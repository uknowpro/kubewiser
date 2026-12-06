package analyze

import (
	"context"
	"strings"
	"testing"
)

func TestAssuranceShutdownAndStorage(t *testing.T) {
	set := decode(t, `apiVersion: v1
kind: Pod
metadata: {name: demo, namespace: app}
spec:
  terminationGracePeriodSeconds: 30
  containers: [{name: app, image: demo:1}]
  volumes: [{name: data, persistentVolumeClaim: {claimName: data}}]
---
apiVersion: v1
kind: PersistentVolumeClaim
metadata: {name: data, namespace: app}
spec: {storageClassName: fast, accessModes: [ReadWriteOnce]}
---
apiVersion: storage.k8s.io/v1
kind: StorageClass
metadata: {name: fast}
provisioner: csi.example
`)
	rehearsal := ShutdownRehearsal{Environment: "target", Protocol: "http", Workload: set.Resources[0].ID(), SharedClock: true,
		SIGTERM: "2026-12-01T00:00:01Z", EndpointRemoved: "2026-12-01T00:00:00Z", ProcessExited: "2026-12-01T00:00:04Z", InFlight: 2, Completed: 1, TimedOut: 1}
	age, recovery := 8, 20
	result, err := ReviewAssurance(context.Background(), set, set, "app", AssuranceEvidence{Shutdown: []ShutdownRehearsal{rehearsal},
		Restore: []RestoreRehearsal{{PVC: "app/data", RPOSeconds: 10, RTOSeconds: 30, DataAgeSeconds: &age, RecoverySeconds: &recovery, Integrity: "passed"}}})
	if err != nil || len(result.Matrix) != 3 || result.Matrix[0].Status != "action_required" ||
		result.Matrix[1].Status != "baseline_met" || !strings.Contains(result.Matrix[1].Target, "csi.example") {
		t.Fatalf("review: %+v %v", result, err)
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
