// Package controller reconciles opt-in, namespaced reviews of saved inputs.
package controller

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"time"

	"github.com/uknowpro/kubewiser/internal/buildinfo"
	"github.com/uknowpro/kubewiser/internal/manifest"
	"github.com/uknowpro/kubewiser/internal/network"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
)

var reviews = schema.GroupVersionResource{Group: "assurance.kubewiser.io", Version: "v1alpha1", Resource: "networkreviews"}
var configMaps = schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}
var errEvidenceMissing = errors.New("saved evidence missing")

const reviewTimeout = 30 * time.Second

type Spec struct {
	CurrentConfigMap       string `json:"currentConfigMap"`
	TargetConfigMap        string `json:"targetConfigMap"`
	CurrentPolicyInventory bool   `json:"currentPolicyInventory,omitempty"`
	TargetPolicyInventory  bool   `json:"targetPolicyInventory,omitempty"`
	GateConfigMap          string `json:"gateConfigMap,omitempty"`
	IntervalSeconds        int    `json:"intervalSeconds,omitempty"`
}

type ReviewRow struct {
	Workload        string `json:"workload"`
	DestinationKind string `json:"destinationKind"`
	Status          string `json:"status"`
}

type Status struct {
	ObservedGeneration     int64                        `json:"observedGeneration"`
	LastAttempt            metav1.Time                  `json:"lastAttempt"`
	ToolVersion            string                       `json:"toolVersion,omitempty"`
	ToolCommit             string                       `json:"toolCommit,omitempty"`
	LastSuccess            *metav1.Time                 `json:"lastSuccess,omitempty"`
	Conditions             []metav1.Condition           `json:"conditions"`
	CurrentResourceVersion string                       `json:"currentResourceVersion,omitempty"`
	TargetResourceVersion  string                       `json:"targetResourceVersion,omitempty"`
	GateResourceVersion    string                       `json:"gateResourceVersion,omitempty"`
	InputEvidence          *network.ReviewInputEvidence `json:"inputEvidence,omitempty"`
	Counts                 map[string]int               `json:"counts,omitempty"`
	Rows                   []ReviewRow                  `json:"rows,omitempty"`
	RemainingRows          int                          `json:"remainingRows,omitempty"`
	GateBlocking           int                          `json:"gateBlocking,omitempty"`
}

type Controller struct {
	Client       dynamic.Interface
	Namespace    string
	PollInterval time.Duration
	Metrics      *Metrics
}

