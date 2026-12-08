package controller

import (
	"fmt"
	"net/http"
	"sync"
	"time"

	apimeta "k8s.io/apimachinery/pkg/api/meta"
)

type metricSnapshot struct {
	complete        bool
	requests        int
	pending         int
	missingInputs   int
	missingEvidence int
	blocking        int
	oldestSuccess   int64
	latestSuccess   int64
}

func (m *metricSnapshot) add(s Status) {
	m.requests++
	if s.LastAttempt.IsZero() {
		m.pending++
	}
	if ready := apimeta.FindStatusCondition(s.Conditions, "Ready"); ready != nil && ready.Reason == "EvidenceMissing" {
		m.missingInputs++
	}
	m.missingEvidence += s.Counts["needs_target_evidence"] + s.Counts["cannot_compare"] + s.Counts["required_missing"]
	m.blocking += s.GateBlocking
	var stamp int64
	if s.LastSuccess != nil && !s.LastSuccess.IsZero() {
		stamp = s.LastSuccess.Unix()
	}
	if m.requests == 1 || stamp < m.oldestSuccess {
		m.oldestSuccess = stamp
	}
	if stamp > m.latestSuccess {
		m.latestSuccess = stamp
	}
}

type Metrics struct {
	mu                sync.Mutex
	snapshot          metricSnapshot
	syncOK            bool
	attempts          uint64
	completed         uint64
	failures          uint64
	evaluations       uint64
	evaluationSeconds float64
}

func (m *Metrics) publish(snapshot metricSnapshot) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if snapshot.complete {
		m.snapshot = snapshot
	}
	m.syncOK = snapshot.complete
}

func (m *Metrics) syncFailed() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.syncOK = false
}

func (m *Metrics) attempt(reason string, duration time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.attempts++
	switch reason {
	case "ReviewComplete":
		m.completed++
	case "ReviewFailed", "InvalidSpec":
		m.failures++
	}
	if reason != "InvalidSpec" {
		m.evaluations++
		m.evaluationSeconds += duration.Seconds()
	}
}

func (m *Metrics) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/metrics" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "GET required", http.StatusMethodNotAllowed)
		return
	}
	m.mu.Lock()
	s, syncOK := m.snapshot, m.syncOK
	attempts, completed, failures := m.attempts, m.completed, m.failures
	evaluations, evaluationSeconds := m.evaluations, m.evaluationSeconds
	m.mu.Unlock()
	ok := 0
	if syncOK {
		ok = 1
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	fmt.Fprintf(w, "# TYPE kubewiser_review_requests gauge\nkubewiser_review_requests %d\n", s.requests)
	fmt.Fprintf(w, "# TYPE kubewiser_review_pending gauge\nkubewiser_review_pending %d\n", s.pending)
	fmt.Fprintf(w, "# TYPE kubewiser_review_missing_inputs gauge\nkubewiser_review_missing_inputs %d\n", s.missingInputs)
	fmt.Fprintf(w, "# TYPE kubewiser_review_blocking_decisions gauge\nkubewiser_review_blocking_decisions %d\n", s.blocking)
	fmt.Fprintf(w, "# TYPE kubewiser_review_missing_evidence gauge\nkubewiser_review_missing_evidence %d\n", s.missingEvidence)
	fmt.Fprintf(w, "# TYPE kubewiser_review_oldest_success_timestamp_seconds gauge\nkubewiser_review_oldest_success_timestamp_seconds %d\n", s.oldestSuccess)
	fmt.Fprintf(w, "# TYPE kubewiser_review_latest_success_timestamp_seconds gauge\nkubewiser_review_latest_success_timestamp_seconds %d\n", s.latestSuccess)
	fmt.Fprintf(w, "# TYPE kubewiser_review_sync_success gauge\nkubewiser_review_sync_success %d\n", ok)
	fmt.Fprintf(w, "# TYPE kubewiser_review_attempts_total counter\nkubewiser_review_attempts_total %d\n", attempts)
	fmt.Fprintf(w, "# TYPE kubewiser_review_failures_total counter\nkubewiser_review_failures_total %d\n", failures)
	fmt.Fprintf(w, "# TYPE kubewiser_review_completed_total counter\nkubewiser_review_completed_total %d\n", completed)
	fmt.Fprintf(w, "# TYPE kubewiser_review_evaluation_duration_seconds summary\nkubewiser_review_evaluation_duration_seconds_sum %g\nkubewiser_review_evaluation_duration_seconds_count %d\n", evaluationSeconds, evaluations)
}
