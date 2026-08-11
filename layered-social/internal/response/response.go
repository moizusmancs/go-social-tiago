// Package response is the one place that turns a Go error into an HTTP
// response. Both the handler and handler/middleware packages depend on
// it, so there is exactly one status-code mapping and one JSON envelope
// shape in the whole app — no handler chooses its own status code, and no
// two packages maintain their own copy of "how do I write an error."
package response

import (
	"encoding/json"
	"net/http"

	"layered-social/internal/apperr"
)

// Logger is the minimal logging surface handlers and middleware need.
// *zap.SugaredLogger satisfies this with no adapter required.
type Logger interface {
	Infow(msg string, keysAndValues ...any)
	Warnw(msg string, keysAndValues ...any)
	Errorw(msg string, keysAndValues ...any)
}

type envelope struct {
	Data  any    `json:"data,omitempty"`
	Error string `json:"error,omitempty"`
}

func WriteJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(envelope{Data: data})
}

// DecodeJSON caps the body size and rejects unknown fields with a decode
// error, rather than silently ignoring them.
func DecodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1_048_578) // ~1MB
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	return decoder.Decode(dst)
}

// WriteError maps err's apperr.Kind to a status code and a client-safe
// message, logs the full error at the appropriate level, and writes the
// JSON error envelope. Every handler and middleware funnels its errors
// through this single function.
func WriteError(logger Logger, w http.ResponseWriter, r *http.Request, err error) {
	status, safeMessage := statusAndMessage(err)

	if status >= http.StatusInternalServerError {
		logger.Errorw("request failed", "method", r.Method, "path", r.URL.Path, "status", status, "error", err)
	} else {
		logger.Warnw("request rejected", "method", r.Method, "path", r.URL.Path, "status", status, "error", err)
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(envelope{Error: safeMessage})
}

func statusAndMessage(err error) (int, string) {
	switch apperr.KindOf(err) {
	case apperr.KindInvalid:
		return http.StatusBadRequest, apperr.MessageOf(err)
	case apperr.KindNotFound:
		return http.StatusNotFound, "not found"
	case apperr.KindConflict:
		return http.StatusConflict, apperr.MessageOf(err)
	case apperr.KindUnauthorized:
		return http.StatusUnauthorized, "unauthorized"
	case apperr.KindForbidden:
		return http.StatusForbidden, "forbidden"
	case apperr.KindRateLimited:
		return http.StatusTooManyRequests, apperr.MessageOf(err)
	default:
		return http.StatusInternalServerError, "the server encountered a problem"
	}
}
