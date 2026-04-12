package httpx

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/logger"
	"log/slog"
)

type Error struct {
	Status int               `json:"-"`
	Err    string            `json:"error"`
	Fields map[string]string `json:"fields,omitempty"`
}

func (e *Error) Error() string {
	return e.Err
}

func ValidationError(fields map[string]string) *Error {
	return &Error{Status: http.StatusBadRequest, Err: "validation failed", Fields: fields}
}

func UnauthorizedError() *Error {
	return &Error{Status: http.StatusUnauthorized, Err: "unauthorized"}
}

func ForbiddenError() *Error {
	return &Error{Status: http.StatusForbidden, Err: "forbidden"}
}

func NotFoundError() *Error {
	return &Error{Status: http.StatusNotFound, Err: "not found"}
}

func WriteJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if payload == nil {
		return
	}

	_ = json.NewEncoder(w).Encode(payload)
}

func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	var apiErr *Error
	if errors.As(err, &apiErr) {
		WriteJSON(w, apiErr.Status, apiErr)
		return
	}

	logger.FromContext(r.Context()).Error(
		"internal request error",
		slog.Any("error", err),
	)
	WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
}

func DecodeJSON(r *http.Request, target any) error {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}

	return errors.New("body must contain a single JSON value")
}
