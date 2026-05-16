// Command worker is the outbox relay: the single publisher that drains
// the transactional outbox and republishes committed events onto Redis so
// every collab gateway instance can fan them out to subscribers.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/config"
	platformdb "github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/db"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/logger"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/opsserver"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/redisbus"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/relay"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

func main() {
	cfg := config.Load()
	log := logger.New(cfg.Environment)

	rootCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	dbPool, err := platformdb.Connect(rootCtx, cfg.DatabaseURL)
	if err != nil {
		log.Error("worker: connect database failed", slog.Any("error", err))
		os.Exit(1)
	}
	defer dbPool.Close()

	bus, err := redisbus.NewRedisBus(cfg.RedisURL)
	if err != nil {
		log.Error("worker: connect redis failed", slog.Any("error", err))
		os.Exit(1)
	}
	defer bus.Close()

	registry := prometheus.NewRegistry()
	registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)
	metrics := newRelayMetrics(registry)

	relayer := relay.New(dbPool, bus, relay.WithObserver(metrics))

	ready := opsserver.Readiness(rootCtx, 2*time.Second,
		opsserver.Probe{Name: "database", Check: dbPool.Ping},
		opsserver.Probe{Name: "redis", Check: bus.Ping},
	)
	opsSrv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           opsserver.New(registry, ready),
		ReadHeaderTimeout: 10 * time.Second,
	}

	opsErrs := make(chan error, 1)
	go func() {
		log.Info("worker: ops server starting", slog.String("addr", opsSrv.Addr))
		opsErrs <- opsSrv.ListenAndServe()
	}()

	relayDone := make(chan struct{})
	go func() {
		defer close(relayDone)
		err := relayer.Run(rootCtx, pollInterval(), func(err error) {
			log.Error("worker: drain failed", slog.Any("error", err))
		})
		if err != nil && !errors.Is(err, context.Canceled) {
			log.Error("worker: relay loop stopped", slog.Any("error", err))
		}
	}()

	select {
	case err := <-opsErrs:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("worker: ops server failed", slog.Any("error", err))
		}
	case <-rootCtx.Done():
		log.Info("worker: shutdown signal received")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := opsSrv.Shutdown(shutdownCtx); err != nil {
		log.Error("worker: ops server shutdown failed", slog.Any("error", err))
	}
	<-relayDone
}

func pollInterval() time.Duration {
	if raw := os.Getenv("RELAY_POLL_INTERVAL"); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			return d
		}
	}
	return time.Second
}

type relayMetrics struct {
	published prometheus.Counter
	drains    *prometheus.CounterVec
}

func newRelayMetrics(registry *prometheus.Registry) *relayMetrics {
	m := &relayMetrics{
		published: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "taskflow_relay_events_published_total",
			Help: "Total outbox events republished onto the bus.",
		}),
		drains: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "taskflow_relay_drains_total",
			Help: "Total relay drain cycles by result.",
		}, []string{"result"}),
	}
	registry.MustRegister(m.published, m.drains)
	return m
}

func (m *relayMetrics) DrainCompleted(published int) {
	m.drains.WithLabelValues("success").Inc()
	if published > 0 {
		m.published.Add(float64(published))
	}
}

func (m *relayMetrics) DrainFailed() {
	m.drains.WithLabelValues("error").Inc()
}
