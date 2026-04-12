package metrics

import (
	"errors"
	"net/http"
	"time"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
	chiMiddleware "github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type Option func(*config)

type config struct {
	registry        *prometheus.Registry
	dbStatsProvider DBStatsProvider
}

type DomainRecorder interface {
	ObserveAuthAttempt(endpoint, result string)
	ObserveProjectMutation(action, result string)
	ObserveTaskMutation(action, result string)
	ObserveTaskStatusTransition(fromStatus, toStatus string)
}

type Metrics struct {
	registry         *prometheus.Registry
	httpRequests     *prometheus.CounterVec
	httpDuration     *prometheus.HistogramVec
	httpInFlight     prometheus.Gauge
	authAttempts     *prometheus.CounterVec
	projectMutations *prometheus.CounterVec
	taskMutations    *prometheus.CounterVec
	taskTransitions  *prometheus.CounterVec
	dbStatsProvider  DBStatsProvider
}

type DBStats struct {
	AcquiredConns   int32
	IdleConns       int32
	MaxConns        int32
	AcquireCount    int64
	AcquireDuration time.Duration
}

type DBStatsProvider interface {
	Stats() DBStats
}

type DBStatsProviderFunc func() DBStats

func (f DBStatsProviderFunc) Stats() DBStats {
	return f()
}

func WithRegistry(registry *prometheus.Registry) Option {
	return func(cfg *config) {
		if registry != nil {
			cfg.registry = registry
		}
	}
}

func WithDBStatsProvider(provider DBStatsProvider) Option {
	return func(cfg *config) {
		cfg.dbStatsProvider = provider
	}
}

func NewPGXPoolStatsProvider(pool *pgxpool.Pool) DBStatsProvider {
	return DBStatsProviderFunc(func() DBStats {
		stats := pool.Stat()
		return DBStats{
			AcquiredConns:   stats.AcquiredConns(),
			IdleConns:       stats.IdleConns(),
			MaxConns:        stats.MaxConns(),
			AcquireCount:    stats.AcquireCount(),
			AcquireDuration: stats.AcquireDuration(),
		}
	})
}

func New(opts ...Option) *Metrics {
	cfg := config{
		registry: prometheus.NewRegistry(),
	}
	for _, opt := range opts {
		opt(&cfg)
	}

	metrics := &Metrics{
		registry: cfg.registry,
		httpRequests: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "taskflow_http_requests_total",
				Help: "Total number of HTTP requests processed by method, route, and status class.",
			},
			[]string{"method", "route", "status_class"},
		),
		httpDuration: prometheus.NewHistogramVec(
			prometheus.HistogramOpts{
				Name:    "taskflow_http_request_duration_seconds",
				Help:    "HTTP request duration in seconds by method and route.",
				Buckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5},
			},
			[]string{"method", "route"},
		),
		httpInFlight: prometheus.NewGauge(
			prometheus.GaugeOpts{
				Name: "taskflow_http_in_flight_requests",
				Help: "Current number of in-flight HTTP requests.",
			},
		),
		authAttempts: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "taskflow_auth_attempts_total",
				Help: "Total number of authentication attempts by endpoint and result.",
			},
			[]string{"endpoint", "result"},
		),
		projectMutations: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "taskflow_project_mutations_total",
				Help: "Total number of project mutations by action and result.",
			},
			[]string{"action", "result"},
		),
		taskMutations: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "taskflow_task_mutations_total",
				Help: "Total number of task mutations by action and result.",
			},
			[]string{"action", "result"},
		),
		taskTransitions: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "taskflow_task_status_transitions_total",
				Help: "Total number of successful task status transitions by source and destination status.",
			},
			[]string{"from_status", "to_status"},
		),
		dbStatsProvider: cfg.dbStatsProvider,
	}

	metrics.registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		metrics.httpRequests,
		metrics.httpDuration,
		metrics.httpInFlight,
		metrics.authAttempts,
		metrics.projectMutations,
		metrics.taskMutations,
		metrics.taskTransitions,
	)
	if metrics.dbStatsProvider != nil {
		metrics.registry.MustRegister(newDBStatsCollector(metrics.dbStatsProvider))
	}

	return metrics
}

func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}

func (m *Metrics) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.httpInFlight.Inc()
		defer m.httpInFlight.Dec()

		startedAt := time.Now()
		writer := chiMiddleware.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(writer, r)

		status := writer.Status()
		if status == 0 {
			status = http.StatusOK
		}

		route := routePattern(r)
		m.httpRequests.WithLabelValues(r.Method, route, statusClass(status)).Inc()
		m.httpDuration.WithLabelValues(r.Method, route).Observe(time.Since(startedAt).Seconds())
	})
}

