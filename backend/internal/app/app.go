package app

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	chiMiddleware "github.com/go-chi/chi/v5/middleware"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/auth"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/collabdoc"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/config"
	platformdb "github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/db"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/httpx"
	platformlogger "github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/logger"
	platformmetrics "github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/metrics"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/projects"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/tasks"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/users"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/workspaces"
	"github.com/jackc/pgx/v5/pgxpool"
)

type App struct {
	router *chi.Mux
	db     *pgxpool.Pool
}

func New(cfg config.Config, log *slog.Logger) (*App, error) {
	if strings.TrimSpace(cfg.JWTSecret) == "" {
		return nil, errors.New("jwt secret is required")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	if err := platformdb.RunMigrations(ctx, cfg.DatabaseURL); err != nil {
		return nil, err
	}

	dbPool, err := platformdb.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, err
	}

	if err := platformdb.Seed(ctx, dbPool, platformdb.SeedConfig{
		Name:     cfg.SeedUserName,
		Email:    cfg.SeedUserEmail,
		Password: cfg.SeedUserPassword,
	}); err != nil {
		return nil, err
	}

	metricsService := platformmetrics.New(platformmetrics.WithDBStatsProvider(platformmetrics.NewPGXPoolStatsProvider(dbPool)))
	authService := auth.NewService(dbPool, cfg.JWTSecret, time.Duration(cfg.JWTTTLHours)*time.Hour, metricsService)
	projectService := projects.NewService(dbPool, metricsService)
	taskService := tasks.NewService(dbPool, metricsService)
	collabDocService := collabdoc.NewService(dbPool)
	userService := users.NewService(dbPool)
	workspaceService := workspaces.NewService(dbPool)

	router := chi.NewRouter()
	router.Use(chiMiddleware.RequestID)
	router.Use(chiMiddleware.RealIP)
	router.Use(metricsService.Middleware)
	router.Use(loggingMiddleware(log))
	router.Use(chiMiddleware.Recoverer)

	router.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	router.Get("/readyz", func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ready"})
	})
	router.Handle("/metrics", metricsService.Handler())

	router.Route("/auth", authService.MountRoutes)

	router.Group(func(private chi.Router) {
		private.Use(authService.Middleware)
		private.Route("/projects", func(projectRouter chi.Router) {
			projectService.MountRoutes(projectRouter)
			taskService.MountProjectRoutes(projectRouter)
		})
		private.Route("/tasks", func(taskRouter chi.Router) {
			taskService.MountTaskRoutes(taskRouter)
			collabDocService.MountTaskRoutes(taskRouter)
		})
		private.Route("/users", userService.MountRoutes)
		private.Route("/workspaces", workspaceService.MountRoutes)
	})

	return &App{router: router, db: dbPool}, nil
}

func (a *App) Router() http.Handler {
	return a.router
}

func (a *App) Close() {
	if a.db != nil {
		a.db.Close()
	}
}

func loggingMiddleware(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requestID := chiMiddleware.GetReqID(r.Context())
			requestLog := log.With(
				slog.String("request_id", requestID),
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
			)
			r = r.WithContext(platformlogger.IntoContext(r.Context(), requestLog))
			startedAt := time.Now()
			writer := chiMiddleware.NewWrapResponseWriter(w, r.ProtoMajor)
			next.ServeHTTP(writer, r)

			status := writer.Status()
			if status == 0 {
				status = http.StatusOK
			}

			logFn := requestLog.Info
			if status >= http.StatusInternalServerError {
				logFn = requestLog.Error
			} else if status >= http.StatusBadRequest {
				logFn = requestLog.Warn
			}

			logFn("request completed",
				slog.Int("status", status),
				slog.Int("bytes", writer.BytesWritten()),
				slog.Duration("duration", time.Since(startedAt)),
			)
		})
	}
}
