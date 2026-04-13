package metrics

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	chiMiddleware "github.com/go-chi/chi/v5/middleware"
	"github.com/prometheus/client_golang/prometheus"
)

func TestMetricsExposeHTTPInstrumentation(t *testing.T) {
	t.Parallel()

	registry := prometheus.NewRegistry()
	instrumentation := New(WithRegistry(registry))

	router := chi.NewRouter()
	router.Use(instrumentation.Middleware)
	router.Handle("/metrics", instrumentation.Handler())
	router.Get("/teapot", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})

	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/teapot", nil))

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", recorder.Code)
	}

	body := recorder.Body.String()
	if !strings.Contains(body, `taskflow_http_requests_total{method="GET",route="/teapot",status_class="4xx"} 1`) {
		t.Fatalf("expected request counter in metrics output, got %s", body)
	}
	if !strings.Contains(body, `taskflow_http_request_duration_seconds_bucket{method="GET",route="/teapot",le="0.1"}`) {
		t.Fatalf("expected request duration histogram in metrics output, got %s", body)
	}
	if !strings.Contains(body, `taskflow_http_in_flight_requests`) {
		t.Fatalf("expected in-flight gauge in metrics output, got %s", body)
	}
}

func TestMetricsNormalizeChiRoutePatterns(t *testing.T) {
	t.Parallel()

	registry := prometheus.NewRegistry()
	instrumentation := New(WithRegistry(registry))

	router := chi.NewRouter()
	router.Use(instrumentation.Middleware)
	router.Handle("/metrics", instrumentation.Handler())
	router.Get("/projects/{id}", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/projects/123", nil))

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	body := recorder.Body.String()
	if strings.Contains(body, `/projects/123`) {
		t.Fatalf("expected route labels to be normalized, got %s", body)
	}
	if !strings.Contains(body, `route="/projects/{id}"`) {
		t.Fatalf("expected normalized chi route pattern in metrics output, got %s", body)
	}
}

func TestMetricsCaptureRecoveredPanics(t *testing.T) {
	t.Parallel()

	registry := prometheus.NewRegistry()
	instrumentation := New(WithRegistry(registry))

	router := chi.NewRouter()
	router.Use(instrumentation.Middleware)
	router.Use(chiMiddleware.Recoverer)
	router.Handle("/metrics", instrumentation.Handler())
	router.Get("/panic", func(http.ResponseWriter, *http.Request) {
		panic("boom")
	})

	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/panic", nil))

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	body := recorder.Body.String()
	if !strings.Contains(body, `taskflow_http_requests_total{method="GET",route="/panic",status_class="5xx"} 1`) {
		t.Fatalf("expected recovered panic request counter in metrics output, got %s", body)
	}
}

func TestMetricsExposeDatabasePoolStats(t *testing.T) {
	t.Parallel()

	registry := prometheus.NewRegistry()
	instrumentation := New(
		WithRegistry(registry),
		WithDBStatsProvider(fakeDBStatsProvider{
			stats: DBStats{
				AcquiredConns:   3,
				IdleConns:       7,
				MaxConns:        10,
				AcquireCount:    42,
				AcquireDuration: 3 * time.Second,
			},
		}),
	)

	recorder := httptest.NewRecorder()
	handler := instrumentation.Handler()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", recorder.Code)
	}

	body := recorder.Body.String()
	expected := []string{
		`taskflow_db_pool_acquired_connections 3`,
		`taskflow_db_pool_idle_connections 7`,
		`taskflow_db_pool_max_connections 10`,
		`taskflow_db_pool_acquire_count_total 42`,
		`taskflow_db_pool_acquire_duration_seconds_total 3`,
	}
	for _, fragment := range expected {
		if !strings.Contains(body, fragment) {
			t.Fatalf("expected %q in metrics output, got %s", fragment, body)
		}
	}
}

type fakeDBStatsProvider struct {
	stats DBStats
}

func (f fakeDBStatsProvider) Stats() DBStats {
	return f.stats
}
