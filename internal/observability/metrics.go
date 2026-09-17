package observability

import (
	"fmt"
	"net/http"
	"runtime"
	"strings"
	"sync/atomic"

	"github.com/gin-gonic/gin"
)

// Metrics is a small, dependency-free Prometheus text exposition registry. It
// deliberately owns its counters, allowing every service to expose the same
// metric names without registering process-global collectors repeatedly.
type Metrics struct {
	activeConnections  atomic.Int64
	connectionsOpened  atomic.Uint64
	connectionsClosed  atomic.Uint64
	sendsAccepted      atomic.Uint64
	sendsRejected      atomic.Uint64
	transactions       atomic.Uint64
	transactionNanos   atomic.Uint64
	transactionBuckets [7]atomic.Uint64
	outboxBacklog      atomic.Int64
	pushSuccess        atomic.Uint64
	pushFailure        atomic.Uint64
	slowDisconnects    atomic.Uint64
}

func NewMetrics() *Metrics { return &Metrics{} }

func (m *Metrics) ConnectionOpened() { m.activeConnections.Add(1); m.connectionsOpened.Add(1) }
func (m *Metrics) ConnectionClosed() { m.activeConnections.Add(-1); m.connectionsClosed.Add(1) }
func (m *Metrics) SendAccepted()     { m.sendsAccepted.Add(1) }
func (m *Metrics) SendRejected()     { m.sendsRejected.Add(1) }
func (m *Metrics) TransactionDuration(seconds float64) {
	if seconds > 0 {
		m.transactionNanos.Add(uint64(seconds * 1e9))
	}
	m.transactions.Add(1)
	for index, bound := range transactionHistogramBuckets {
		if seconds <= bound {
			m.transactionBuckets[index].Add(1)
		}
	}
}

var transactionHistogramBuckets = [...]float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.5, 1}

func (m *Metrics) OutboxBacklog(count int)   { m.outboxBacklog.Store(int64(count)) }
func (m *Metrics) PushDelivered()            { m.pushSuccess.Add(1) }
func (m *Metrics) PushFailed()               { m.pushFailure.Add(1) }
func (m *Metrics) SlowConsumerDisconnected() { m.slowDisconnects.Add(1) }

// ServeHTTP exports the Prometheus text format without a global registry.
func (m *Metrics) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", prometheusContentType)
	_, _ = w.Write([]byte(m.Render()))
}

const prometheusContentType = "text/plain; version=0.0.4; charset=utf-8"

// ServeGin exports the Prometheus text format through Gin.
func (m *Metrics) ServeGin(c *gin.Context) {
	c.Data(http.StatusOK, prometheusContentType, []byte(m.Render()))
}

// Render returns the metrics in a stable Prometheus text exposition order.
func (m *Metrics) Render() string {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	seconds := float64(m.transactionNanos.Load()) / 1e9
	lines := []string{
		fmt.Sprintf("gateway_connections_active %d", m.activeConnections.Load()),
		fmt.Sprintf("gateway_connections_opened_total %d", m.connectionsOpened.Load()),
		fmt.Sprintf("gateway_connections_closed_total %d", m.connectionsClosed.Load()),
		fmt.Sprintf("gateway_send_accepted_total %d", m.sendsAccepted.Load()),
		fmt.Sprintf("gateway_send_rejected_total %d", m.sendsRejected.Load()),
		fmt.Sprintf("outbox_backlog %d", m.outboxBacklog.Load()),
		fmt.Sprintf("push_delivery_success_total %d", m.pushSuccess.Load()),
		fmt.Sprintf("push_delivery_failure_total %d", m.pushFailure.Load()),
		fmt.Sprintf("gateway_slow_consumer_disconnects_total %d", m.slowDisconnects.Load()),
		fmt.Sprintf("go_goroutines %d", runtime.NumGoroutine()),
		fmt.Sprintf("go_memstats_heap_alloc_bytes %d", mem.HeapAlloc),
	}
	for index, bound := range transactionHistogramBuckets {
		lines = append(lines, fmt.Sprintf("message_transaction_duration_seconds_bucket{le=\"%g\"} %d", bound, m.transactionBuckets[index].Load()))
	}
	lines = append(lines, fmt.Sprintf("message_transaction_duration_seconds_bucket{le=\"+Inf\"} %d", m.transactions.Load()), fmt.Sprintf("message_transaction_duration_seconds_count %d", m.transactions.Load()), fmt.Sprintf("message_transaction_duration_seconds_sum %g", seconds))
	return strings.Join(lines, "\n") + "\n"
}
