package reviewbundle

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/uknowpro/kubewiser/internal/manifest"
	"github.com/uknowpro/kubewiser/internal/network"
)

var objectNamePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)

type OperatorStatus struct {
	Namespace              string                       `json:"namespace"`
	Name                   string                       `json:"name"`
	Generation             int64                        `json:"generation"`
	ObservedGeneration     int64                        `json:"observed_generation"`
	LastAttempt            *time.Time                   `json:"last_attempt,omitempty"`
	LastSuccess            *time.Time                   `json:"last_success,omitempty"`
	CurrentResourceVersion string                       `json:"current_resource_version,omitempty"`
	TargetResourceVersion  string                       `json:"target_resource_version,omitempty"`
	GateResourceVersion    string                       `json:"gate_resource_version,omitempty"`
	ToolVersion            string                       `json:"tool_version,omitempty"`
	ToolCommit             string                       `json:"tool_commit,omitempty"`
	State                  string                       `json:"state"`
	Reason                 string                       `json:"reason,omitempty"`
	GateBlocking           *int                         `json:"gate_blocking,omitempty"`
	InputEvidence          *network.ReviewInputEvidence `json:"input_evidence,omitempty"`
	Bundle                 *OperatorBundleLink          `json:"bundle,omitempty"`
}

type OperatorBundleLink struct {
	Review               ReviewSnapshot `json:"review"`
	InputStatus          string         `json:"input_status"`
	DifferingInputs      []string       `json:"differing_inputs,omitempty"`
	BlockingCountMatches *bool          `json:"blocking_count_matches,omitempty"`
}

func ReadOperatorStatus(filename string) (OperatorStatus, error) {
	var result OperatorStatus
	root, err := os.OpenRoot(filepath.Dir(filename))
	if err != nil {
		return result, fmt.Errorf("open saved NetworkReview directory")
	}
	defer root.Close()
	data, err := readRegular(root, filepath.Base(filename), manifest.MaxFile)
	if err != nil {
		return result, fmt.Errorf("read saved NetworkReview JSON")
	}
	var object struct {
		APIVersion string `json:"apiVersion"`
		Kind       string `json:"kind"`
		Metadata   struct {
			Namespace  string `json:"namespace"`
			Name       string `json:"name"`
			Generation int64  `json:"generation"`
		} `json:"metadata"`
		Status struct {
			ObservedGeneration     int64                        `json:"observedGeneration"`
			LastAttempt            *time.Time                   `json:"lastAttempt"`
			LastSuccess            *time.Time                   `json:"lastSuccess"`
			CurrentResourceVersion string                       `json:"currentResourceVersion"`
			TargetResourceVersion  string                       `json:"targetResourceVersion"`
			ToolVersion            string                       `json:"toolVersion"`
			ToolCommit             string                       `json:"toolCommit"`
			GateResourceVersion    string                       `json:"gateResourceVersion"`
			GateBlocking           int                          `json:"gateBlocking"`
			InputEvidence          *network.ReviewInputEvidence `json:"inputEvidence"`
			Conditions             []struct {
				Type               string `json:"type"`
				Status             string `json:"status"`
				Reason             string `json:"reason"`
				ObservedGeneration int64  `json:"observedGeneration"`
			} `json:"conditions"`
		} `json:"status"`
	}
	if json.Unmarshal(data, &object) != nil || object.APIVersion != "assurance.kubewiser.io/v1alpha1" ||
		object.Kind != "NetworkReview" || !labelPattern.MatchString(object.Metadata.Namespace) ||
		len(object.Metadata.Name) > 253 || !objectNamePattern.MatchString(object.Metadata.Name) ||
		object.Metadata.Generation < 1 || object.Status.ObservedGeneration < 0 ||
		object.Status.ObservedGeneration > object.Metadata.Generation || object.Status.GateBlocking < 0 {
		return result, fmt.Errorf("invalid saved assurance.kubewiser.io/v1alpha1 NetworkReview")
	}
	result = OperatorStatus{Namespace: object.Metadata.Namespace, Name: object.Metadata.Name, Generation: object.Metadata.Generation,
		ObservedGeneration: object.Status.ObservedGeneration, State: "pending"}
	if result.ObservedGeneration == 0 {
		return result, nil
	}
	result.ToolVersion, result.ToolCommit = object.Status.ToolVersion, object.Status.ToolCommit
	result.LastAttempt, result.LastSuccess = object.Status.LastAttempt, object.Status.LastSuccess
	result.CurrentResourceVersion = object.Status.CurrentResourceVersion
	result.TargetResourceVersion = object.Status.TargetResourceVersion
	result.GateResourceVersion = object.Status.GateResourceVersion
	if result.ObservedGeneration != result.Generation {
		result.State = "stale"
		return result, nil
	}
	for _, condition := range object.Status.Conditions {
		if condition.Type != "Ready" || condition.ObservedGeneration != result.Generation {
			continue
		}
		switch {
		case condition.Status == "True" && condition.Reason == "ReviewComplete":
			result.State, result.Reason = "ready", condition.Reason
			if evidence := object.Status.InputEvidence; evidence != nil {
				if !validOperatorEvidence(*evidence) || (evidence.GateSHA256 != "") != (object.Status.GateResourceVersion != "") {
					return OperatorStatus{}, fmt.Errorf("invalid saved NetworkReview input digests")
				}
				result.InputEvidence = evidence
			}
			if object.Status.GateResourceVersion != "" {
				result.GateBlocking = &object.Status.GateBlocking
			}
		case condition.Status == "False" && condition.Reason == "EvidenceMissing":
			result.State, result.Reason = "missing_evidence", condition.Reason
		case condition.Status == "False" && (condition.Reason == "InvalidSpec" || condition.Reason == "ReviewFailed"):
			result.State, result.Reason = "failed", condition.Reason
		default:
			result.State = "unknown"
		}
		break
	}
	return result, nil
}

