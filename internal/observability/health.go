package observability

import (
	"context"
	"net/http"
	"time"
)

// Probe checks a required dependency. A non-nil error makes health unavailable.
type Probe func(context.Context) error

// Bounded prevents a failed dependency from indefinitely consuming a health
// request. Probes must only inspect readiness and never mutate dependency state.
func Bounded(timeout time.Duration, probe Probe) Probe {
	return func(ctx context.Context) error {
		probeCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		return probe(probeCtx)
	}
}

// Health serves readiness based on all required dependency probes.
type Health struct{ probes []Probe }

func NewHealth(probes ...func(*http.Request) error) *Health {
	converted := make([]Probe, 0, len(probes))
	for _, probe := range probes {
		p := probe
		converted = append(converted, func(ctx context.Context) error { return p((&http.Request{}).WithContext(ctx)) })
	}
	return &Health{probes: converted}
}

func NewHealthWithProbes(probes ...Probe) *Health { return &Health{probes: probes} }

func (h *Health) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	for _, probe := range h.probes {
		if err := probe(r.Context()); err != nil {
			http.Error(w, "dependency unavailable", http.StatusServiceUnavailable)
			return
		}
	}
	w.WriteHeader(http.StatusOK)
}

// Handler exposes standard operational endpoints while forwarding all other
// requests to application.
func Handler(application http.Handler, metrics *Metrics, health *Health) http.Handler {
	if metrics == nil {
		metrics = NewMetrics()
	}
	if health == nil {
		health = NewHealth()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/metrics":
			metrics.ServeHTTP(w, r)
		case "/healthz":
			health.ServeHTTP(w, r)
		default:
			application.ServeHTTP(w, r)
		}
	})
}
