package controller

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/uknowpro/kubewiser/internal/buildinfo"
	"github.com/uknowpro/kubewiser/internal/network"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
)

func TestConfigMapInputUsesSharedEvaluator(t *testing.T) {
	const demo = "apiVersion: v1\nkind: Pod\nmetadata: {name: demo-app}\nspec: {containers: [{name: app, env: [{name: API_URL, value: 'https://external.example'}]}]}"
	cm := &unstructured.Unstructured{Object: map[string]any{"data": map[string]any{
		"manifest.yaml": demo, "flows.jsonl": "", "flow-capture.json": `{"since":"2026-11-23T00:00:00Z","until":"2026-11-24T00:00:00Z"}`,
	}}}
	ctx := context.Background()
	in, err := configMapInput(ctx, "current", "example", cm, true)
	if err != nil {
		t.Fatal(err)
	}
	report, err := network.Inspect(ctx, in)
	if err != nil || !report.Scope.FlowSupplied || report.Scope.FlowCapture == nil || report.Scope.FlowCapture.Until != "2026-11-24T00:00:00Z" ||
		len(report.Dependencies) != 1 || report.Dependencies[0].Workload.Namespace != "example" {
		t.Fatalf("report %+v: %v", report, err)
	}
}

type reviewTransport func(*http.Request) (*http.Response, error)

