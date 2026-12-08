package network

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/uknowpro/kubewiser/internal/manifest"
	"k8s.io/apimachinery/pkg/util/validation"
)

const maxFlowCaptureBytes = 64 << 10

// FlowCaptureScope describes the request used to produce saved Hubble flows.
type FlowCaptureScope struct {
	SourceNamespace string            `json:"source_namespace,omitempty"`
	Since           string            `json:"since,omitempty"`
	Until           string            `json:"until,omitempty"`
	Number          int               `json:"number,omitempty"`
	First           bool              `json:"first,omitempty"`
	Allowlist       []map[string]any  `json:"allowlist,omitzero"`
	Denylist        []map[string]any  `json:"denylist,omitzero"`
	RedactedFilters *FlowFilterCounts `json:"redacted_filters,omitempty"`
}

// CaptureWindowRelation compares the requested time bounds for saved Hubble captures.
type CaptureWindowRelation string

const (
	CaptureWindowsSame         CaptureWindowRelation = "same"
	CaptureWindowsOverlap      CaptureWindowRelation = "overlap"
	CaptureWindowsDisjoint     CaptureWindowRelation = "disjoint"
	CaptureWindowsUndetermined CaptureWindowRelation = "undetermined"
)

// compareCaptureWindows compares declared time bounds without using observed
// record timestamps to fill missing request metadata.
func compareCaptureWindows(before, after InputScope) CaptureWindowRelation {
	if !before.FlowSupplied || !after.FlowSupplied {
		return ""
	}
	a, b := before.FlowCapture, after.FlowCapture
	if a == nil || b == nil {
		return CaptureWindowsUndetermined
	}
	aStart, aStartErr := time.Parse(time.RFC3339Nano, a.Since)
	aEnd, aEndErr := time.Parse(time.RFC3339Nano, a.Until)
	bStart, bStartErr := time.Parse(time.RFC3339Nano, b.Since)
	bEnd, bEndErr := time.Parse(time.RFC3339Nano, b.Until)
	if (aEndErr == nil && bStartErr == nil && aEnd.Before(bStart)) ||
		(bEndErr == nil && aStartErr == nil && bEnd.Before(aStart)) {
		return CaptureWindowsDisjoint
	}
	if aStartErr != nil || aEndErr != nil || bStartErr != nil || bEndErr != nil {
		return CaptureWindowsUndetermined
	}
	if aStart.Equal(bStart) && aEnd.Equal(bEnd) {
		return CaptureWindowsSame
	}
	return CaptureWindowsOverlap
}

type FlowFilterCounts struct {
	Allowlist int `json:"allowlist"`
	Denylist  int `json:"denylist"`
}

func readFlowCaptureScope(file string, data []byte) (*FlowCaptureScope, error) {
	if file != "" {
		if data != nil {
			return nil, fmt.Errorf("provide one source of Hubble capture scope")
		}
		var err error
		data, err = manifest.ReadBounded(file, maxFlowCaptureBytes)
		if err != nil {
			return nil, err
		}
	}
	if len(data) > maxFlowCaptureBytes {
		return nil, fmt.Errorf("Hubble capture scope exceeds size limit")
	}
	var scope *FlowCaptureScope
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	decoder.DisallowUnknownFields()
	if decoder.Decode(&scope) != nil || scope == nil || decoder.Decode(new(any)) != io.EOF || scope.RedactedFilters != nil {
		return nil, fmt.Errorf("invalid Hubble capture scope JSON")
	}
	if scope.SourceNamespace != "" && len(validation.IsDNS1123Label(scope.SourceNamespace)) > 0 {
		return nil, fmt.Errorf("Hubble capture source_namespace must be a Kubernetes namespace label")
	}
	var start, end time.Time
	for _, bound := range []struct {
		field string
		text  *string
		stamp *time.Time
	}{{"since", &scope.Since, &start}, {"until", &scope.Until, &end}} {
		if *bound.text != "" {
			t, err := time.Parse(time.RFC3339Nano, *bound.text)
			if err != nil {
				return nil, fmt.Errorf("Hubble capture %s must be an RFC 3339 timestamp", bound.field)
			}
			*bound.stamp, *bound.text = t, t.UTC().Format(time.RFC3339Nano)
		}
	}
	switch {
	case scope.Since != "" && scope.Until != "" && end.Before(start):
		return nil, fmt.Errorf("Hubble capture until precedes since")
	case scope.Number < 0 || scope.First && scope.Number == 0:
		return nil, fmt.Errorf("Hubble capture first requires a positive number")
	case scope.Number > 0 && (scope.Since != "" || scope.Until != ""):
		return nil, fmt.Errorf("Hubble capture number and time bounds are mutually exclusive")
	}
	for _, list := range [][]map[string]any{scope.Allowlist, scope.Denylist} {
		for _, filter := range list {
			if filter == nil {
				return nil, fmt.Errorf("Hubble capture filters must be JSON objects")
			}
		}
	}
	return scope, nil
}

func checkFlowCaptureScope(scope *InputScope) {
	if source := scope.FlowCapture.SourceNamespace; source != "" && scope.Namespace != "" && source != scope.Namespace {
		scope.CoverageIssues = append(scope.CoverageIssues, "flow_source_namespace_differs_from_review_scope")
	}
	first, firstErr := time.Parse(time.RFC3339Nano, scope.FirstObserved)
	last, lastErr := time.Parse(time.RFC3339Nano, scope.LastObserved)
	start, startErr := time.Parse(time.RFC3339Nano, scope.FlowCapture.Since)
	end, endErr := time.Parse(time.RFC3339Nano, scope.FlowCapture.Until)
	if (firstErr == nil && startErr == nil && first.Before(start)) ||
		(lastErr == nil && endErr == nil && last.After(end)) {
		scope.CoverageIssues = append(scope.CoverageIssues, "flow_observations_outside_requested_window")
	}
}