func validOperatorEvidence(evidence network.ReviewInputEvidence) bool {
	for _, source := range []network.EnvironmentEvidence{evidence.Before, evidence.After} {
		if !validDigest(source.ManifestSHA256) ||
			(source.FlowsSHA256 != "" && !validDigest(source.FlowsSHA256)) ||
			(source.FlowCaptureSHA256 != "" && (source.FlowsSHA256 == "" || !validDigest(source.FlowCaptureSHA256))) {
			return false
		}
	}
	return evidence.GateSHA256 == "" || validDigest(evidence.GateSHA256)
}

// LinkBundle verifies a saved directory or ZIP and compares the input evidence for the current attempt.
func (status *OperatorStatus) LinkBundle(ctx context.Context, file string) error {
	review, err := openReview(ctx, file)
	if err != nil {
		return fmt.Errorf("operator review bundle: %w", err)
	}
	link := &OperatorBundleLink{Review: review.reviewSnapshot(), InputStatus: "operator_evidence_unavailable"}
	status.Bundle = link
	if status.InputEvidence == nil {
		return nil
	}
	inputs := make(map[string]string, len(review.Inputs))
	for _, input := range review.Inputs {
		inputs[input.Role] = input.SHA256
	}
	beforeManifest := singleBundleManifest(inputs, "before.manifest")
	afterManifest := singleBundleManifest(inputs, "after.manifest")
	if beforeManifest == "" || afterManifest == "" {
		link.InputStatus = "unsupported_bundle_inputs"
		return nil
	}
	evidence := *status.InputEvidence
	for _, item := range []struct{ name, operator, bundle string }{
		{"namespace", status.Namespace, review.Namespace},
		{"before.manifest", evidence.Before.ManifestSHA256, beforeManifest},
		{"before.flows", evidence.Before.FlowsSHA256, inputs["before.flows"]},
		{"before.flow_capture", evidence.Before.FlowCaptureSHA256, inputs["before.flow_capture"]},
		{"after.manifest", evidence.After.ManifestSHA256, afterManifest},
		{"after.flows", evidence.After.FlowsSHA256, inputs["after.flows"]},
		{"after.flow_capture", evidence.After.FlowCaptureSHA256, inputs["after.flow_capture"]},
		{"gate", evidence.GateSHA256, inputs["gate"]},
	} {
		if item.operator != item.bundle {
			link.DifferingInputs = append(link.DifferingInputs, item.name)
		}
	}
	if evidence.Before.PolicyInventoryComplete != review.candidatePolicyInventory[0] {
		link.DifferingInputs = append(link.DifferingInputs, "before.policy_inventory_complete")
	}
	if evidence.After.PolicyInventoryComplete != review.candidatePolicyInventory[1] {
		link.DifferingInputs = append(link.DifferingInputs, "after.policy_inventory_complete")
	}
	if len(link.DifferingInputs) > 0 {
		link.InputStatus = "different"
		return nil
	}
	link.InputStatus = "matched"
	if status.GateBlocking != nil {
		same := *status.GateBlocking == review.Candidate.Blocking
		link.BlockingCountMatches = &same
	}
	return nil
}

func singleBundleManifest(inputs map[string]string, role string) string {
	if digest := inputs[role]; digest != "" {
		return digest
	}
	if inputs[role+".2"] == "" {
		return inputs[role+".1"]
	}
	return ""
}