func (f reviewTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestReconcileRetriesAndRecordsEvidenceVersions(t *testing.T) {
	read := func(name string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join("..", "..", "docs", "examples", "network-migration", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	before, after, gate := read("before.yaml"), read("after.yaml"), read("ci-gate.json")
	request := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "assurance.kubewiser.io/v1alpha1", "kind": "NetworkReview",
		"metadata": map[string]any{"namespace": "demo", "name": "demo-app", "resourceVersion": "1", "generation": int64(1)},
		"spec": map[string]any{"currentConfigMap": "before", "targetConfigMap": "after", "gateConfigMap": "gate",
			"intervalSeconds": int64(30), "currentPolicyInventory": true, "targetPolicyInventory": true},
	}}
	gets, updates := 0, 0
	gateAvailable, conflict, serverFault := false, false, false
	client, err := dynamic.NewForConfigAndClient(&rest.Config{Host: "https://kube.invalid"}, &http.Client{Transport: reviewTransport(func(r *http.Request) (*http.Response, error) {
		code := http.StatusOK
		var body any
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/namespaces/demo/configmaps/before":
			gets++
			cm := testReviewConfigMap("before", "12", "manifest.yaml", before)
			data := cm["data"].(map[string]string)
			data["flows.jsonl"] = ""
			data["flow-capture.json"] = "{}"
			body = cm
		case "GET /api/v1/namespaces/demo/configmaps/after":
			gets++
			body = testReviewConfigMap("after", "23", "manifest.yaml", after)
		case "GET /api/v1/namespaces/demo/configmaps/gate":
			gets++
			switch {
			case serverFault:
				code = http.StatusForbidden
				body = apierrors.NewForbidden(configMaps.GroupResource(), "gate", nil).ErrStatus
			case !gateAvailable:
				code = http.StatusNotFound
				body = apierrors.NewNotFound(configMaps.GroupResource(), "gate").ErrStatus
			default:
				body = testReviewConfigMap("gate", "34", "gate.json", gate)
			}
		case "PUT /apis/assurance.kubewiser.io/v1alpha1/namespaces/demo/networkreviews/demo-app/status":
			updates++
			var next unstructured.Unstructured
			if err := json.NewDecoder(r.Body).Decode(&next); err != nil {
				t.Fatal(err)
			}
			if next.GetResourceVersion() != request.GetResourceVersion() {
				t.Fatalf("status update omitted the current resourceVersion: %v", next.Object)
			}
			version, _, _ := unstructured.NestedString(next.Object, "status", "toolVersion")
			commit, _, _ := unstructured.NestedString(next.Object, "status", "toolCommit")
			if version != buildinfo.Version || commit != buildinfo.Commit {
				t.Fatalf("status update omitted the producing build: version=%q commit=%q", version, commit)
			}
			if conflict {
				code = http.StatusConflict
				body = apierrors.NewConflict(reviews.GroupResource(), request.GetName(), nil).ErrStatus
			} else {
				next.SetResourceVersion(next.GetResourceVersion() + "1")
				request = &next
				body = next.Object
			}
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: code, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(data))}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	c := Controller{Client: client, Namespace: "demo", Metrics: &Metrics{}}
	res := client.Resource(reviews).Namespace("demo")
	now := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	run := func(offset time.Duration, reason string) Status {
		t.Helper()
		s, err := c.reconcile(context.Background(), res, request.DeepCopy(), now.Add(offset))
		ready := apimeta.FindStatusCondition(s.Conditions, "Ready")
		if err != nil || ready == nil || ready.Reason != reason || ready.ObservedGeneration != request.GetGeneration() ||
			s.ToolVersion != buildinfo.Version || s.ToolCommit != buildinfo.Commit {
			t.Fatalf("reconcile at %v: %+v (%v)", offset, s, err)
		}
		return s
	}
	missing := run(0, "EvidenceMissing")
	if missing.LastSuccess != nil || missing.InputEvidence != nil || c.Metrics.failures != 0 {
		t.Fatalf("missing input registered as completed or failed: %+v", missing)
	}
	gateAvailable = true
	success := run(time.Minute, "ReviewComplete")
	if success.GateBlocking != 1 || success.CurrentResourceVersion != "12" || success.TargetResourceVersion != "23" ||
		success.GateResourceVersion != "34" || success.LastSuccess == nil || len(success.Rows) == 0 {
		t.Fatalf("recovered review omitted expected evidence: %+v", success)
	}
	evidence := success.InputEvidence
	hash := func(value string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(value))) }
	if evidence == nil || evidence.Before.ManifestSHA256 != hash(before) ||
		evidence.Before.FlowsSHA256 != hash("") || evidence.Before.FlowCaptureSHA256 != hash("{}") ||
		evidence.After.ManifestSHA256 != hash(after) || evidence.After.FlowsSHA256 != "" ||
		evidence.After.FlowCaptureSHA256 != "" || evidence.GateSHA256 != hash(gate) ||
		!evidence.Before.PolicyInventoryComplete || !evidence.After.PolicyInventoryComplete {
		t.Fatalf("successful review omitted exact ConfigMap evidence: %+v", evidence)
	}
	evaluationSeconds := c.Metrics.evaluationSeconds
	run(time.Minute+time.Second, "ReviewComplete")
	if gets != 6 || updates != 2 {
		t.Fatalf("duplicate reconcile reached the API: %d gets, %d updates", gets, updates)
	}
	if c.Metrics.attempts != 2 || c.Metrics.completed != 1 || c.Metrics.evaluations != 2 || c.Metrics.evaluationSeconds != evaluationSeconds {
		t.Fatalf("duplicate reconcile changed evaluation metrics: %d attempts, %d completed, %d evaluations, %g seconds (was %g)",
			c.Metrics.attempts, c.Metrics.completed, c.Metrics.evaluations, c.Metrics.evaluationSeconds, evaluationSeconds)
	}
	request.SetGeneration(2)
	conflict = true
	if _, err := c.reconcile(context.Background(), res, request.DeepCopy(), now.Add(time.Minute+2*time.Second)); !apierrors.IsConflict(err) {
		t.Fatalf("want a conflict for a stale status update, got %v", err)
	}
	conflict, serverFault = false, true
	failed := run(time.Minute+3*time.Second, "ReviewFailed")
	if failed.ObservedGeneration != 2 || failed.LastSuccess == nil || !failed.LastSuccess.Equal(success.LastSuccess) ||
		failed.GateResourceVersion != "" || failed.GateBlocking != 0 || failed.InputEvidence != nil || c.Metrics.failures != 1 ||
		c.Metrics.completed != 2 || c.Metrics.evaluations != 4 || failed.Conditions[0].Status != metav1.ConditionFalse {
		t.Fatalf("failed review kept stale findings or lost its last success: %+v", failed)
	}
}

func testReviewConfigMap(name, version, key, value string) map[string]any {
	return map[string]any{
		"apiVersion": "v1", "kind": "ConfigMap",
		"metadata": map[string]any{"name": name, "namespace": "demo", "resourceVersion": version},
		"data":     map[string]string{key: value},
	}
}
