package service

import (
	"errors"
	"fmt"
	"time"
)

// Error codes (contracts.md §2.5). They are part of the public contract.
const (
	CodeValidation          = "validation_failed"
	CodeUnauthenticated     = "unauthenticated"
	CodeForbidden           = "forbidden"
	CodeOnboardingCompleted = "onboarding_completed"
	CodeLastAdmin           = "last_admin"
	CodeUsernameTaken       = "username_taken"
	CodeNotFound            = "not_found"
	CodeEntityNotFound      = "entity_not_found"
	CodeEntityUnavailable   = "entity_unavailable"
	CodeNotSupported        = "not_supported"
	CodeRateLimited         = "rate_limited"
	CodeAdapterUnavailable  = "adapter_unavailable"
	CodeConflict            = "conflict"
	CodeDeviceNotResponding = "device_not_responding"
	CodeInternal            = "internal"
)

// FieldError is one entry of errors[] (contracts.md §2.5).
type FieldError struct {
	Path    string
	Code    string
	Message string
}

// Error is a use-case error with a contract code. httpapi turns it into a
// Problem, the WebSocket into an error result.
type Error struct {
	Code   string
	Detail string
	Fields []FieldError
	// RetryAfter is how long to wait after CodeRateLimited; 0 is a second.
	RetryAfter time.Duration
	Err        error // the cause, for logs
}

func (e *Error) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s: %s: %v", e.Code, e.Detail, e.Err)
	}
	return e.Code + ": " + e.Detail
}

func (e *Error) Unwrap() error { return e.Err }

// CodeOf returns the contract code of err, or CodeInternal.
func CodeOf(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return CodeInternal
}

func errorf(code, format string, args ...any) *Error {
	return &Error{Code: code, Detail: fmt.Sprintf(format, args...)}
}

func invalid(path, code, format string, args ...any) *Error {
	msg := fmt.Sprintf(format, args...)
	return &Error{Code: CodeValidation, Detail: msg, Fields: []FieldError{{Path: path, Code: code, Message: msg}}}
}
