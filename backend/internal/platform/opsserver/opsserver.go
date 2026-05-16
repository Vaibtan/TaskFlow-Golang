// Package opsserver is the shared operational HTTP surface for the
// non-API binaries (collab gateway, worker): a liveness probe, a
// dependency-aware readiness probe, and a Prometheus metrics endpoint.
package opsserver

import (
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// New builds the ops handler. readiness is the dependency probe used by
// /readyz; a nil probe means always ready.
func New(registry *prometheus.Registry, readiness func() error) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writePlain(w, http.StatusOK, "ok")
	})

	mux.HandleFunc("/readyz", func(w http.ResponseWriter, _ *http.Request) {
		if readiness != nil {
			if err := readiness(); err != nil {
				writePlain(w, http.StatusServiceUnavailable, err.Error())
				return
			}
		}
		writePlain(w, http.StatusOK, "ready")
	})

	mux.Handle("/metrics", promhttp.HandlerFor(registry, promhttp.HandlerOpts{}))
	return mux
}

func writePlain(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}
