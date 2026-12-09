package network

import (
	"context"
	"slices"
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

func TestCompareCaptureScopeDifferences(t *testing.T) {
	for _, tc := range []struct {
		name, before, after string
		want                []CaptureScopeDifference
	}{
		{"different known identities", `{"cluster_id":"inventory/a","source_namespace":"one"}`,
			`{"source_namespace":"two","cluster_id":"inventory/b"}`, []CaptureScopeDifference{CaptureClusterChanged, CaptureSourceNamespaceChanged}},
		{"unordered filter objects, keys and duplicates", `{"allowlist":[{"a":1,"b":2},{"c":[3,4]}]}`,
			`{"allowlist":[{"c":[3,4]},{"b":2,"a":1},{"c":[3,4]}]}`, nil},
		{"same-sized but different filters", `{"allowlist":[{"a":[1,2]}],"denylist":[{"b":true}]}`,
			`{"allowlist":[{"a":[2,1]}],"denylist":[{"b":false}]}`, []CaptureScopeDifference{CaptureAllowlistChanged, CaptureDenylistChanged}},
		{"declared empty and declared nonempty", `{"allowlist":[]}`, `{"allowlist":[{}]}`, []CaptureScopeDifference{CaptureAllowlistChanged}},
		{"unknown metadata does not establish a difference", `{}`,
			`{"source_namespace":"demo","cluster_id":"inventory/demo","number":5,"allowlist":[],"denylist":[{}]}`, nil},
		{"different direction for same count", `{"number":5,"first":true}`, `{"number":5}`, []CaptureScopeDifference{CaptureRecordSelectionChanged}},
		{"different counts", `{"number":5}`, `{"number":7}`, []CaptureScopeDifference{CaptureRecordSelectionChanged}},
		{"record limit and time range", `{"number":5}`, `{"since":"2026-11-24T00:00:00Z"}`, []CaptureScopeDifference{CaptureRecordSelectionChanged}},
		{"missing flow file", `{"number":5}`, "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scope := func(raw string) InputScope {
				t.Helper()
				if raw == "" {
					return InputScope{}
				}
				capture, err := readFlowCaptureScope("", []byte(raw))
				if err != nil {
					t.Fatal(err)
				}
				return InputScope{FlowSupplied: true, FlowCapture: capture}
			}
			a, b := scope(tc.before), scope(tc.after)
			for _, got := range [][]CaptureScopeDifference{compareCaptureScopes(a, b), compareCaptureScopes(b, a)} {
				if !slices.Equal(got, tc.want) {
					t.Fatalf("capture differences %v, want %v", got, tc.want)
				}
			}
		})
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
