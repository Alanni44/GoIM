package observability

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMetricsRecordsCriticalTransitions(t *testing.T) {
	metrics := NewMetrics()
	metrics.ConnectionOpened()
	metrics.SendAccepted()
	metrics.SendRejected()
	metrics.TransactionDuration(0.025)
	metrics.OutboxBacklog(4)
	metrics.PushDelivered()
	metrics.PushFailed()
	metrics.SlowConsumerDisconnected()
	metrics.ConnectionClosed()

	recorder := httptest.NewRecorder()
	metrics.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("metrics status = %d, want %d", recorder.Code, http.StatusOK)
	}
	for _, name := range []string{"gateway_connections_active 0", "gateway_connections_opened_total 1", "gateway_connections_closed_total 1", "gateway_send_accepted_total 1", "gateway_send_rejected_total 1", "message_transaction_duration_seconds_bucket{le=\"0.025\"} 1", "message_transaction_duration_seconds_bucket{le=\"+Inf\"} 1", "message_transaction_duration_seconds_count 1", "outbox_backlog 4", "push_delivery_success_total 1", "push_delivery_failure_total 1", "gateway_slow_consumer_disconnects_total 1", "go_goroutines", "go_memstats_heap_alloc_bytes"} {
		if !strings.Contains(recorder.Body.String(), name) {
			t.Errorf("metrics response missing %q:\n%s", name, recorder.Body.String())
		}
	}
}

func TestHealthReturnsServiceUnavailableWhenProbeFails(t *testing.T) {
	health := NewHealth(func(r *http.Request) error { return assertErr{} })
	recorder := httptest.NewRecorder()
	health.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("health status = %d, want %d", recorder.Code, http.StatusServiceUnavailable)
	}
}

type assertErr struct{}

func (assertErr) Error() string { return "unavailable" }
