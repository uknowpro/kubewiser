package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestReviewMetricsSeparateMissingAndFailed(t *testing.T) {
	m := &Metrics{}
	s := metricSnapshot{complete: true}
	observed := metav1.NewTime(time.Unix(100, 0))
	s.add(Status{LastAttempt: observed, LastSuccess: &observed, GateBlocking: 2})
	s.add(Status{LastAttempt: observed, Counts: map[string]int{"needs_target_evidence": 1},
		Conditions: []metav1.Condition{{Type: "Ready", Status: metav1.ConditionFalse, Reason: "EvidenceMissing"}}})
	s.add(Status{})
	m.attempt(true)
	m.publish(s)
	recorder := httptest.NewRecorder()
	m.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	for _, value := range []string{"kubewiser_review_requests 3", "kubewiser_review_pending 1", "kubewiser_review_missing_inputs 1",
		"kubewiser_review_missing_evidence 1", "kubewiser_review_blocking_decisions 2", "kubewiser_review_oldest_success_timestamp_seconds 0",
		"kubewiser_review_latest_success_timestamp_seconds 100", "kubewiser_review_failures_total 1", "kubewiser_review_sync_success 1"} {
		if !strings.Contains(recorder.Body.String(), value) {
			t.Fatalf("missing %q in %s", value, recorder.Body.String())
		}
	}
	m.syncFailed()
	recorder = httptest.NewRecorder()
	m.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if !strings.Contains(recorder.Body.String(), "kubewiser_review_sync_success 0") {
		t.Fatal("lost sync failure")
	}
}
