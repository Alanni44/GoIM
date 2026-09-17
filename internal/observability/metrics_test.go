package observability

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"goim/internal/transport/httpapi"
)

func TestNewRouterServesOperationalEndpointsAndReturnsNotFoundForOtherPaths(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := NewRouter(NewMetrics(), NewHealth())
	if router == nil {
		t.Fatal("NewRouter returned nil")
	}

	for _, request := range []*http.Request{
		httptest.NewRequest(http.MethodGet, "/healthz", nil),
		httptest.NewRequest(http.MethodGet, "/metrics", nil),
		httptest.NewRequest(http.MethodGet, "/missing", nil),
	} {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		want := http.StatusOK
		if request.URL.Path == "/missing" {
			want = http.StatusNotFound
		}
		if recorder.Code != want {
			t.Errorf("%s status = %d, want %d", request.URL.Path, recorder.Code, want)
		}
	}
}

func TestRegisterRoutesPreservesApplicationRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/application", func(c *gin.Context) { c.String(http.StatusAccepted, "application") })
	RegisterRoutes(router, NewMetrics(), NewHealth())

	for _, test := range []struct {
		path string
		code int
		body string
	}{
		{path: "/application", code: http.StatusAccepted, body: "application"},
		{path: "/healthz", code: http.StatusOK},
		{path: "/metrics", code: http.StatusOK},
	} {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, test.path, nil))
		if recorder.Code != test.code {
			t.Errorf("%s status = %d, want %d", test.path, recorder.Code, test.code)
		}
		if test.body != "" && recorder.Body.String() != test.body {
			t.Errorf("%s body = %q, want %q", test.path, recorder.Body.String(), test.body)
		}
	}
}

func TestOperationalRoutesDoNotRedirectTrailingSlashes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for name, router := range map[string]*gin.Engine{
		"operational router": NewRouter(NewMetrics(), NewHealth()),
		"API router":         httpapi.NewRouter(nil, nil, nil),
	} {
		if name == "API router" {
			RegisterRoutes(router, NewMetrics(), NewHealth())
		}
		for _, requestPath := range []string{"/healthz/", "/metrics/"} {
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, requestPath, nil))
			if recorder.Code != http.StatusNotFound {
				t.Errorf("%s %s status = %d, want %d", name, requestPath, recorder.Code, http.StatusNotFound)
			}
		}
	}
}

func TestHealthGinHandlerReturnsDependencyUnavailable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := NewRouter(NewMetrics(), NewHealth(func(r *http.Request) error { return assertErr{} }))
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("health status = %d, want %d", recorder.Code, http.StatusServiceUnavailable)
	}
	if recorder.Body.String() != "dependency unavailable\n" {
		t.Fatalf("health body = %q", recorder.Body.String())
	}
}

func TestOperationalRoutesMatchServeMuxAcrossMethodsAndKeepGatewayFallbackOut(t *testing.T) {
	gin.SetMode(gin.TestMode)
	metrics := NewMetrics()
	health := NewHealth(func(*http.Request) error { return assertErr{} })
	baseline := http.NewServeMux()
	baseline.Handle("/metrics", http.HandlerFunc(metrics.ServeHTTP))
	baseline.Handle("/healthz", http.HandlerFunc(health.ServeHTTP))

	router := gin.New()
	RegisterRoutes(router, metrics, health)
	router.NoRoute(func(c *gin.Context) { c.String(http.StatusTeapot, "gateway fallback") })

	for _, testCase := range []struct {
		method string
		path   string
	}{
		{http.MethodHead, "/metrics"},
		{http.MethodPost, "/metrics"},
		{"PROPFIND", "/metrics"},
		{http.MethodHead, "/healthz"},
		{http.MethodPost, "/healthz"},
		{"PROPFIND", "/healthz"},
	} {
		t.Run(testCase.method+" "+testCase.path, func(t *testing.T) {
			request := httptest.NewRequest(testCase.method, testCase.path, nil)
			want := httptest.NewRecorder()
			baseline.ServeHTTP(want, request)

			got := httptest.NewRecorder()
			router.ServeHTTP(got, request)
			if got.Code != want.Code || got.Header().Get("Content-Type") != want.Header().Get("Content-Type") || got.Header().Get("X-Content-Type-Options") != want.Header().Get("X-Content-Type-Options") {
				t.Fatalf("%s %s got status=%d body=%q Content-Type=%q X-Content-Type-Options=%q; want status=%d body=%q Content-Type=%q X-Content-Type-Options=%q", testCase.method, testCase.path, got.Code, got.Body.String(), got.Header().Get("Content-Type"), got.Header().Get("X-Content-Type-Options"), want.Code, want.Body.String(), want.Header().Get("Content-Type"), want.Header().Get("X-Content-Type-Options"))
			}
			if testCase.path == "/healthz" && got.Body.String() != want.Body.String() {
				t.Fatalf("%s %s body = %q, want %q", testCase.method, testCase.path, got.Body.String(), want.Body.String())
			}
			if testCase.path == "/metrics" && !strings.Contains(got.Body.String(), "gateway_connections_active 0\n") {
				t.Fatalf("%s %s did not produce metrics output: %q", testCase.method, testCase.path, got.Body.String())
			}
			if got.Code == http.StatusTeapot {
				t.Fatal("operational request reached gateway fallback")
			}
		})
	}
}

func TestOperationalRoutesClearAllowOnAPIExtendedMethod(t *testing.T) {
	gin.SetMode(gin.TestMode)
	health := NewHealth(func(*http.Request) error { return assertErr{} })
	baseline := http.NewServeMux()
	baseline.Handle("/healthz", http.HandlerFunc(health.ServeHTTP))

	router := httpapi.NewRouter(nil, nil, nil)
	RegisterRoutes(router, NewMetrics(), health)
	router.NoRoute(func(c *gin.Context) { c.String(http.StatusTeapot, "gateway fallback") })

	request := httptest.NewRequest("PROPFIND", "/healthz", nil)
	want := httptest.NewRecorder()
	baseline.ServeHTTP(want, request)
	got := httptest.NewRecorder()
	router.ServeHTTP(got, request)
	if got.Code != want.Code || got.Body.String() != want.Body.String() || got.Header().Get("Content-Type") != want.Header().Get("Content-Type") || got.Header().Get("X-Content-Type-Options") != want.Header().Get("X-Content-Type-Options") {
		t.Fatalf("got status=%d body=%q Content-Type=%q X-Content-Type-Options=%q; want status=%d body=%q Content-Type=%q X-Content-Type-Options=%q", got.Code, got.Body.String(), got.Header().Get("Content-Type"), got.Header().Get("X-Content-Type-Options"), want.Code, want.Body.String(), want.Header().Get("Content-Type"), want.Header().Get("X-Content-Type-Options"))
	}
	if got.Header().Get("Allow") != "" {
		t.Fatalf("Allow = %q, want empty as in ServeMux", got.Header().Get("Allow"))
	}
}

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
