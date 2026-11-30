package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"unicode/utf8"
)

const maxBodyBytes = 1 << 20

type errorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type errorResponse struct {
	Error errorDetail `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorResponse{errorDetail{Code: code, Message: message}})
}

func validationError(w http.ResponseWriter, message string) {
	writeError(w, http.StatusUnprocessableEntity, "validation_error", message)
}

func decodeJSON[T any](w http.ResponseWriter, r *http.Request) (*T, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	data, err := io.ReadAll(r.Body)
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "JSON body must not exceed 1 MiB.")
		return nil, false
	}
	if err == nil && utf8.Valid(data) {
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		var value *T
		var extra json.RawMessage
		if dec.Decode(&value) == nil && value != nil && dec.Decode(&extra) == io.EOF {
			return value, true
		}
	}
	writeError(w, http.StatusBadRequest, "invalid_json", "Expected one valid JSON object with only known fields.")
	return nil, false
}

func (a *api) requestFailure(w http.ResponseWriter, r *http.Request, operation string, err error) {
	if r.Context().Err() != nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		writeError(w, http.StatusServiceUnavailable, "request_timeout", "Request timed out.")
		return
	}
	a.log.Error("operation failed", "operation", operation, "request_id", r.Context().Value(requestIDKey), "error", err)
	writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error.")
}
