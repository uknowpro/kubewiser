package reviewbundle

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/uknowpro/kubewiser/internal/manifest"
)

var objectNamePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)

type OperatorStatus struct {
	Namespace              string     `json:"namespace"`
	Name                   string     `json:"name"`
	Generation             int64      `json:"generation"`
	ObservedGeneration     int64      `json:"observed_generation"`
	LastAttempt            *time.Time `json:"last_attempt,omitempty"`
	LastSuccess            *time.Time `json:"last_success,omitempty"`
	CurrentResourceVersion string     `json:"current_resource_version,omitempty"`
	TargetResourceVersion  string     `json:"target_resource_version,omitempty"`
	GateResourceVersion    string     `json:"gate_resource_version,omitempty"`
	ToolVersion            string     `json:"tool_version,omitempty"`
	ToolCommit             string     `json:"tool_commit,omitempty"`
	State                  string     `json:"state"`
	Reason                 string     `json:"reason,omitempty"`
	GateBlocking           *int       `json:"gate_blocking,omitempty"`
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
			ObservedGeneration     int64      `json:"observedGeneration"`
			LastAttempt            *time.Time `json:"lastAttempt"`
			LastSuccess            *time.Time `json:"lastSuccess"`
			CurrentResourceVersion string     `json:"currentResourceVersion"`
			TargetResourceVersion  string     `json:"targetResourceVersion"`
			ToolVersion            string     `json:"toolVersion"`
			ToolCommit             string     `json:"toolCommit"`
			GateResourceVersion    string     `json:"gateResourceVersion"`
			GateBlocking           int        `json:"gateBlocking"`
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
