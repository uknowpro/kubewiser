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
