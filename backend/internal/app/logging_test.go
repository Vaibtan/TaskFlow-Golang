package app

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	chiMiddleware "github.com/go-chi/chi/v5/middleware"
)

func TestLoggingMiddlewareIncludesStatusAndRequestID(t *testing.T) {
	var logOutput bytes.Buffer
	requestLogger := slog.New(slog.NewJSONHandler(&logOutput, nil))

	router := chi.NewRouter()
	router.Use(chiMiddleware.RequestID)
	router.Use(loggingMiddleware(requestLogger))
	router.Get("/teapot", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})

	request := httptest.NewRequest(http.MethodGet, "/teapot", nil)
	recorder := httptest.NewRecorder()

	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusTeapot {
		t.Fatalf("expected 418, got %d", recorder.Code)
	}
	logs := logOutput.String()
	if !strings.Contains(logs, `"status":418`) {
		t.Fatalf("expected status in logs, got %s", logs)
	}
	if !strings.Contains(logs, `"request_id"`) {
		t.Fatalf("expected request_id in logs, got %s", logs)
	}
}
