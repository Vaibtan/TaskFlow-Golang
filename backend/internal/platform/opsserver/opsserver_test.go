package opsserver_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/opsserver"
	"github.com/prometheus/client_golang/prometheus"
)

func TestHealthzAlwaysOK(t *testing.T) {
	handler := opsserver.New(prometheus.NewRegistry(), nil)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 from /healthz, got %d", rec.Code)
	}
}

func TestReadyzReflectsReadinessProbe(t *testing.T) {
	ready := false
	handler := opsserver.New(prometheus.NewRegistry(), func() error {
		if !ready {
			return errors.New("dependency down")
		}
		return nil
	})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 while not ready, got %d", rec.Code)
	}

	ready = true
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 once ready, got %d", rec.Code)
	}
}

func TestMetricsExposesRegistry(t *testing.T) {
	registry := prometheus.NewRegistry()
	counter := prometheus.NewCounter(prometheus.CounterOpts{Name: "taskflow_test_counter", Help: "test"})
	registry.MustRegister(counter)
	counter.Inc()

	handler := opsserver.New(registry, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 from /metrics, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "taskflow_test_counter") {
		t.Fatalf("expected metrics body to expose registered counter, got: %s", rec.Body.String())
	}
}
