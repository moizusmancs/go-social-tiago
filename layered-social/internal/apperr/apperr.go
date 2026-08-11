// Package apperr defines a single, transport-agnostic error type shared by
// every layer. Repositories and services never return raw sql or HTTP
// errors to their caller — they wrap failures into an *Error carrying a
// Kind. The HTTP layer is the only place that ever turns a Kind into a
// status code, so that mapping exists exactly once instead of being
// re-decided in every handler.
package apperr

import (
	"errors"
	"fmt"
)

// Kind classifies a failure independently of any transport. Handlers map
// Kind to an HTTP status; a future gRPC or CLI front end would map it to
// something else entirely without touching service or repository code.
type Kind int

const (
	KindUnknown Kind = iota
	KindInvalid
	KindNotFound
	KindConflict
	KindUnauthorized
	KindForbidden
	KindRateLimited
)

// Error is the concrete error type produced by repositories and services.
type Error struct {
	Kind    Kind
	Message string // safe to show a client
	cause   error  // full detail, for logs only
}

func (e *Error) Error() string {
	if e.cause != nil {
		return fmt.Sprintf("%s: %v", e.Message, e.cause)
	}
	return e.Message
}

// Unwrap lets errors.Is/errors.As see through to the underlying cause,
// e.g. errors.Is(err, sql.ErrNoRows).
func (e *Error) Unwrap() error { return e.cause }

func New(kind Kind, message string, cause error) *Error {
	return &Error{Kind: kind, Message: message, cause: cause}
}

func Invalid(message string, cause error) *Error {
	return New(KindInvalid, message, cause)
}

func NotFound(message string, cause error) *Error {
	return New(KindNotFound, message, cause)
}

func Conflict(message string, cause error) *Error {
	return New(KindConflict, message, cause)
}

func Unauthorized(message string, cause error) *Error {
	return New(KindUnauthorized, message, cause)
}

func Forbidden(message string, cause error) *Error {
	return New(KindForbidden, message, cause)
}

func RateLimited(message string, cause error) *Error {
	return New(KindRateLimited, message, cause)
}

func Internal(cause error) *Error {
	return New(KindUnknown, "an internal error occurred", cause)
}

// KindOf reports the Kind of err, or KindUnknown if err was never wrapped
// into an *Error (e.g. it's a raw error a repo forgot to wrap — treated as
// an internal error by the HTTP layer).
func KindOf(err error) Kind {
	var appErr *Error
	if errors.As(err, &appErr) {
		return appErr.Kind
	}
	return KindUnknown
}

// MessageOf returns only the client-safe Message, never the wrapped
// cause — use this (not err.Error()) anywhere a message might reach an
// HTTP response body.
func MessageOf(err error) string {
	var appErr *Error
	if errors.As(err, &appErr) {
		return appErr.Message
	}
	return "an internal error occurred"
}

func Is(err error, k Kind) bool {
	return KindOf(err) == k
}