func (m *Metrics) ObserveAuthAttempt(endpoint, result string) {
	m.authAttempts.WithLabelValues(endpoint, result).Inc()
}

func (m *Metrics) ObserveProjectMutation(action, result string) {
	m.projectMutations.WithLabelValues(action, result).Inc()
}

func (m *Metrics) ObserveTaskMutation(action, result string) {
	m.taskMutations.WithLabelValues(action, result).Inc()
}

func (m *Metrics) ObserveTaskStatusTransition(fromStatus, toStatus string) {
	m.taskTransitions.WithLabelValues(fromStatus, toStatus).Inc()
}

type noopDomainRecorder struct{}

func NewNoopDomainRecorder() DomainRecorder {
	return noopDomainRecorder{}
}

func (noopDomainRecorder) ObserveAuthAttempt(string, string)          {}
func (noopDomainRecorder) ObserveProjectMutation(string, string)      {}
func (noopDomainRecorder) ObserveTaskMutation(string, string)         {}
func (noopDomainRecorder) ObserveTaskStatusTransition(string, string) {}

func ResultLabel(err error) string {
	if err == nil {
		return "success"
	}

	var apiErr *httpx.Error
	if errors.As(err, &apiErr) {
		switch apiErr.Status {
		case http.StatusBadRequest:
			return "validation_error"
		case http.StatusUnauthorized:
			return "unauthorized"
		case http.StatusForbidden:
			return "forbidden"
		case http.StatusNotFound:
			return "not_found"
		default:
			return "error"
		}
	}

	return "error"
}

func routePattern(r *http.Request) string {
	if routeContext := chi.RouteContext(r.Context()); routeContext != nil {
		if pattern := routeContext.RoutePattern(); pattern != "" {
			return pattern
		}
	}
	if r.URL.Path == "" {
		return "unknown"
	}
	return r.URL.Path
}

func statusClass(status int) string {
	switch {
	case status >= 500:
		return "5xx"
	case status >= 400:
		return "4xx"
	case status >= 300:
		return "3xx"
	default:
		return "2xx"
	}
}

type dbStatsCollector struct {
	provider                DBStatsProvider
	acquiredConnectionsDesc *prometheus.Desc
	idleConnectionsDesc     *prometheus.Desc
	maxConnectionsDesc      *prometheus.Desc
	acquireCountDesc        *prometheus.Desc
	acquireDurationDesc     *prometheus.Desc
}

func newDBStatsCollector(provider DBStatsProvider) *dbStatsCollector {
	return &dbStatsCollector{
		provider: provider,
		acquiredConnectionsDesc: prometheus.NewDesc(
			"taskflow_db_pool_acquired_connections",
			"Number of currently acquired database pool connections.",
			nil,
			nil,
		),
		idleConnectionsDesc: prometheus.NewDesc(
			"taskflow_db_pool_idle_connections",
			"Number of currently idle database pool connections.",
			nil,
			nil,
		),
		maxConnectionsDesc: prometheus.NewDesc(
			"taskflow_db_pool_max_connections",
			"Configured maximum number of database pool connections.",
			nil,
			nil,
		),
		acquireCountDesc: prometheus.NewDesc(
			"taskflow_db_pool_acquire_count_total",
			"Total number of successful database pool acquires.",
			nil,
			nil,
		),
		acquireDurationDesc: prometheus.NewDesc(
			"taskflow_db_pool_acquire_duration_seconds_total",
			"Total time spent waiting to acquire a database pool connection in seconds.",
			nil,
			nil,
		),
	}
}

func (c *dbStatsCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.acquiredConnectionsDesc
	ch <- c.idleConnectionsDesc
	ch <- c.maxConnectionsDesc
	ch <- c.acquireCountDesc
	ch <- c.acquireDurationDesc
}

func (c *dbStatsCollector) Collect(ch chan<- prometheus.Metric) {
	stats := c.provider.Stats()

	ch <- prometheus.MustNewConstMetric(c.acquiredConnectionsDesc, prometheus.GaugeValue, float64(stats.AcquiredConns))
	ch <- prometheus.MustNewConstMetric(c.idleConnectionsDesc, prometheus.GaugeValue, float64(stats.IdleConns))
	ch <- prometheus.MustNewConstMetric(c.maxConnectionsDesc, prometheus.GaugeValue, float64(stats.MaxConns))
	ch <- prometheus.MustNewConstMetric(c.acquireCountDesc, prometheus.CounterValue, float64(stats.AcquireCount))
	ch <- prometheus.MustNewConstMetric(c.acquireDurationDesc, prometheus.CounterValue, stats.AcquireDuration.Seconds())
}