func (c Controller) Run(ctx context.Context) error {
	if c.Client == nil || len(validation.IsDNS1123Label(c.Namespace)) > 0 || c.PollInterval < 5*time.Second || c.PollInterval > time.Minute {
		return fmt.Errorf("operator requires one valid namespace and poll interval between 5 and 60 seconds")
	}
	ticker := time.NewTicker(c.PollInterval)
	defer ticker.Stop()
	for {
		if err := c.sync(ctx); err != nil && ctx.Err() == nil {
			log.Printf("network review sync failed: %v", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (c Controller) sync(ctx context.Context) error {
	res := c.Client.Resource(reviews).Namespace(c.Namespace)
	token := ""
	snapshot := metricSnapshot{complete: true}
	for {
		page, err := res.List(ctx, metav1.ListOptions{Limit: 50, Continue: token})
		if err != nil {
			if c.Metrics != nil {
				c.Metrics.syncFailed()
			}
			return err
		}
		for i := range page.Items {
			if err := ctx.Err(); err != nil {
				return err
			}
			request := &page.Items[i]
			status, err := c.reconcile(ctx, res, request, time.Now().UTC())
			if err != nil && ctx.Err() == nil {
				snapshot.complete = false
				log.Printf("network review status update failed for %s: %v", request.GetName(), err)
			}
			snapshot.add(status)
		}
		token = page.GetContinue()
		if token == "" {
			if c.Metrics != nil {
				c.Metrics.publish(snapshot)
			}
			return nil
		}
	}
}

func (c Controller) reconcile(ctx context.Context, res dynamic.ResourceInterface, request *unstructured.Unstructured, now time.Time) (Status, error) {
	var spec Spec
	var status Status
	value, _, _ := unstructured.NestedMap(request.Object, "spec")
	specErr := runtime.DefaultUnstructuredConverter.FromUnstructured(value, &spec)
	value, _, _ = unstructured.NestedMap(request.Object, "status")
	_ = runtime.DefaultUnstructuredConverter.FromUnstructured(value, &status)
	interval := spec.IntervalSeconds
	if interval == 0 {
		interval = 300
	}
	elapsed := now.Sub(status.LastAttempt.Time)
	if interval >= 30 && interval <= 86400 && request.GetGeneration() == status.ObservedGeneration &&
		!status.LastAttempt.IsZero() && elapsed >= 0 && elapsed < time.Duration(interval)*time.Second {
		return status, nil
	}
	status.ObservedGeneration = request.GetGeneration()
	status.LastAttempt = metav1.NewTime(now)
	status.ToolVersion, status.ToolCommit = buildinfo.Version, buildinfo.Commit
	status.Counts, status.Rows, status.InputEvidence = nil, nil, nil
	status.CurrentResourceVersion, status.TargetResourceVersion, status.GateResourceVersion = "", "", ""
	status.RemainingRows, status.GateBlocking = 0, 0
	condition := metav1.Condition{Type: "Ready", Status: metav1.ConditionFalse, ObservedGeneration: status.ObservedGeneration, LastTransitionTime: metav1.NewTime(now)}
	var evaluationTime time.Duration
	if specErr != nil || interval < 30 || interval > 86400 || len(validation.IsDNS1123Subdomain(spec.CurrentConfigMap)) > 0 ||
		len(validation.IsDNS1123Subdomain(spec.TargetConfigMap)) > 0 {
		condition.Reason, condition.Message = "InvalidSpec", "Use two local ConfigMap names and a supported interval."
	} else {
		evalCtx, cancel := context.WithTimeout(ctx, reviewTimeout)
		started := time.Now()
		err := c.evaluate(evalCtx, spec, &status, now)
		evaluationTime = time.Since(started)
		cancel()
		switch {
		case ctx.Err() != nil:
			return status, ctx.Err()
		case errors.Is(err, errEvidenceMissing):
			condition.Reason, condition.Message = "EvidenceMissing", err.Error()
		case err != nil:
			condition.Reason, condition.Message = "ReviewFailed", err.Error()
		default:
			t := metav1.NewTime(now)
			status.LastSuccess = &t
			condition.Status, condition.Reason, condition.Message = metav1.ConditionTrue, "ReviewComplete", "Analysis completed. See comparison counts and review rows."
		}
	}
	apimeta.SetStatusCondition(&status.Conditions, condition)
	if c.Metrics != nil {
		c.Metrics.attempt(condition.Reason, evaluationTime)
	}
	value, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&status)
	if err != nil {
		return status, err
	}
	request.Object["status"] = value
	_, err = res.UpdateStatus(ctx, request, metav1.UpdateOptions{})
	return status, err
}

func (c Controller) evaluate(ctx context.Context, spec Spec, status *Status, now time.Time) error {
	current, aVersion, err := c.input(ctx, "current", spec.CurrentConfigMap, spec.CurrentPolicyInventory)
	if err != nil {
		return err
	}
	target, bVersion, err := c.input(ctx, "target", spec.TargetConfigMap, spec.TargetPolicyInventory)
	if err != nil {
		return err
	}
	var policy network.GatePolicy
	var gateVersion, gateDigest string
	if spec.GateConfigMap != "" {
		if len(validation.IsDNS1123Subdomain(spec.GateConfigMap)) > 0 {
			return fmt.Errorf("invalid gate ConfigMap name")
		}
		gate, err := c.Client.Resource(configMaps).Namespace(c.Namespace).Get(ctx, spec.GateConfigMap, metav1.GetOptions{})
		if err != nil {
			return configMapReadError("gate", err)
		}
		raw, _, _ := unstructured.NestedString(gate.Object, "data", "gate.json")
		gateBytes := []byte(raw)
		d := json.NewDecoder(bytes.NewReader(gateBytes))
		d.DisallowUnknownFields()
		if d.Decode(&policy) != nil || d.Decode(new(any)) != io.EOF || policy.Validate() != nil {
			return fmt.Errorf("gate ConfigMap requires valid gate.json")
		}
		gateVersion = gate.GetResourceVersion()
		gateDigest = fmt.Sprintf("%x", sha256.Sum256(gateBytes))
	}
	report, err := network.CompareEnvironments(ctx, current, target, network.CompareOptions{Required: policy.Required})
	if err != nil {
		return fmt.Errorf("saved inputs failed network evaluation")
	}
	status.CurrentResourceVersion, status.TargetResourceVersion = aVersion, bVersion
	status.GateResourceVersion = gateVersion
	status.InputEvidence = &network.ReviewInputEvidence{
		Before: configMapEvidence(current), After: configMapEvidence(target), GateSHA256: gateDigest,
	}
	status.Counts = report.Counts
	if spec.GateConfigMap != "" {
		network.ApplyGate(&report, policy, now)
		status.GateBlocking = report.Gate.Blocking
	}
	for _, row := range report.Rows {
		if len(status.Rows) >= 20 {
			status.RemainingRows = len(report.Rows) - len(status.Rows)
			break
		}
		side := row.Before
		if side == nil {
			side = row.After
		}
		status.Rows = append(status.Rows, ReviewRow{Workload: side.Workload.ID(), DestinationKind: side.Destination.Kind, Status: row.Status})
	}
	return nil
}

func (c Controller) input(ctx context.Context, id, name string, policies bool) (network.EnvironmentInput, string, error) {
	cm, err := c.Client.Resource(configMaps).Namespace(c.Namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return network.EnvironmentInput{}, "", configMapReadError(id, err)
	}
	input, err := configMapInput(ctx, id, c.Namespace, cm, policies)
	return input, cm.GetResourceVersion(), err
}

func configMapEvidence(input network.EnvironmentInput) network.EnvironmentEvidence {
	evidence := network.EnvironmentEvidence{
		ManifestSHA256: input.Set.Inputs[0].SHA256, PolicyInventoryComplete: input.Scope.PoliciesKnown,
	}
	if input.FlowData != nil {
		evidence.FlowsSHA256 = fmt.Sprintf("%x", sha256.Sum256(input.FlowData))
	}
	if input.CaptureData != nil {
		evidence.FlowCaptureSHA256 = fmt.Sprintf("%x", sha256.Sum256(input.CaptureData))
	}
	return evidence
}

func configMapReadError(input string, err error) error {
	if apierrors.IsNotFound(err) {
		return fmt.Errorf("%s ConfigMap: %w", input, errEvidenceMissing)
	}
	return fmt.Errorf("%s ConfigMap unavailable", input)
}

func configMapInput(ctx context.Context, id, namespace string, cm *unstructured.Unstructured, policies bool) (network.EnvironmentInput, error) {
	data, _, err := unstructured.NestedStringMap(cm.Object, "data")
	if err != nil || data["manifest.yaml"] == "" {
		return network.EnvironmentInput{}, fmt.Errorf("%s ConfigMap requires a manifest.yaml key", id)
	}
	set, err := manifest.Decode(ctx, []byte(data["manifest.yaml"]), id+"/manifest.yaml")
	if err != nil || len(set.Issues) > 0 {
		return network.EnvironmentInput{}, fmt.Errorf("%s manifest.yaml contains invalid resources", id)
	}
	in := network.EnvironmentInput{Set: set, Scope: network.InputScope{Environment: id, InputKind: "configmap", Namespace: namespace, PoliciesKnown: policies}}
	if flows, ok := data["flows.jsonl"]; ok {
		in.FlowData = []byte(flows)
	}
	if capture, ok := data["flow-capture.json"]; ok {
		in.CaptureData = []byte(capture)
	}
	return in, nil
}
