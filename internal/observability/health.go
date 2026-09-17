package observability

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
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

// ServeGin exposes readiness through Gin while preserving probe request
// contexts and the legacy HTTP response contract.
func (h *Health) ServeGin(c *gin.Context) {
	for _, probe := range h.probes {
		if err := probe(c.Request.Context()); err != nil {
			c.Header("X-Content-Type-Options", "nosniff")
			c.String(http.StatusServiceUnavailable, "dependency unavailable\n")
			return
		}
	}
	c.Status(http.StatusOK)
}

// NewRouter creates a Gin engine containing only operational endpoints.
func NewRouter(metrics *Metrics, health *Health) *gin.Engine {
	router := gin.New()
	router.RedirectTrailingSlash = false
	router.NoRoute(serveMuxNotFound)
	router.NoMethod(serveMuxMethodNotAllowed)
	RegisterRoutes(router, metrics, health)
	return router
}

// RegisterRoutes adds operational endpoints to an existing Gin engine.
func RegisterRoutes(router *gin.Engine, metrics *Metrics, health *Health) {
	if metrics == nil {
		metrics = NewMetrics()
	}
	if health == nil {
		health = NewHealth()
	}
	router.Use(func(c *gin.Context) {
		switch c.Request.URL.Path {
		case "/metrics":
			c.Writer.Header().Del("Allow")
			metrics.ServeGin(c)
			c.Abort()
		case "/healthz":
			c.Writer.Header().Del("Allow")
			health.ServeGin(c)
			c.Abort()
		}
	})
	router.Any("/metrics", metrics.ServeGin)
	router.Any("/healthz", health.ServeGin)
}

func serveMuxNotFound(c *gin.Context) {
	http.NotFound(c.Writer, c.Request)
	c.Abort()
}

func serveMuxMethodNotAllowed(c *gin.Context) {
	http.Error(c.Writer, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
	c.Abort()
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
