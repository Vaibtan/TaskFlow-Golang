package logger

import (
	"context"
	"log/slog"
	"os"
)

type contextKey string

const requestLoggerContextKey contextKey = "request-logger"

func New(environment string) *slog.Logger {
	level := slog.LevelInfo
	if environment == "development" {
		level = slog.LevelDebug
	}

	handler := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level})
	return slog.New(handler)
}

func IntoContext(ctx context.Context, log *slog.Logger) context.Context {
	return context.WithValue(ctx, requestLoggerContextKey, log)
}

func FromContext(ctx context.Context) *slog.Logger {
	if log, ok := ctx.Value(requestLoggerContextKey).(*slog.Logger); ok && log != nil {
		return log
	}

	return slog.Default()
}
