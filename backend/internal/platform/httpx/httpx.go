package httpx

import (
	"encoding/json"
	"errors"
	"net/http"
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

func WriteError(w http.ResponseWriter, err error) {
	var apiErr *Error
	if errors.As(err, &apiErr) {
		WriteJSON(w, apiErr.Status, apiErr)
		return
	}

	WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
}

func DecodeJSON(r *http.Request, target any) error {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}
