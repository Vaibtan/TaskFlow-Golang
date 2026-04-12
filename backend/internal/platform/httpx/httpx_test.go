package httpx

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	platformlogger "github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/logger"
)

func TestDecodeJSONRejectsTrailingData(t *testing.T) {
	request := httptest.NewRequest(
		http.MethodPost,
		"/",
		strings.NewReader(`{"email":"test@example.com"}{"extra":true}`),
	)

	var payload struct {
		Email string `json:"email"`
	}
	err := DecodeJSON(request, &payload)
	if err == nil {
		t.Fatal("expected trailing JSON data to be rejected")
	}
}

func TestWriteErrorLogsUnexpectedErrors(t *testing.T) {
	var logOutput bytes.Buffer
	requestLogger := slog.New(slog.NewJSONHandler(&logOutput, nil))
	request := httptest.NewRequest(http.MethodGet, "/boom", nil)
	request = request.WithContext(platformlogger.IntoContext(request.Context(), requestLogger))
	recorder := httptest.NewRecorder()

	WriteError(recorder, request, errors.New("boom"))

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", recorder.Code)
	}
	if !strings.Contains(logOutput.String(), "boom") {
		t.Fatalf("expected internal error to be logged, got %s", logOutput.String())
	}
}
