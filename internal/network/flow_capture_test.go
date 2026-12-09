package network

import (
	"context"
	"strings"
	"testing"
)

func TestFlowCaptureScopeValidation(t *testing.T) {
	for _, tc := range []struct{ name, payload, reason string }{
		{"reversed", `{"since":"2026-11-24T00:00:01Z","until":"2026-11-24T00:00:00Z"}`, "until precedes since"},
		{"relative time", `{"since":"30m"}`, "RFC 3339"},
		{"number with time", `{"number":10,"since":"2026-11-24T00:00:00Z"}`, "mutually exclusive"},
		{"first without number", `{"first":true}`, "positive number"},
		{"bad filter", `{"allowlist":[null]}`, "filters must be JSON objects"},
		{"unknown field", `{"local_file":"ignored"}`, "invalid Hubble capture scope JSON"},
		{"invalid cluster label", `{"cluster_id":"two\nlines"}`, "cluster ID must be single-line"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := readFlowCaptureScope("", []byte(tc.payload))
			if err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("expected %q, got %v", tc.reason, err)
			}
		})
	}
	_, err := Inspect(context.Background(), EnvironmentInput{CaptureData: []byte(`{}`)})
	if err == nil || !strings.Contains(err.Error(), "requires saved flows") {
		t.Fatalf("expected missing flow evidence error, got %v", err)
	}
}

func TestFlowScopeMismatchWithoutDeclaredPath(t *testing.T) {
	scope := InputScope{FlowSupplied: true, CoverageIssues: []string{FlowCaptureClusterMismatch}}
	state, verdicts := observationState(scope, nil)
	if state != "flow_source_scope_mismatch" || verdicts != nil {
		t.Fatalf("missing path with conflicting flow scope: %q, %+v", state, verdicts)
	}
}

func TestCompareCaptureWindows(t *testing.T) {
	window := func(since, until string) InputScope {
		return InputScope{FlowSupplied: true, FlowCapture: &FlowCaptureScope{Since: since, Until: until}}
	}
	midnight := "2026-11-24T00:00:00Z"
	one := "2026-11-24T00:00:01Z"
	two := "2026-11-24T00:00:02Z"
	three := "2026-11-24T00:00:03Z"
	first := window(midnight, one)
	for _, test := range []struct {
		name   string
		other  InputScope
		expect CaptureWindowRelation
	}{
		{"same instant with offset", window("2026-11-24T09:00:00+09:00", "2026-11-24T09:00:01+09:00"), CaptureWindowsSame},
		{"overlap", window("2026-11-24T00:00:00.5Z", two), CaptureWindowsOverlap},
		{"shared endpoint", window(one, two), CaptureWindowsOverlap},
		{"reversed bounds are undetermined", window(three, two), CaptureWindowsUndetermined},
		{"separated by a nanosecond", window("2026-11-24T00:00:01.000000001Z", three), CaptureWindowsDisjoint},
		{"one bound proves separation", window(two, ""), CaptureWindowsDisjoint},
		{"unbounded overlap cannot be established", window("", two), CaptureWindowsUndetermined},
		{"record count has no time bounds", InputScope{FlowSupplied: true, FlowCapture: &FlowCaptureScope{Number: 10}}, CaptureWindowsUndetermined},
		{"saved capture without metadata", InputScope{FlowSupplied: true}, CaptureWindowsUndetermined},
		{"missing saved flows", InputScope{}, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, pair := range [][2]InputScope{{first, test.other}, {test.other, first}} {
				if got := compareCaptureWindows(pair[0], pair[1]); got != test.expect {
					t.Fatalf("capture relation %q, want %q", got, test.expect)
				}
			}
		})
	}
}
