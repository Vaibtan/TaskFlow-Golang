// Command collab is the realtime collaboration gateway: it authenticates
// WebSocket clients, authorizes per-project subscriptions, and fans out
// relayed project events received over Redis to local connections.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/auth"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/collab"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/collabdoc"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/config"
	platformdb "github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/db"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/logger"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/opsserver"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/redisbus"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

func main() {
	cfg := config.Load()
	log := logger.New(cfg.Environment)

	if strings.TrimSpace(cfg.JWTSecret) == "" {
		log.Error("collab: jwt secret is required")
		os.Exit(1)
	}

	rootCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	dbPool, err := platformdb.Connect(rootCtx, cfg.DatabaseURL)
	if err != nil {
		log.Error("collab: connect database failed", slog.Any("error", err))
		os.Exit(1)
	}
	defer dbPool.Close()

	bus, err := redisbus.NewRedisBus(cfg.RedisURL)
	if err != nil {
		log.Error("collab: connect redis failed", slog.Any("error", err))
		os.Exit(1)
	}
	defer bus.Close()

	authService := auth.NewService(dbPool, cfg.JWTSecret, time.Duration(cfg.JWTTTLHours)*time.Hour, nil)
	authorizer := collab.NewDBAuthorizer(dbPool)
	documents := collabdoc.NewService(dbPool)
	presence, err := collab.NewRedisPresence(cfg.RedisURL)
	if err != nil {
		log.Error("collab: connect redis presence failed", slog.Any("error", err))
		os.Exit(1)
	}
	defer presence.Close()
	gateway := collab.NewServer(authService, authorizer, bus,
		collab.WithLogger(log),
		collab.WithDocuments(documents),
		collab.WithPresence(presence),
	)

	registry := prometheus.NewRegistry()
	registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)
	ready := opsserver.Readiness(rootCtx, 2*time.Second,
		opsserver.Probe{Name: "database", Check: dbPool.Ping},
		opsserver.Probe{Name: "redis", Check: bus.Ping},
	)

	mux := http.NewServeMux()
	mux.Handle("/", opsserver.New(registry, ready))
	mux.Handle("/ws", gateway.Handler())

	server := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	serverErrs := make(chan error, 1)
	go func() {
		log.Info("collab: gateway starting", slog.String("addr", server.Addr))
		serverErrs <- server.ListenAndServe()
	}()

	select {
	case err := <-serverErrs:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("collab: gateway failed", slog.Any("error", err))
			os.Exit(1)
		}
	case <-rootCtx.Done():
		log.Info("collab: shutdown signal received")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Error("collab: graceful shutdown failed", slog.Any("error", err))
		_ = server.Close()
	}
}
